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
}

type Service struct {
	libraries LibraryRepository
	now       func() time.Time
}

func NewService(libraries LibraryRepository) *Service {
	return &Service{
		libraries: libraries,
		now:       time.Now,
	}
}

func (service *Service) ListLibraries(ctx context.Context) ([]Library, error) {
	return service.libraries.List(ctx)
}

func (service *Service) CreateLibrary(ctx context.Context, input CreateLibraryInput) (Library, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.RootPath = strings.TrimSpace(input.RootPath)
	input.CatalogPath = strings.TrimSpace(input.CatalogPath)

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
