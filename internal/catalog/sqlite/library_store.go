package catalogsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage/sqlite"
)

type LibraryStore struct {
	db  *sqlite.DB
	now func() time.Time
}

func NewLibraryStore(db *sqlite.DB) *LibraryStore {
	return &LibraryStore{db: db, now: time.Now}
}

func (store *LibraryStore) Create(ctx context.Context, library catalog.Library) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO libraries (
			id, name, kind, source_type, root_path, catalog_path,
			covers_path, parser_profile, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		encodeUUID(library.ID),
		library.Name,
		string(library.Kind),
		string(library.SourceType),
		library.RootPath,
		library.CatalogPath,
		library.CoversPath,
		string(library.ParserProfile),
		library.Enabled,
		formatTime(library.CreatedAt),
		formatTime(library.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("insert library: %w", err)
	}
	return nil
}

func (store *LibraryStore) Update(ctx context.Context, library catalog.Library) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE libraries SET
			name = ?, root_path = ?, catalog_path = ?, covers_path = ?,
			parser_profile = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`,
		library.Name,
		library.RootPath,
		library.CatalogPath,
		library.CoversPath,
		string(library.ParserProfile),
		library.Enabled,
		formatTime(library.UpdatedAt),
		encodeUUID(library.ID),
	)
	if err != nil {
		return fmt.Errorf("update library: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check update result: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, library.ID)
	}
	return nil
}

func (store *LibraryStore) Get(ctx context.Context, id uuid.UUID) (catalog.Library, error) {
	row := store.db.Reader().QueryRowContext(ctx, `
		SELECT
			id, name, kind, source_type, root_path, catalog_path,
			covers_path, parser_profile, enabled, active_generation_id,
			created_at, updated_at
		FROM libraries
		WHERE id = ?
	`, encodeUUID(id))

	library, err := scanLibrary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.Library{}, fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, id)
	}
	if err != nil {
		return catalog.Library{}, fmt.Errorf("get library: %w", err)
	}
	return library, nil
}

func (store *LibraryStore) List(ctx context.Context) ([]catalog.Library, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			id, name, kind, source_type, root_path, catalog_path,
			covers_path, parser_profile, enabled, active_generation_id,
			created_at, updated_at
		FROM libraries
		ORDER BY name COLLATE NOCASE, id
	`)
	if err != nil {
		return nil, fmt.Errorf("query libraries: %w", err)
	}
	defer rows.Close()

	libraries := make([]catalog.Library, 0)
	for rows.Next() {
		library, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		libraries = append(libraries, library)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate libraries: %w", err)
	}
	return libraries, nil
}

type libraryScanner interface {
	Scan(dest ...any) error
}

func scanLibrary(scanner libraryScanner) (catalog.Library, error) {
	var (
		library       catalog.Library
		idValue       []byte
		activeIDValue []byte
		enabled       bool
		createdAt     string
		updatedAt     string
	)

	err := scanner.Scan(
		&idValue,
		&library.Name,
		&library.Kind,
		&library.SourceType,
		&library.RootPath,
		&library.CatalogPath,
		&library.CoversPath,
		&library.ParserProfile,
		&enabled,
		&activeIDValue,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return catalog.Library{}, fmt.Errorf("scan library: %w", err)
	}

	library.ID, err = decodeUUID(idValue)
	if err != nil {
		return catalog.Library{}, fmt.Errorf("decode library ID: %w", err)
	}
	if len(activeIDValue) != 0 {
		activeID, err := decodeUUID(activeIDValue)
		if err != nil {
			return catalog.Library{}, fmt.Errorf("decode active generation ID: %w", err)
		}
		library.ActiveGenerationID = &activeID
	}

	library.Enabled = enabled
	library.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return catalog.Library{}, fmt.Errorf("parse library created_at: %w", err)
	}
	library.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return catalog.Library{}, fmt.Errorf("parse library updated_at: %w", err)
	}
	return library, nil
}

func encodeUUID(id uuid.UUID) []byte {
	value := make([]byte, 16)
	copy(value, id[:])
	return value
}

func decodeUUID(value []byte) (uuid.UUID, error) {
	if len(value) != 16 {
		return uuid.UUID{}, fmt.Errorf("UUID must contain 16 bytes, got %d", len(value))
	}
	var id uuid.UUID
	copy(id[:], value)
	return id, nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}
