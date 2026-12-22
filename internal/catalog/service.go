package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
)

// LibraryRepository — хранилище библиотек: список, чтение, создание и
// обновление. Удаление и очистка живут в MaintenanceRepository.
type LibraryRepository interface {
	List(ctx context.Context) ([]Library, error)
	// ListByKind возвращает библиотеки одного типа содержимого
	// (книги или комиксы) — для фильтров выдачи, где смешивать типы
	// нельзя.
	ListByKind(ctx context.Context, kind LibraryKind) ([]Library, error)
	Get(ctx context.Context, id uuid.UUID) (Library, error)
	Create(ctx context.Context, library Library) error
	Update(ctx context.Context, library Library) error
}

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "catalog") }

// Service — сервисный слой каталога: жизненный цикл библиотек и операции
// обслуживания. Работает через интерфейсы репозиториев, не зависит от
// конкретного хранилища.
type Service struct {
	libraries   LibraryRepository
	maintenance MaintenanceRepository
	now         func() time.Time
}

// NewService создаёт сервис каталога. MaintenanceRepository передаётся
// опционально: без него операции cleanup/delete недоступны.
func NewService(libraries LibraryRepository, maintenance ...MaintenanceRepository) *Service {
	service := &Service{
		libraries: libraries,
		now:       time.Now,
	}
	if len(maintenance) != 0 {
		service.maintenance = maintenance[0]
	}
	logger().Debug("catalog service initialized", "maintenance_configured", service.maintenance != nil)
	return service
}

// ListLibraries возвращает список всех библиотек, отсортированный хранилищем.
func (service *Service) ListLibraries(ctx context.Context) ([]Library, error) {
	libraries, err := service.libraries.List(ctx)
	if err != nil {
		logger().Error("list libraries failed", "error", err)
		return nil, err
	}
	logger().Debug("libraries listed", "count", len(libraries))
	return libraries, nil
}

// ListLibrariesByKind возвращает библиотеки одного типа содержимого
// (книги или комиксы).
func (service *Service) ListLibrariesByKind(ctx context.Context, kind LibraryKind) ([]Library, error) {
	libraries, err := service.libraries.ListByKind(ctx, kind)
	if err != nil {
		logger().Error("list libraries by kind failed", "kind", kind, "error", err)
		return nil, err
	}
	logger().Debug("libraries listed by kind", "kind", kind, "count", len(libraries))
	return libraries, nil
}

// CleanupLibrary запускает очистку устаревших данных библиотеки через
// maintenance-репозиторий. Требует настроенного MaintenanceRepository.
func (service *Service) CleanupLibrary(ctx context.Context, libraryID uuid.UUID) (CleanupResult, error) {
	if err := service.ValidateLibraryOperation(ctx, libraryID); err != nil {
		return CleanupResult{}, err
	}
	if service.maintenance == nil {
		logger().Debug("library cleanup rejected: maintenance is not configured", "library_id", libraryID)
		return CleanupResult{}, ValidationError("maintenance is not configured")
	}
	result, err := service.maintenance.CleanupLibrary(ctx, libraryID)
	if err != nil {
		logger().Error("library cleanup failed", "library_id", libraryID, "error", err)
		return CleanupResult{}, err
	}
	logger().Info("library cleanup completed",
		"library_id", libraryID,
		"removed_publications", result.RemovedPublications,
		"removed_media_files", result.RemovedMediaFiles,
		"removed_generations", result.RemovedGenerations,
		"removed_scan_issues", result.RemovedScanIssues,
		"removed_contributors", result.RemovedContributors,
	)
	return result, nil
}

// ValidateLibraryOperation проверяет, что UUID библиотеки задан и библиотека
// существует. Используется HTTP-слоем для синхронного отказа до постановки
// фоновой задачи.
func (service *Service) ValidateLibraryOperation(ctx context.Context, libraryID uuid.UUID) error {
	if libraryID == uuid.Nil {
		return ValidationError("libraryId is required")
	}
	_, err := service.libraries.Get(ctx, libraryID)
	return err
}

// ValidateDeleteRequest проверяет существование библиотеки и confirm-
// подтверждение без удаления. Используется HTTP-слоем для отказа до
// постановки фоновой задачи удаления.
func (service *Service) ValidateDeleteRequest(ctx context.Context, request DeleteLibraryRequest) error {
	if request.LibraryID == uuid.Nil {
		return ValidationError("libraryId is required")
	}
	library, err := service.libraries.Get(ctx, request.LibraryID)
	if err != nil {
		return err
	}
	return request.Validate(library.Name)
}

func (service *Service) DeleteLibrary(ctx context.Context, request DeleteLibraryRequest) error {
	if service.maintenance == nil {
		logger().Debug("library deletion rejected: maintenance is not configured", "library_id", request.LibraryID)
		return ValidationError("maintenance is not configured")
	}
	if err := service.ValidateDeleteRequest(ctx, request); err != nil {
		logger().Debug("library deletion validation failed", "library_id", request.LibraryID, "error", err)
		return err
	}
	if err := service.maintenance.DeleteLibrary(ctx, request.LibraryID); err != nil {
		logger().Error("delete library failed", "library_id", request.LibraryID, "error", err)
		return err
	}
	logger().Info("library deleted", "library_id", request.LibraryID)
	return nil
}

// CreateLibrary создаёт новую библиотеку: нормализует и валидирует вход,
// генерирует UUIDv7 и сохраняет запись через репозиторий.
func (service *Service) CreateLibrary(ctx context.Context, input CreateLibraryInput) (Library, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.RootPath = strings.TrimSpace(input.RootPath)
	input.CatalogPath = strings.TrimSpace(input.CatalogPath)
	input.CoversPath = strings.TrimSpace(input.CoversPath)

	if err := input.validate(); err != nil {
		logger().Debug("create library validation failed", "error", err)
		return Library{}, err
	}

	// UUIDv7 является единственным первичным ключом сущности и её стабильной
	// внешней идентичностью для API, прогресса и синхронизации.
	id, err := uuid.NewV7()
	if err != nil {
		logger().Error("generate library UUIDv7 failed", "error", err)
		return Library{}, fmt.Errorf("generate library UUIDv7: %w", err)
	}

	now := service.now().UTC()
	library := Library{
		ID:            id,
		Name:          input.Name,
		Kind:          input.Kind,
		SourceType:    input.SourceType,
		RootPath:      input.RootPath,
		CatalogPath:   input.CatalogPath,
		CoversPath:    input.CoversPath,
		ParserProfile: input.ParserProfile,
		Enabled:       true,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	if err := service.libraries.Create(ctx, library); err != nil {
		logger().Error("create library failed", "library_id", id, "error", err)
		return Library{}, fmt.Errorf("create library: %w", err)
	}
	logger().Info("library created",
		"library_id", library.ID,
		"name", library.Name,
		"kind", library.Kind,
		"source_type", library.SourceType,
		"path", library.RootPath,
	)
	return library, nil
}

// UpdateLibrary применяет частичное обновление библиотеки. Тип библиотеки
// (kind/sourceType) неизменяем: он определяет схему данных поколений.
func (service *Service) UpdateLibrary(ctx context.Context, id uuid.UUID, input UpdateLibraryInput) (Library, error) {
	library, err := service.libraries.Get(ctx, id)
	if err != nil {
		return Library{}, err
	}
	updated := input.apply(library)
	updated.UpdatedAt = service.now().UTC()
	if err := updated.validate(); err != nil {
		logger().Debug("update library validation failed", "library_id", id, "error", err)
		return Library{}, err
	}
	if err := service.libraries.Update(ctx, updated); err != nil {
		logger().Error("update library failed", "library_id", id, "error", err)
		return Library{}, fmt.Errorf("update library: %w", err)
	}
	logger().Info("library updated", "library_id", updated.ID, "enabled", updated.Enabled)
	return updated, nil
}
