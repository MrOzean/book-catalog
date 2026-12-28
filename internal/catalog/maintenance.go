package catalog

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// MaxScanIssueCodes — верхний предел числа значений фильтра по коду проблемы.
const MaxScanIssueCodes = 100

// NormalizeScanIssueCodes чистит список кодов проблем сканирования: трим,
// удаление пустых значений и дубликатов, проверка предела MaxScanIssueCodes.
func NormalizeScanIssueCodes(codes []string) ([]string, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(codes))
	normalized := make([]string, 0, len(codes))
	for _, raw := range codes {
		code := strings.TrimSpace(raw)
		if code == "" {
			continue
		}
		if _, exists := seen[code]; exists {
			continue
		}
		seen[code] = struct{}{}
		normalized = append(normalized, code)
	}
	if len(normalized) > MaxScanIssueCodes {
		return nil, ValidationError(fmt.Sprintf("code accepts at most %d values", MaxScanIssueCodes))
	}
	return normalized, nil
}

// LibraryCleanupRequest — запрос на очистку устаревших данных библиотеки.
type LibraryCleanupRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
}

// DeleteLibraryRequest — запрос на удаление библиотеки. Требует confirm,
// совпадающего с именем библиотеки, как защиту от случайного удаления.
type DeleteLibraryRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
	Confirm   string    `json:"confirm"`
}

// ImportGenerationCleanupRequest — запрос на удаление неактивных поколений
// импорта библиотеки, на которые нет ссылок из данных.
type ImportGenerationCleanupRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
}

// ScanIssueCleanupRequest — запрос на удаление записей о проблемах сканирования.
// Должен задавать libraryId и/или generationId.
type ScanIssueCleanupRequest struct {
	LibraryID    uuid.UUID `json:"libraryId,omitempty"`
	GenerationID uuid.UUID `json:"generationId,omitempty"`
	Codes        []string  `json:"codes,omitempty"`
}

// CleanupResult — итог очистки библиотеки: число удалённых строк по
// каждой категории данных.
type CleanupResult struct {
	RemovedPublications int64 `json:"removedPublications"`
	RemovedMediaFiles   int64 `json:"removedMediaFiles"`
	RemovedGenerations  int64 `json:"removedGenerations"`
	RemovedScanIssues   int64 `json:"removedScanIssues"`
	RemovedContributors int64 `json:"removedContributors"`
}

// MaintenanceRepository — репозиторий операций обслуживания: очистка
// устаревших данных, удаление библиотек и уборка поколений/записей
// сканирования.
type MaintenanceRepository interface {
	CleanupLibrary(ctx context.Context, libraryID uuid.UUID) (CleanupResult, error)
	DeleteLibrary(ctx context.Context, libraryID uuid.UUID) error
	CleanupImportGenerations(ctx context.Context, request ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request ScanIssueCleanupRequest) (int64, error)
}

// Validate проверяет, что UUID задан и confirm-подтверждение совпадает
// с именем библиотеки.
func (request DeleteLibraryRequest) Validate(libraryName string) error {
	if request.LibraryID == uuid.Nil {
		return ValidationError("libraryId is required")
	}
	if strings.TrimSpace(request.Confirm) != strings.TrimSpace(libraryName) {
		return ValidationError("confirm must match the library name")
	}
	return nil
}

// Validate проверяет, что задан хотя бы один из фильтров — libraryId
// или generationId.
func (request ScanIssueCleanupRequest) Validate() error {
	if request.LibraryID == uuid.Nil && request.GenerationID == uuid.Nil {
		return ValidationError("libraryId or generationId is required")
	}
	if _, err := NormalizeScanIssueCodes(request.Codes); err != nil {
		return err
	}
	return nil
}
