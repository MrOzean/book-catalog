package catalogsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage/sqlite"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "catalog.sqlite") }

// LibraryStore — SQLite-хранилище библиотек. Чтение идёт через пул readers,
// запись — через единственный writer.
type LibraryStore struct {
	db  *sqlite.DB
	now func() time.Time
}

// NewLibraryStore создаёт хранилище библиотек поверх подключения к SQLite.
func NewLibraryStore(db *sqlite.DB) *LibraryStore {
	return &LibraryStore{db: db, now: time.Now}
}

// Create вставляет новую запись библиотеки.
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
		logger().Error("insert library failed", "library_id", library.ID, "error", err)
		return fmt.Errorf("insert library: %w", err)
	}
	logger().Debug("library inserted", "library_id", library.ID, "name", library.Name)
	return nil
}

// Update обновляет изменяемые поля библиотеки. Возвращает
// ErrLibraryNotFound, если запись не найдена.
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
		logger().Error("update library failed", "library_id", library.ID, "error", err)
		return fmt.Errorf("update library: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check update result: %w", err)
	}
	if affected == 0 {
		logger().Warn("library update affected no rows", "library_id", library.ID)
		return fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, library.ID)
	}
	return nil
}

// Get возвращает библиотеку по UUID. Возвращает ErrLibraryNotFound,
// если запись не найдена.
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
		logger().Debug("library not found", "library_id", id)
		return catalog.Library{}, fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, id)
	}
	if err != nil {
		logger().Error("get library failed", "library_id", id, "error", err)
		return catalog.Library{}, fmt.Errorf("get library: %w", err)
	}
	return library, nil
}

// List возвращает все библиотеки, отсортированные по имени без учёта
// регистра.
func (store *LibraryStore) List(ctx context.Context) ([]catalog.Library, error) {
	return store.queryLibraries(ctx, "", nil)
}

// ListByKind возвращает библиотеки одного типа содержимого, отсортированные
// по имени без учёта регистра.
func (store *LibraryStore) ListByKind(ctx context.Context, kind catalog.LibraryKind) ([]catalog.Library, error) {
	return store.queryLibraries(ctx, "WHERE kind = ?", string(kind))
}

// queryLibraries выполняет выборку библиотек с опциональным WHERE-фильтром.
// Сортировка по имени регистронезависимая: COLLATE NOCASE, далее id
// как стабильный тай-брейкер для одинаковых имён.
func (store *LibraryStore) queryLibraries(ctx context.Context, where string, arg any) ([]catalog.Library, error) {
	query := `
		SELECT
			id, name, kind, source_type, root_path, catalog_path,
			covers_path, parser_profile, enabled, active_generation_id,
			created_at, updated_at
		FROM libraries
	` + where + `
		ORDER BY name COLLATE NOCASE, id
	`
	var rows *sql.Rows
	var err error
	if arg == nil {
		rows, err = store.db.Reader().QueryContext(ctx, query)
	} else {
		rows, err = store.db.Reader().QueryContext(ctx, query, arg)
	}
	if err != nil {
		logger().Error("query libraries failed", "error", err)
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
	logger().Debug("libraries loaded", "count", len(libraries))
	return libraries, nil
}

// libraryScanner — общий интерфейс сканирования строки (*sql.Row и
// *sql.Rows), чтобы scanLibrary работал и для Get, и для List.
type libraryScanner interface {
	Scan(dest ...any) error
}

// scanLibrary сканирует строку таблицы libraries. UUID приходят 16-байтовыми
// BLOB, время — строками в формате RFC3339Nano.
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
		logger().Warn("corrupt library ID in database", "error", err)
		return catalog.Library{}, fmt.Errorf("decode library ID: %w", err)
	}
	if len(activeIDValue) != 0 {
		activeID, err := decodeUUID(activeIDValue)
		if err != nil {
			logger().Warn("corrupt active generation ID in database", "error", err)
			return catalog.Library{}, fmt.Errorf("decode active generation ID: %w", err)
		}
		library.ActiveGenerationID = &activeID
	}

	library.Enabled = enabled
	library.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		logger().Warn("corrupt library created_at in database", "error", err)
		return catalog.Library{}, fmt.Errorf("parse library created_at: %w", err)
	}
	library.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		logger().Warn("corrupt library updated_at in database", "error", err)
		return catalog.Library{}, fmt.Errorf("parse library updated_at: %w", err)
	}
	return library, nil
}

// encodeUUID сериализует UUID в 16-байтовый BLOB для хранения в SQLite.
func encodeUUID(id uuid.UUID) []byte {
	value := make([]byte, 16)
	copy(value, id[:])
	return value
}

// decodeUUID восстанавливает UUID из 16-байтового BLOB; иные длины
// свидетельствуют о повреждении данных.
func decodeUUID(value []byte) (uuid.UUID, error) {
	if len(value) != 16 {
		return uuid.UUID{}, fmt.Errorf("UUID must contain 16 bytes, got %d", len(value))
	}
	var id uuid.UUID
	copy(id[:], value)
	return id, nil
}

// formatTime сериализует время в строку RFC3339Nano (UTC) для хранения
// в TEXT-колонках схемы.
func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

// parseTime разбирает строку RFC3339Nano из TEXT-колонки схемы.
func parseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}
