// Package jobs управляет долгими операциями каталога как фоновыми задачами.
// Импорт библиотеки, её удаление, очистка и перестроение поискового индекса
// выполняются минутами, поэтому HTTP-эндпоинты не ждут их завершения: они
// ставят задачу и сразу возвращают её состояние (202 Accepted), а клиент
// наблюдает прогресс через GET /api/v1/jobs/{id}.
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
	// KindSearchReindex — перестроение поискового индекса.
	KindSearchReindex Kind = "search.reindex"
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
// выполняется: повторный импорт той же библиотеки не должен запускаться
// параллельно первому.
var ErrJobAlreadyRunning = errors.New("job with the same key is already running")

// Job — снимок состояния фоновой задачи для API.
type Job struct {
	ID     uuid.UUID `json:"id"`
	Kind   Kind      `json:"kind"`
	Status Status    `json:"status"`
	// LibraryID nil для операций, не привязанных к одной библиотеке
	// (например, полный reindex всех библиотек).
	LibraryID *uuid.UUID `json:"libraryId,omitempty"`
	Error     string     `json:"error,omitempty"`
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
	// Exclusive сериализует задачу с остальными: эксклюзивная задача не
	// ставится, пока активна любая другая, и неэксклюзивная не ставится,
	// пока активна эксклюзивная. Нужно операциям, меняющим поисковый индекс
	// (импорт, удаление библиотеки, реиндекс): движок поиска обслуживает
	// одну синхронизацию библиотеки за раз.
	Exclusive bool
	// Run выполняет работу. Возвращаемое значение попадает в Job.Result.
	Run func(ctx context.Context) (any, error)
}

// record — внутреннее состояние задачи.
type record struct {
	job       Job
	ctx       context.Context
	cancel    context.CancelFunc
	dedupKey  string
	exclusive bool
}

// Manager запускает задачи в фоновых goroutine и хранит их состояние.
type Manager struct {
	logger  *slog.Logger
	maxKept int

	mu   sync.Mutex
	jobs map[uuid.UUID]*record
	wg   sync.WaitGroup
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

// Submit ставит задачу и сразу запускает её в фоне. Контекст задачи оторван
// от HTTP-запроса: обрыв соединения клиента не отменяет импорт. Ошибки Run
// фиксируются в состоянии задачи и не возвращаются здесь; из синхронных
// ошибок возможны только ErrJobAlreadyRunning и ошибка генерации ID.
func (manager *Manager) Submit(options SubmitOptions) (Job, error) {
	if options.Run == nil {
		return Job{}, errors.New("job run function is required")
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()

	var active *record
	activeExclusive := false
	for _, existing := range manager.jobs {
		if existing.job.Status != StatusQueued && existing.job.Status != StatusRunning {
			continue
		}
		if options.Key != "" && existing.dedupKey == options.Key {
			manager.logger.Debug("job submission rejected: dedup key already running",
				"job_id", existing.job.ID, "kind", options.Kind, "key", options.Key)
			return existing.snapshot(), ErrJobAlreadyRunning
		}
		if active == nil {
			active = existing
		}
		if existing.exclusive {
			activeExclusive = true
		}
	}
	// Эксклюзивная задача ждёт завершения всех активных; неэксклюзивная
	// ждёт завершения активной эксклюзивной.
	if (options.Exclusive && active != nil) || activeExclusive {
		manager.logger.Debug("job submission rejected: conflicting active job",
			"job_id", active.job.ID, "kind", options.Kind)
		return active.snapshot(), ErrJobAlreadyRunning
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Job{}, fmt.Errorf("generate job UUIDv7: %w", err)
	}
	// Контекст задачи не наследует запрос: отмена возможна только через
	// Cancel или Stop.
	ctx, cancel := context.WithCancel(context.Background())

	record := &record{
		ctx:       ctx,
		cancel:    cancel,
		dedupKey:  options.Key,
		exclusive: options.Exclusive,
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

	manager.wg.Add(1)
	go manager.run(record, options.Run)

	manager.pruneLocked()
	manager.logger.Info("job submitted", "job_id", id, "kind", options.Kind)
	return record.snapshot(), nil
}

// snapshot возвращает текущее состояние задачи. Вызывается под mutex
// менеджера.
func (record *record) snapshot() Job {
	return record.job
}

// run выполняет задачу и фиксирует итоговое состояние.
func (manager *Manager) run(record *record, run func(ctx context.Context) (any, error)) {
	defer manager.wg.Done()

	manager.mu.Lock()
	record.job.Status = StatusRunning
	startedAt := time.Now().UTC()
	record.job.StartedAt = &startedAt
	manager.mu.Unlock()
	manager.logger.Info("job started", "job_id", record.job.ID, "kind", record.job.Kind)

	result, err := run(record.ctx)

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

// Cancel отменяет выполняющуюся или ожидающую задачу. Отменённая задача
// переходит в StatusCanceled после того, как Run заметит отмену контекста.
func (manager *Manager) Cancel(id uuid.UUID) (Job, error) {
	manager.mu.Lock()
	record, ok := manager.jobs[id]
	if !ok {
		manager.mu.Unlock()
		return Job{}, ErrJobNotFound
	}
	if record.job.Status == StatusQueued || record.job.Status == StatusRunning {
		if record.cancel != nil {
			record.cancel()
			manager.logger.Info("job cancel requested", "job_id", id, "kind", record.job.Kind)
		}
	}
	job := record.snapshot()
	manager.mu.Unlock()
	return job, nil
}

// Stop отменяет все активные задачи и ждёт их завершения не дольше ctx.
// Вызывается при shutdown сервера до закрытия баз данных.
func (manager *Manager) Stop(ctx context.Context) {
	manager.mu.Lock()
	for _, record := range manager.jobs {
		if record.job.Status == StatusQueued || record.job.Status == StatusRunning {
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
