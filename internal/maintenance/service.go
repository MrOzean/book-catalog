// Package maintenance — фоновое обслуживание SQLite: периодический
// чекпоинт WAL (truncate) и PRAGMA optimize (анализ статистики для
// планировщика). Работает как ticker-цикл внутри процесса, настройки —
// через env, ручной запуск не требуется. Состояние доступно через Status
// для health-эндпоинта.
package maintenance

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"bookcatalog/internal/storage/sqlite"
)

// Status — снимок состояния сервиса обслуживания для health-эндпоинта.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Interval  string `json:"interval"`
	StartedAt string `json:"startedAt,omitempty"`

	RunCount     int64  `json:"runCount"`
	LastRunAt    string `json:"lastRunAt,omitempty"`
	LastDuration int64  `json:"lastDurationMs,omitempty"`
	LastError    string `json:"lastError,omitempty"`
	NextRunAt    string `json:"nextRunAt,omitempty"`
}

// checkpointMode — режим WAL-чекпоинта. Значения фиксированы в коде и никогда
// не приходят извне, поэтому безопасно подставляются в PRAGMA.
type checkpointMode string

const (
	// checkpointPassive не ждёт активные читатели/писатели и не блокирует новые
	// записи. Используется во всех фоновых циклах при работающем сервере.
	checkpointPassive checkpointMode = "PASSIVE"
	// checkpointTruncate дополнительно обрезает WAL, но ждёт читатели и
	// блокирует новые записи. Допустим только синхронно на старте процесса.
	checkpointTruncate checkpointMode = "TRUNCATE"
)

// Service — периодическое обслуживание SQLite: чекпоинт WAL и optimize.
// Первый прогон выполняется синхронно в Start (чекпоинт WAL, оставшийся
// после некорректного завершения), далее работает ticker-цикл.
type Service struct {
	db         *sqlite.DB
	interval   time.Duration
	runTimeout time.Duration
	logger     *slog.Logger

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// runMu сериализует прогоны: внеочередной (TriggerAsync) и плановый
	// не должны пересекаться — иначе второй чекпоинт и optimize конкурировали
	// бы с первым прогоном и искажали бы его длительность.
	runMu sync.Mutex

	mu        sync.Mutex
	enabled   bool
	triggered bool
	loopCtx   context.Context
	startedAt time.Time
	runCount  int64
	lastRunAt time.Time
	lastDur   time.Duration
	lastErr   string
	nextRunAt time.Time
}

// NewService создаёт сервис обслуживания. interval <= 0 отключает цикл
// (сервис лишь отчитывается через Status); nil-логгер заменяется на
// slog.Default().
func NewService(db *sqlite.DB, interval time.Duration, runTimeout time.Duration, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if runTimeout <= 0 {
		runTimeout = 5 * time.Minute
	}
	return &Service{db: db, interval: interval, runTimeout: runTimeout, logger: logger, enabled: interval > 0}
}

// Start выполняет первый цикл обслуживания синхронно (чекпоинтит WAL,
// оставшийся после предыдущего некорректного завершения) и запускает
// фоновый цикл по таймеру. После возврата гарантированно RunCount >= 1.
func (service *Service) Start(ctx context.Context) {
	if !service.enabled {
		service.logger.Info("maintenance disabled: interval is zero")
		return
	}
	service.mu.Lock()
	service.startedAt = time.Now().UTC()
	service.mu.Unlock()

	// На старте конкурентной работы ещё нет: можно не только перенести WAL,
	// но и обрезать его. В работающем сервере TRUNCATE был бы блокировщиком.
	service.runOnce(ctx, checkpointTruncate)

	ctx, service.cancel = context.WithCancel(ctx)
	service.mu.Lock()
	service.loopCtx = ctx
	service.mu.Unlock()
	service.wg.Add(1)
	go service.loop(ctx)
}

// TriggerAsync запускает внеочередной цикл обслуживания в фоне. Используется
// после импорта: авточекпоинт WAL на коммитах отключён (он замедлял чанкованный
// импорт вдвое), поэтому накопленный за импорт WAL чекпоинтится здесь —
// сразу, а не через час по расписанию. Повторный вызов во время выполнения
// цикла — no-op; у выключенного сервиса — тоже.
func (service *Service) TriggerAsync() {
	service.mu.Lock()
	if !service.enabled || service.triggered {
		service.mu.Unlock()
		return
	}
	service.triggered = true
	ctx := service.loopCtx
	service.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}

	service.wg.Add(1)
	go func() {
		defer service.wg.Done()
		defer func() {
			service.mu.Lock()
			service.triggered = false
			service.mu.Unlock()
		}()
		service.runOnce(ctx, checkpointPassive)
	}()
}

// Stop останавливает цикл и дожидается завершения текущей итерации.
func (service *Service) Stop() {
	if service.cancel == nil {
		return
	}
	service.cancel()
	service.wg.Wait()
}

// loop — фоновый цикл обслуживания по таймеру с интервалом service.interval.
func (service *Service) loop(ctx context.Context) {
	defer service.wg.Done()
	ticker := time.NewTicker(service.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			service.runOnce(ctx, checkpointPassive)
		}
	}
}

// runOnce выполняет один цикл обслуживания и обновляет статистику. Каждый
// прогон логируется: Info при успехе (duration), Error при ошибке.
// Параллельный прогон (плановый против внеочередного) ждёт на runMu.
func (service *Service) runOnce(ctx context.Context, checkpoint checkpointMode) {
	service.runMu.Lock()
	defer service.runMu.Unlock()

	started := time.Now()
	err := service.maintain(ctx, checkpoint)
	duration := time.Since(started)

	service.mu.Lock()
	defer service.mu.Unlock()
	service.runCount++
	service.lastRunAt = started.UTC()
	service.lastDur = duration
	service.nextRunAt = started.Add(service.interval).UTC()
	if err != nil {
		service.lastErr = err.Error()
		service.logger.Error("maintenance run failed",
			"error", err, "duration", duration, "checkpoint_mode", checkpoint)
		return
	}
	service.lastErr = ""
	service.logger.Info("maintenance run complete", "duration", duration, "checkpoint_mode", checkpoint)
}

// checkpoint переносит доступные WAL-кадры в основную базу. PASSIVE возвращает
// busy=1 при активной записи/чтении, не ожидая их завершения: следующий цикл
// продолжит работу. TRUNCATE используется только на старте.
func (service *Service) checkpoint(ctx context.Context, mode checkpointMode) error {
	started := time.Now()
	// Все режимы возвращают строку (busy, log, checkpointed).
	rows, err := service.db.Reader().QueryContext(ctx, "PRAGMA wal_checkpoint("+string(mode)+")")
	if err != nil {
		return fmt.Errorf("wal checkpoint %s: %w", mode, err)
	}
	var busy, logFrames, checkpointed int
	if rows.Next() {
		if err := rows.Scan(&busy, &logFrames, &checkpointed); err != nil {
			rows.Close()
			return fmt.Errorf("read checkpoint result: %w", err)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("wal checkpoint iterate: %w", err)
	}
	attrs := []any{
		"mode", mode,
		"log_frames", logFrames,
		"checkpointed", checkpointed,
		"duration", time.Since(started),
	}
	if busy != 0 {
		service.logger.Warn("wal checkpoint incomplete: database is busy", attrs...)
	} else {
		service.logger.Info("wal checkpoint complete", attrs...)
	}
	return nil
}

// maintain выполняет один цикл обслуживания. Чекпоинт идёт через reader-пул:
// на большом WAL копирование кадров не занимает единственное writer-соединение
// приложения. При этом режим принципиален: FULL/RESTART/TRUNCATE блокируют новые
// SQLite-записи, несмотря на reader-пул. Поэтому фоном разрешён только PASSIVE;
// TRUNCATE выполняется лишь синхронно на старте, до запуска остальных воркеров.
// optimize пишет статистику и сериализуется с остальными записями writer-пулом.
func (service *Service) maintain(ctx context.Context, checkpoint checkpointMode) error {
	// Ограничиваем время одного цикла, чтобы не копить WAL при тяжёлом чекпоинте.
	ctx, cancel := context.WithTimeout(ctx, service.runTimeout)
	defer cancel()

	if err := service.checkpoint(ctx, checkpoint); err != nil {
		return err
	}

	// optimize обновляет sqlite_stat1 только для таблиц, изменившихся
	// существенно с прошлого анализа; на неизменном каталоге почти бесплатен.
	optimizeStarted := time.Now()
	optimizeRows, err := service.db.Writer().QueryContext(ctx, "PRAGMA optimize")
	if err != nil {
		return fmt.Errorf("optimize: %w", err)
	}
	// Каждая строка результата — таблица, для которой обновлена
	// статистика sqlite_stat1; на неизменном каталоге строк нет.
	optimized := 0
	for optimizeRows.Next() {
		optimized++
	}
	optimizeRows.Close()
	if err := optimizeRows.Err(); err != nil {
		return fmt.Errorf("optimize iterate: %w", err)
	}
	service.logger.Info("sqlite optimize complete",
		"optimized", optimized, "duration", time.Since(optimizeStarted))
	return nil
}

// Status возвращает снимок состояния для health-эндпоинта.
func (service *Service) Status() Status {
	service.mu.Lock()
	defer service.mu.Unlock()

	status := Status{
		Enabled:   service.enabled,
		Interval:  service.interval.String(),
		RunCount:  service.runCount,
		LastError: service.lastErr,
	}
	if !service.startedAt.IsZero() {
		status.StartedAt = service.startedAt.Format(time.RFC3339)
	}
	if !service.lastRunAt.IsZero() {
		status.LastRunAt = service.lastRunAt.Format(time.RFC3339)
		status.LastDuration = service.lastDur.Milliseconds()
	}
	if !service.nextRunAt.IsZero() {
		status.NextRunAt = service.nextRunAt.Format(time.RFC3339)
	}
	return status
}
