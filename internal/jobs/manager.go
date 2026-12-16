// Package jobs управляет долгими операциями каталога как фоновыми задачами.
// Импорт библиотеки, её удаление, очистка и перестроение поискового индекса
// выполняются минутами, поэтому HTTP-эндпоинты не ждут их завершения: они
// ставят задачу и сразу возвращают её состояние (202 Accepted), а клиент
// наблюдает прогресс через GET /api/v1/jobs/{id}.
//
// Задачи не отклоняются из-за занятости: они встают в очередь (StatusQueued)
// и запускаются по мере освобождения в порядке постановки с учётом
// эксклюзивности (см. SubmitOptions.Exclusive).
//
// Состояние задач намеренно держится в памяти процесса: персистентная
// история импортов хранится в import_generations, а поисковый индекс и
// каталог восстанавливаются перезапуском соответствующей операции.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Kind идентифицирует тип фоновой операции.
type Kind string

const (
	// KindLibraryImport — импорт источника библиотеки в новое import generation.
	KindLibraryImport Kind = "library.import"
	// KindLibraryDelete — полное удаление библиотеки с синхронизацией поиска.
	KindLibraryDelete Kind = "library.delete"
	// KindLibraryCleanup — удаление неактивных данных импорта библиотеки.
	KindLibraryCleanup Kind = "library.cleanup"

	// KindLibraryRefreshAvailability пересчитывает availability архивных
	// файлов библиотеки по фактическому набору архивов на диске.
	KindLibraryRefreshAvailability Kind = "library.refresh_availability"
	// KindLibraryEnrich — фоновое обогащение файлов библиотеки одним
	// проходом: контентные хэши (второй слой идентичности личных данных
	// чтения) + аннотации из метаданных книг (догоняет каталоги,
	// импортированные до появления аннотаций, и записи INPX). Заменила
	// пару library.hash_files + library.annotations, распаковывавшую
	// каждый архив дважды.
	KindLibraryEnrich Kind = "library.enrich"
	// KindSearchReindex — перестроение поискового индекса.
	KindSearchReindex Kind = "search.reindex"
	// KindGenresRemap — пересчёт связей публикаций с каноническими/сырыми
	// жанрами после правок алиасов в справочнике.
	KindGenresRemap Kind = "genres.remap"
)

// Status — жизненный цикл задачи.
type Status string

// Состояния жизненного цикла задачи.
const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
)

// ErrJobNotFound возвращается при обращении к несуществующей задаче.
var ErrJobNotFound = errors.New("job not found")

// ErrJobAlreadyRunning возвращается, когда задача с тем же ключом уже
// активна (выполняется или ждёт в очереди): повторный импорт той же
// библиотеки не должен запускаться второй раз. Конфликт эксклюзивности
// ошибкой не является — такие задачи ждут своей очереди.
var ErrJobAlreadyRunning = errors.New("job with the same key is already running")

// Progress — снимок прогресса длительной задачи. Заполняется задачей
// через ReportProgress; nil — задача прогресс не сообщает.
type Progress struct {
	// Processed — выполненная работа (обычно файлы).
	Processed int64 `json:"processed"`
	// Total — общий объём работы; 0 — знаменатель неизвестен.
	Total int64 `json:"total,omitempty"`
	// Bytes — прочитано байт (для задач, читающих файлы).
	Bytes int64 `json:"bytes,omitempty"`
}

// progressReporterKey — ключ контекста с репортером прогресса задачи.
type progressReporterKey struct{}

// ReportProgress сообщает менеджеру прогресс выполняющейся задачи.
// Вызывать можно из любой горутины задачи; вне задачи (контекст без
// репортера) — no-op. Частота вызовов должна быть разумной (раз в
// секунды, не на каждый файл): каждый вызов берёт mutex менеджера.
func ReportProgress(ctx context.Context, progress Progress) {
	if reporter, ok := ctx.Value(progressReporterKey{}).(func(Progress)); ok {
		reporter(progress)
	}
}

// Job — снимок состояния фоновой задачи для API.
type Job struct {
	ID     uuid.UUID `json:"id"`
	Kind   Kind      `json:"kind"`
	Status Status    `json:"status"`
	// LibraryID nil для операций, не привязанных к одной библиотеке
	// (например, полный reindex всех библиотек).
	LibraryID *uuid.UUID `json:"libraryId,omitempty"`
	Error     string     `json:"error,omitempty"`
	// Progress — последний сообщённый задачей прогресс (только у
	// выполняющихся задач, сообщающих прогресс).
	Progress *Progress `json:"progress,omitempty"`
	// Result — JSON-результат завершённой задачи (catalog.ImportResult,
	// catalog.CleanupResult, search.ReindexResult и т.п.).
	Result    any        `json:"result,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// FinishedAt выставляется только для завершённых задач (успех, ошибка
	// или отмена).
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// JobPage — страница задач для списочного эндпоинта.
type JobPage struct {
	Items []Job `json:"items"`
}

// CancelRequest — тело запроса на отмену задачи.
type CancelRequest struct {
	JobID uuid.UUID `json:"jobId"`
}

// Filter отбирает задачи для List. Нулевые поля фильтр не задают.
type Filter struct {
	Kind      Kind
	LibraryID uuid.UUID
	Status    Status
	Limit     int
}

// SubmitOptions — параметры постановки задачи.
type SubmitOptions struct {
	Kind      Kind
	LibraryID uuid.UUID
	// Key дедуплицирует активные задачи: задача с тем же непустым ключом не
	// ставится, пока предыдущая не завершится. Для операций библиотеки
	// обычно "kind:libraryId".
	Key string
	// Exclusive сериализует выполнение задачи с остальными: эксклюзивная
	// задача ждёт в очереди завершения всех активных зависимых задач, а пока
	// активна эксклюзивная, не стартует никто, кроме Independent. Нужно
	// операциям, меняющим поисковый индекс (импорт, удаление библиотеки,
	// реиндекс): движок поиска обслуживает одну синхронизацию библиотеки за раз.
	Exclusive bool
	// Independent выводит задачу из ограничений эксклюзивности: она запускается
	// сразу, не ждёт другие задачи и не задерживает эксклюзивные. Подходит
	// только для операций, безопасных при параллельном изменении каталога —
	// например, возобновляемого обогащения файлов с защищённой записью.
	Independent bool
	// Serial — ключ группы взаимного исключения: задачи с одинаковым
	// непустым ключом не выполняются одновременно, вторая ждёт в очереди
	// завершения первой. В отличие от Exclusive сериализуются только задачи
	// одной группы — на остальные (и на эксклюзивные) группа не влияет.
	// Используется тяжёлыми фоновыми задачами (library.enrich), чьи прогоны
	// для разных библиотек не должны конкурировать за CPU/диск.
	Serial string
	// Run выполняет работу. Возвращаемое значение попадает в Job.Result.
	Run func(ctx context.Context) (any, error)
}

// record — внутреннее состояние задачи.
type record struct {
	job         Job
	ctx         context.Context
	cancel      context.CancelFunc
	dedupKey    string
	exclusive   bool
	independent bool
	serial      string
	// seq — порядковый номер постановки, задаёт FIFO-порядок очереди.
	seq uint64
	run func(ctx context.Context) (any, error)
}

// Manager запускает задачи в фоновых goroutine и хранит их состояние.
// Задачи ставятся в очередь: диспетчер запускает их по мере освобождения
// с учётом эксклюзивности.
type Manager struct {
	logger  *slog.Logger
	maxKept int

	mu      sync.Mutex
	jobs    map[uuid.UUID]*record
	nextSeq uint64
	wg      sync.WaitGroup
}

// NewManager создаёт менеджер, хранящий историю из последних maxKept
// завершённых задач. При maxKept <= 0 используется 100.
func NewManager(logger *slog.Logger, maxKept int) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	if maxKept <= 0 {
		maxKept = 100
	}
	return &Manager{
		logger:  logger,
		maxKept: maxKept,
		jobs:    make(map[uuid.UUID]*record),
	}
}

// Submit ставит задачу в очередь и запускает её, как только это позволяют
// ограничения эксклюзивности: неэксклюзивные задачи выполняются параллельно,
// эксклюзивные ждут завершения остальных. Контекст задачи оторван от
// HTTP-запроса: обрыв соединения клиента не отменяет импорт. Ошибки Run
// фиксируются в состоянии задачи и не возвращаются здесь; из синхронных
// ошибок возможны только ErrJobAlreadyRunning (дубликат активного ключа)
// и ошибка генерации ID.
func (manager *Manager) Submit(options SubmitOptions) (Job, error) {
	if options.Run == nil {
		return Job{}, errors.New("job run function is required")
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()

	if options.Key != "" {
		for _, existing := range manager.jobs {
			if existing.job.Status != StatusQueued && existing.job.Status != StatusRunning {
				continue
			}
			if existing.dedupKey == options.Key {
				manager.logger.Debug("job submission rejected: dedup key already active",
					"job_id", existing.job.ID, "kind", options.Kind, "key", options.Key)
				return existing.snapshot(), ErrJobAlreadyRunning
			}
		}
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Job{}, fmt.Errorf("generate job UUIDv7: %w", err)
	}
	// Контекст задачи не наследует запрос: отмена возможна только через
	// Cancel или Stop.
	ctx, cancel := context.WithCancel(context.Background())

	manager.nextSeq++
	record := &record{
		ctx:         ctx,
		cancel:      cancel,
		dedupKey:    options.Key,
		exclusive:   options.Exclusive,
		independent: options.Independent,
		serial:      options.Serial,
		seq:         manager.nextSeq,
		run:         options.Run,
	}
	record.job = Job{
		ID:        id,
		Kind:      options.Kind,
		Status:    StatusQueued,
		CreatedAt: time.Now().UTC(),
	}
	if options.LibraryID != uuid.Nil {
		libraryID := options.LibraryID
		record.job.LibraryID = &libraryID
	}
	manager.jobs[id] = record

	manager.dispatchLocked()

	manager.pruneLocked()
	manager.logger.Info("job submitted",
		"job_id", id, "kind", options.Kind, "status", record.job.Status)
	if record.job.Status == StatusQueued {
		// Диагностика очереди: снимок позволяет сопоставить внутреннее состояние
		// менеджера с тем, что в этот момент показывает UI.
		manager.logger.Info("job waiting in queue",
			"job_id", id, "kind", options.Kind, "active_jobs", manager.activeJobsLocked())
	}
	return record.snapshot(), nil
}

// activeJobsLocked возвращает компактный снимок активных задач для диагностики
// очереди. Вызывается под mutex менеджера.
func (manager *Manager) activeJobsLocked() []string {
	active := make([]string, 0)
	for _, record := range manager.jobs {
		if record.job.Status != StatusQueued && record.job.Status != StatusRunning {
			continue
		}
		active = append(active, fmt.Sprintf("%s kind=%s status=%s",
			record.job.ID, record.job.Kind, record.job.Status))
	}
	sort.Strings(active)
	return active
}

// snapshot возвращает текущее состояние задачи. Вызывается под mutex
// менеджера.
func (record *record) snapshot() Job {
	return record.job
}

// dispatchLocked запускает ожидающие задачи в порядке постановки (FIFO).
// Неэксклюзивная зависимая задача стартует, если не выполняется эксклюзивная;
// эксклюзивная — только когда не выполняется ни одной зависимой задачи.
// Independent не участвует в этих ограничениях и может обогнать очередь.
// Задача с Serial-ключом стартует, только если не выполняется другая задача
// той же группы, — конфликт группы пропускает задачу (continue), не
// останавливая раздачу остальных. Первая несовместимая зависимая задача
// останавливает их раздачу, чтобы поздние задачи не обгоняли ранние, а
// эксклюзивные не голодали. Вызывается под mutex.
func (manager *Manager) dispatchLocked() {
	running := 0
	runningExclusive := false
	runningSerial := make(map[string]bool)
	queued := make([]*record, 0, len(manager.jobs))
	for _, record := range manager.jobs {
		switch record.job.Status {
		case StatusRunning:
			if !record.independent {
				running++
				runningExclusive = runningExclusive || record.exclusive
			}
			if record.serial != "" {
				runningSerial[record.serial] = true
			}
		case StatusQueued:
			queued = append(queued, record)
		}
	}
	if len(queued) == 0 {
		return
	}
	sort.Slice(queued, func(i, j int) bool {
		return queued[i].seq < queued[j].seq
	})
	for _, record := range queued {
		if record.serial != "" && runningSerial[record.serial] {
			// Группа занята: задача ждёт, остальные группы раздаются.
			continue
		}
		if !record.independent && (runningExclusive || (record.exclusive && running > 0)) {
			break
		}
		record.job.Status = StatusRunning
		startedAt := time.Now().UTC()
		record.job.StartedAt = &startedAt
		if !record.independent {
			running++
			runningExclusive = runningExclusive || record.exclusive
		}
		if record.serial != "" {
			runningSerial[record.serial] = true
		}
		manager.wg.Add(1)
		go manager.run(record)
	}
}

// run выполняет задачу, фиксирует итоговое состояние и передаёт очередь
// дальше. Запускается только диспетчером, который уже выставил StatusRunning
// и StartedAt.
func (manager *Manager) run(record *record) {
	defer manager.wg.Done()

	startedAt := *record.job.StartedAt
	manager.logger.Info("job started", "job_id", record.job.ID, "kind", record.job.Kind)

	// Репортер прогресса доступен задаче через контекст (ReportProgress):
	// сигнатуру Run менять не пришлось, задачи без прогресса не меняются.
	ctx := context.WithValue(record.ctx, progressReporterKey{}, func(progress Progress) {
		manager.mu.Lock()
		defer manager.mu.Unlock()
		snapshot := progress
		record.job.Progress = &snapshot
	})

	result, err := record.run(ctx)

	manager.mu.Lock()
	defer manager.mu.Unlock()
	finishedAt := time.Now().UTC()
	record.job.FinishedAt = &finishedAt
	record.cancel = nil
	switch {
	case err != nil && errors.Is(err, context.Canceled):
		record.job.Status = StatusCanceled
	case err != nil:
		record.job.Status = StatusFailed
		record.job.Error = err.Error()
		manager.logger.Warn("background job failed",
			"job_id", record.job.ID, "kind", record.job.Kind, "error", err)
	default:
		record.job.Status = StatusSucceeded
		record.job.Result = result
	}
	manager.logger.Info("job finished",
		"job_id", record.job.ID, "kind", record.job.Kind,
		"status", record.job.Status, "duration", finishedAt.Sub(startedAt))

	// Освободившееся место отдаём ожидающим задачам.
	manager.dispatchLocked()
}

// Get возвращает снимок задачи.
func (manager *Manager) Get(id uuid.UUID) (Job, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	record, ok := manager.jobs[id]
	if !ok {
		return Job{}, ErrJobNotFound
	}
	return record.snapshot(), nil
}

// List возвращает задачи, отсортированные от новых к старым.
func (manager *Manager) List(filter Filter) []Job {
	manager.mu.Lock()
	defer manager.mu.Unlock()

	jobs := make([]Job, 0, len(manager.jobs))
	for _, record := range manager.jobs {
		job := record.snapshot()
		if filter.Kind != "" && job.Kind != filter.Kind {
			continue
		}
		if filter.LibraryID != uuid.Nil &&
			(job.LibraryID == nil || *job.LibraryID != filter.LibraryID) {
			continue
		}
		if filter.Status != "" && job.Status != filter.Status {
			continue
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})
	if filter.Limit > 0 && len(jobs) > filter.Limit {
		jobs = jobs[:filter.Limit]
	}
	return jobs
}

// Cancel отменяет выполняющуюся или ожидающую задачу. Ожидающая задача
// переходит в StatusCanceled сразу, не запускаясь; выполняющаяся — после
// того, как Run заметит отмену контекста.
func (manager *Manager) Cancel(id uuid.UUID) (Job, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	record, ok := manager.jobs[id]
	if !ok {
		return Job{}, ErrJobNotFound
	}
	switch record.job.Status {
	case StatusQueued:
		// Задача ещё не стартовала: завершаем её сразу, не дожидаясь Run.
		record.job.Status = StatusCanceled
		finishedAt := time.Now().UTC()
		record.job.FinishedAt = &finishedAt
		record.cancel()
		record.cancel = nil
		manager.logger.Info("queued job canceled", "job_id", id, "kind", record.job.Kind)
		manager.dispatchLocked()
	case StatusRunning:
		if record.cancel != nil {
			record.cancel()
			manager.logger.Info("job cancel requested", "job_id", id, "kind", record.job.Kind)
		}
	}
	return record.snapshot(), nil
}

// Stop отменяет все активные задачи и ждёт их завершения не дольше ctx.
// Вызывается при shutdown сервера до закрытия баз данных.
func (manager *Manager) Stop(ctx context.Context) {
	manager.mu.Lock()
	for _, record := range manager.jobs {
		switch record.job.Status {
		case StatusQueued:
			// Ожидающие задачи не запускаются: завершаем их сразу.
			record.job.Status = StatusCanceled
			finishedAt := time.Now().UTC()
			record.job.FinishedAt = &finishedAt
			record.cancel()
			record.cancel = nil
		case StatusRunning:
			if record.cancel != nil {
				record.cancel()
			}
		}
	}
	manager.mu.Unlock()

	done := make(chan struct{})
	go func() {
		manager.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		manager.logger.Warn("background jobs did not stop before deadline")
	}
}

// pruneLocked выбрасывает самые старые завершённые задачи сверх лимита.
func (manager *Manager) pruneLocked() {
	if len(manager.jobs) <= manager.maxKept {
		return
	}
	completed := make([]uuid.UUID, 0, len(manager.jobs))
	for id, record := range manager.jobs {
		switch record.job.Status {
		case StatusSucceeded, StatusFailed, StatusCanceled:
			completed = append(completed, id)
		}
	}
	if len(completed) == 0 {
		return
	}
	sort.Slice(completed, func(i, j int) bool {
		return manager.jobs[completed[i]].job.CreatedAt.Before(manager.jobs[completed[j]].job.CreatedAt)
	})
	for _, id := range completed {
		if len(manager.jobs) <= manager.maxKept {
			break
		}
		delete(manager.jobs, id)
	}
}
