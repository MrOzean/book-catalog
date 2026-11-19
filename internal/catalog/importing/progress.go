package importing

import (
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// importTracker отслеживает живое состояние импортов для статус-эндпоинта.
// Для каждой библиотеки помнится последний запуск: счётчики обновляются
// по мере поступления записей, поэтому опрос показывает реальный прогресс
// длительного импорта. Состояние намеренно в памяти: персистентная история
// — это import_generations.
type importTracker struct {
	mu        sync.Mutex
	byLibrary map[uuid.UUID]catalog.ImportStatus
}

func newImportTracker() *importTracker {
	return &importTracker{byLibrary: make(map[uuid.UUID]catalog.ImportStatus)}
}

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

func (tracker *importTracker) addPublication(libraryID uuid.UUID) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.ImportedCount++
	tracker.byLibrary[libraryID] = status
}

func (tracker *importTracker) addSkipped(libraryID uuid.UUID, count int) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.SkippedCount += count
	tracker.byLibrary[libraryID] = status
}

func (tracker *importTracker) addIssue(libraryID uuid.UUID) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	status := tracker.byLibrary[libraryID]
	status.IssueCount++
	tracker.byLibrary[libraryID] = status
}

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
