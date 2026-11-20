package importing

import (
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "importer") }

// importTracker отслеживает живое состояние импортов для статус-эндпоинта.
// Для каждой библиотеки помнится последний запуск: счётчики обновляются
// по мере поступления записей, поэтому опрос показывает реальный прогресс
// длительного импорта. Состояние намеренно в памяти: персистентная история
// — это import_generations.
type importTracker struct {
	mu        sync.Mutex
	byLibrary map[uuid.UUID]catalog.ImportStatus
}

// newImportTracker создаёт пустой трекер состояния импортов.
func newImportTracker() *importTracker {
	return &importTracker{byLibrary: make(map[uuid.UUID]catalog.ImportStatus)}
}

// begin регистрирует новый запуск импорта библиотеки в статусе staging.
func (tracker *importTracker) begin(libraryID uuid.UUID, generation catalog.ImportGeneration) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.byLibrary[libraryID] = catalog.ImportStatus{
		LibraryID:    libraryID,
		GenerationID: generation.ID,
		Status:       catalog.GenerationStatusStaging,
		StartedAt:    generation.StartedAt,
	}
}

// addPublication инкрементирует счётчик импортированных записей живого
// импорта. Вызывается на каждую запись, поэтому логгирование здесь
// запрещено — итоги пишутся агрегатом при finish.
func (tracker *importTracker) addPublication(libraryID uuid.UUID) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.ImportedCount++
	tracker.byLibrary[libraryID] = status
}

// addSkipped добавляет count к счётчику пропущенных записей живого импорта.
func (tracker *importTracker) addSkipped(libraryID uuid.UUID, count int) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.SkippedCount += count
	tracker.byLibrary[libraryID] = status
}

// addIssue инкрементирует счётчик проблем сканирования живого импорта.
func (tracker *importTracker) addIssue(libraryID uuid.UUID) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.IssueCount++
	tracker.byLibrary[libraryID] = status
}

// finish фиксирует итоговое состояние импорта: статус поколения, финальные
// счётчики и текст ошибки (пустой для успешного импорта).
func (tracker *importTracker) finish(
	libraryID uuid.UUID,
	status catalog.GenerationStatus,
	finishedAt time.Time,
	imported int,
	skipped int,
	issue int,
	importErr string,
) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	state := tracker.byLibrary[libraryID]
	state.Status = status
	state.FinishedAt = &finishedAt
	state.ImportedCount = imported
	state.SkippedCount = skipped
	state.IssueCount = issue
	state.Error = importErr
	tracker.byLibrary[libraryID] = state
}

// list возвращает срез состояний импортов, отсортированный по времени
// старта (сначала недавно начатые).
func (tracker *importTracker) list() []catalog.ImportStatus {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	statuses := make([]catalog.ImportStatus, 0, len(tracker.byLibrary))
	for _, status := range tracker.byLibrary {
		statuses = append(statuses, status)
	}
	sort.Slice(statuses, func(i, j int) bool {
		return statuses[i].StartedAt.After(statuses[j].StartedAt)
	})
	return statuses
}
