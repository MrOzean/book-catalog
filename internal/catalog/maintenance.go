package catalog

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

type LibraryCleanupRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
}

type DeleteLibraryRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
	Confirm   string    `json:"confirm"`
}

type ImportGenerationCleanupRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
}

type ScanIssueCleanupRequest struct {
	LibraryID    uuid.UUID `json:"libraryId,omitempty"`
	GenerationID uuid.UUID `json:"generationId,omitempty"`
}

type CleanupResult struct {
	RemovedPublications int64 `json:"removedPublications"`
	RemovedMediaFiles   int64 `json:"removedMediaFiles"`
	RemovedGenerations  int64 `json:"removedGenerations"`
	RemovedScanIssues   int64 `json:"removedScanIssues"`
	RemovedContributors int64 `json:"removedContributors"`
}

type MaintenanceRepository interface {
	CleanupLibrary(ctx context.Context, libraryID uuid.UUID) (CleanupResult, error)
	DeleteLibrary(ctx context.Context, libraryID uuid.UUID) error
	CleanupImportGenerations(ctx context.Context, request ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request ScanIssueCleanupRequest) (int64, error)
}

func (request DeleteLibraryRequest) Validate(libraryName string) error {
	if request.LibraryID == uuid.Nil {
		return ValidationError("libraryId is required")
	}
	if strings.TrimSpace(request.Confirm) != strings.TrimSpace(libraryName) {
		return ValidationError("confirm must match the library name")
	}
	return nil
}

func (request ScanIssueCleanupRequest) Validate() error {
	if request.LibraryID == uuid.Nil && request.GenerationID == uuid.Nil {
		return ValidationError("libraryId or generationId is required")
	}
	return nil
}
