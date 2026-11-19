package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type LibraryRepository interface {
	List(ctx context.Context) ([]Library, error)
	Get(ctx context.Context, id uuid.UUID) (Library, error)
	Create(ctx context.Context, library Library) error
	Update(ctx context.Context, library Library) error
}

type Service struct {
	libraries   LibraryRepository
	maintenance MaintenanceRepository
	now         func() time.Time
}

func NewService(libraries LibraryRepository, maintenance ...MaintenanceRepository) *Service {
	service := &Service{
		libraries: libraries,
		now:       time.Now,
	}
	if len(maintenance) != 0 {
		service.maintenance = maintenance[0]
	}
	return service
}

func (service *Service) ListLibraries(ctx context.Context) ([]Library, error) {
	return service.libraries.List(ctx)
}

func (service *Service) CleanupLibrary(ctx context.Context, libraryID uuid.UUID) (CleanupResult, error) {
	if err := service.ValidateLibraryOperation(ctx, libraryID); err != nil {
		return CleanupResult{}, err
	}
	if service.maintenance == nil {
		return CleanupResult{}, ValidationError("maintenance is not configured")
	}
	return service.maintenance.CleanupLibrary(ctx, libraryID)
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
		return ValidationError("maintenance is not configured")
	}
	if err := service.ValidateDeleteRequest(ctx, request); err != nil {
		return err
	}
	return service.maintenance.DeleteLibrary(ctx, request.LibraryID)
}

func (service *Service) CreateLibrary(ctx context.Context, input CreateLibraryInput) (Library, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.RootPath = strings.TrimSpace(input.RootPath)
	input.CatalogPath = strings.TrimSpace(input.CatalogPath)
	input.CoversPath = strings.TrimSpace(input.CoversPath)

	if err := input.validate(); err != nil {
		return Library{}, err
	}

	// UUIDv7 является единственным первичным ключом сущности и её стабильной
	// внешней идентичностью для API, прогресса и синхронизации.
	id, err := uuid.NewV7()
	if err != nil {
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
		return Library{}, fmt.Errorf("create library: %w", err)
	}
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
		return Library{}, err
	}
	if err := service.libraries.Update(ctx, updated); err != nil {
		return Library{}, fmt.Errorf("update library: %w", err)
	}
	return updated, nil
}
