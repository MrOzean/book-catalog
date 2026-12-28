package catalogsqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/storage/sqlite"
)

// PublicationStore — SQLite-хранилище публикаций, media-файлов, поколений
// импорта и записей о проблемах сканирования. Логирование минимально:
// Error по ошибкам, Warn по проблемным данным, Debug на границах длительных
// операций — горячие выборки не спамят.
type PublicationStore struct {
	db  *sqlite.DB
	now func() time.Time

	// chunkSize — сколько записей импорта накапливается в одной транзакции
	// staging-сессии (см. SetImportChunkSize).
	chunkSize int

	// activeImports — поколения, импортируемые прямо сейчас этим процессом.
	// Фоновый recovery (RecoverInterruptedImports) пропускает их: staging-
	// поколение живого импорта нельзя «прибирать». Поколения, оставшиеся
	// от упавшего процесса, в реестре отсутствуют — их recovery и чинит.
	importsMu     sync.Mutex
	activeImports map[uuid.UUID]struct{}

	// genreResolver сопоставляет сырые значения жанров с каноническими ID.
	// По умолчанию — встроенный справочник без БД; рабочий сервер задаёт
	// сервис genres поверх genres.sqlite.
	genreResolver catalog.GenreResolver
}

// defaultImportChunkSize — размер чанка импорта по умолчанию.
const defaultImportChunkSize = 500

// NewPublicationStore создаёт хранилище публикаций поверх подключения
// к SQLite.
func NewPublicationStore(db *sqlite.DB) *PublicationStore {
	return &PublicationStore{
		db:            db,
		now:           time.Now,
		chunkSize:     defaultImportChunkSize,
		activeImports: make(map[uuid.UUID]struct{}),
		genreResolver: genres.NewBuiltinResolver(),
	}
}

// SetGenreResolver задаёт резолвер жанров (обычно genres.Service).
func (store *PublicationStore) SetGenreResolver(resolver catalog.GenreResolver) {
	if resolver != nil {
		store.genreResolver = resolver
	}
}

// SetImportChunkSize задаёт размер чанка импорта: столько записей
// (публикаций и проблем сканирования) накапливается в одной транзакции
// staging-сессии, затем чанк коммитится и освобождает writer-соединение
// для остальных писателей. Значения меньше 1 игнорируются.
func (store *PublicationStore) SetImportChunkSize(size int) {
	if size >= 1 {
		store.chunkSize = size
	}
}

// registerActiveImport помечает поколение как импортируемое этим процессом.
// Вызывается до вставки строки поколения, чтобы recovery-воркер не увидел
// «осиротевшее» staging-поколение живого импорта.
func (store *PublicationStore) registerActiveImport(generationID uuid.UUID) {
	store.importsMu.Lock()
	defer store.importsMu.Unlock()
	store.activeImports[generationID] = struct{}{}
}

// unregisterActiveImport снимает пометку активного импорта.
func (store *PublicationStore) unregisterActiveImport(generationID uuid.UUID) {
	store.importsMu.Lock()
	defer store.importsMu.Unlock()
	delete(store.activeImports, generationID)
}

// isActiveImport проверяет, импортируется ли поколение этим процессом.
func (store *PublicationStore) isActiveImport(generationID uuid.UUID) bool {
	store.importsMu.Lock()
	defer store.importsMu.Unlock()
	_, ok := store.activeImports[generationID]
	return ok
}

// SetImportSkipped фиксирует число пропущенных записей в строке поколения.
// Вызывается после Commit/FailImport, когда staging-транзакция уже закрыта.
func (store *PublicationStore) SetImportSkipped(
	ctx context.Context,
	generationID uuid.UUID,
	skipped int,
) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		UPDATE import_generations SET skipped_count = ? WHERE id = ?
	`, skipped, encodeUUID(generationID))
	if err != nil {
		logger().Error("set import skipped count failed", "generation_id", generationID, "error", err)
		return fmt.Errorf("set import skipped count: %w", err)
	}
	return nil
}

// LibraryStats собирает агрегированную статистику библиотеки тяжёлыми
// запросами по требованию. Запросы независимы и выполняются параллельно
// по пулу readers; суммарное время ≈ самому медленному запросу, а не сумме.
// Жанры ограничены топ-100, языки — полным списком.
func (store *PublicationStore) LibraryStats(
	ctx context.Context,
	libraryID uuid.UUID,
) (catalog.LibraryStats, error) {
	startedAt := time.Now()
	stats := catalog.LibraryStats{LibraryID: libraryID}
	encodedID := encodeUUID(libraryID)
	logger().Debug("collecting library stats", "library_id", libraryID)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	run := func(index int, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[index] = fn()
		}()
	}

	run(0, func() error {
		return store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM publications WHERE library_id = ? AND deleted = 0
		`, encodedID).Scan(&stats.Publications)
	})

	run(1, func() error {
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT f.availability, COUNT(*)
			FROM media_files f
			JOIN publications p ON p.id = f.publication_id
			WHERE p.library_id = ? AND p.deleted = 0
			GROUP BY f.availability
		`, encodedID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var availability string
			var count int64
			if err := rows.Scan(&availability, &count); err != nil {
				return err
			}
			switch availability {
			case "available":
				stats.AvailableFiles = count
			case "missing":
				stats.MissingFiles = count
			}
		}
		return rows.Err()
	})

	run(2, func() error {
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT f.format, COUNT(*)
			FROM media_files f
			JOIN publications p ON p.id = f.publication_id
			WHERE p.library_id = ? AND p.deleted = 0
			GROUP BY f.format
			ORDER BY COUNT(*) DESC
		`, encodedID)
		if err != nil {
			return err
		}
		var scanErr error
		stats.Formats, scanErr = scanStatCounts(rows)
		return scanErr
	})

	run(3, func() error {
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT language, COUNT(*)
			FROM publications
			WHERE library_id = ? AND deleted = 0 AND language != ''
			GROUP BY language
			ORDER BY COUNT(*) DESC
		`, encodedID)
		if err != nil {
			return err
		}
		var scanErr error
		stats.Languages, scanErr = scanStatCounts(rows)
		return scanErr
	})

	run(4, func() error {
		// Жанры ограничены топ-100, чтобы не раздувать ответ при большом
		// числе уникальных значений.
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT name, COUNT(*) FROM (
				SELECT pg.genre_id AS name
				FROM publication_genres pg
				JOIN publications p ON p.id = pg.publication_id
				WHERE p.library_id = ? AND p.deleted = 0
				UNION ALL
				SELECT rg.display AS name
				FROM publication_raw_genres prg
				JOIN raw_genres rg ON rg.id = prg.raw_id
				JOIN publications p ON p.id = prg.publication_id
				WHERE p.library_id = ? AND p.deleted = 0
			)
			GROUP BY name
			ORDER BY COUNT(*) DESC
			LIMIT 100
		`, encodedID, encodedID)
		if err != nil {
			return err
		}
		var scanErr error
		stats.Genres, scanErr = scanStatCounts(rows)
		return scanErr
	})

	run(5, func() error {
		return store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(DISTINCT pc.contributor_id)
			FROM publication_contributors pc
			JOIN publications p ON p.id = pc.publication_id
			WHERE p.library_id = ? AND p.deleted = 0 AND pc.role = 'author'
		`, encodedID).Scan(&stats.Authors)
	})

	run(6, func() error {
		return store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(DISTINCT series_name)
			FROM publications
			WHERE library_id = ? AND deleted = 0 AND series_name != ''
		`, encodedID).Scan(&stats.Series)
	})

	run(7, func() error {
		return store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM scan_issues WHERE library_id = ?
		`, encodedID).Scan(&stats.Issues)
	})

	wg.Wait()
	for index, err := range errs {
		if err != nil {
			logger().Error("library stats query failed", "library_id", libraryID, "query_index", index, "error", err)
			return catalog.LibraryStats{}, fmt.Errorf("stats query %d: %w", index, err)
		}
	}

	var last struct {
		id        []byte
		revision  int64
		status    string
		skipped   sql.NullInt64
		startedAt string
		finished  sql.NullString
		genErr    sql.NullString
	}
	scanErr := store.db.Reader().QueryRowContext(ctx, `
		SELECT id, revision, status, skipped_count, started_at, finished_at, error
		FROM import_generations
		WHERE library_id = ?
		ORDER BY revision DESC
		LIMIT 1
	`, encodedID).Scan(&last.id, &last.revision, &last.status, &last.skipped,
		&last.startedAt, &last.finished, &last.genErr)
	if scanErr != nil && !errors.Is(scanErr, sql.ErrNoRows) {
		logger().Error("load last import generation failed", "library_id", libraryID, "error", scanErr)
		return catalog.LibraryStats{}, fmt.Errorf("load last import: %w", scanErr)
	}
	if scanErr == nil {
		generationID, err := decodeUUID(last.id)
		if err != nil {
			return catalog.LibraryStats{}, fmt.Errorf("decode last import ID: %w", err)
		}
		started, err := parseTime(last.startedAt)
		if err != nil {
			return catalog.LibraryStats{}, fmt.Errorf("parse last import started_at: %w", err)
		}
		generation := catalog.ImportGeneration{
			ID:        generationID,
			LibraryID: libraryID,
			Revision:  last.revision,
			Status:    catalog.GenerationStatus(last.status),
			StartedAt: started,
		}
		if last.skipped.Valid {
			generation.SkippedCount = int(last.skipped.Int64)
		}
		if last.finished.Valid {
			finished, err := parseTime(last.finished.String)
			if err != nil {
				return catalog.LibraryStats{}, fmt.Errorf("parse last import finished_at: %w", err)
			}
			generation.FinishedAt = &finished
		}
		if last.genErr.Valid {
			generation.Error = last.genErr.String
		}
		stats.LastImport = &generation
	}

	logger().Debug("library stats collected",
		"library_id", libraryID,
		"duration", time.Since(startedAt),
		"publications", stats.Publications,
	)
	return stats, nil
}

// scanStatCounts считывает строки «значение → количество» в StatCount.
func scanStatCounts(rows *sql.Rows) ([]catalog.StatCount, error) {
	defer rows.Close()
	counts := make([]catalog.StatCount, 0, 16)
	for rows.Next() {
		var count catalog.StatCount
		if err := rows.Scan(&count.Name, &count.Count); err != nil {
			return nil, fmt.Errorf("scan stat count: %w", err)
		}
		counts = append(counts, count)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stat counts: %w", err)
	}
	if counts == nil {
		counts = []catalog.StatCount{}
	}
	return counts, nil
}

// Используется файловым слоем для построения локатора перед отдачей.
func (store *PublicationStore) GetMediaFile(
	ctx context.Context,
	fileID uuid.UUID,
) (catalog.MediaFile, uuid.UUID, error) {
	var (
		file      catalog.MediaFile
		fileIDRaw []byte
		pubIDRaw  []byte
		libIDRaw  []byte
		mtime     sql.NullInt64
		createdAt string
		updatedAt string
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT
			f.id, f.publication_id, p.library_id, f.source_item_key,
			f.relative_path, f.archive_path, f.inner_path, f.insno,
			f.container_kind, f.format, f.size, f.mtime, f.hash, f.availability,
			f.created_at, f.updated_at
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE f.id = ?
	`, encodeUUID(fileID)).Scan(
		&fileIDRaw,
		&pubIDRaw,
		&libIDRaw,
		&file.SourceItemKey,
		&file.RelativePath,
		&file.ArchivePath,
		&file.InnerPath,
		&file.Insno,
		&file.ContainerKind,
		&file.Format,
		&file.Size,
		&mtime,
		&file.Hash,
		&file.Availability,
		&createdAt,
		&updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("%w: %s", catalog.ErrMediaFileNotFound, fileID)
	}
	if err != nil {
		logger().Error("query media file failed", "error", err)
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("query media file: %w", err)
	}
	if file.ID, err = decodeUUID(fileIDRaw); err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("decode media file ID: %w", err)
	}
	if file.PublicationID, err = decodeUUID(pubIDRaw); err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("decode media file publication ID: %w", err)
	}
	libraryID, err := decodeUUID(libIDRaw)
	if err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("decode media file library ID: %w", err)
	}
	if mtime.Valid {
		file.Mtime = time.Unix(mtime.Int64, 0).UTC()
	}
	if file.CreatedAt, err = parseTime(createdAt); err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("parse media file created_at: %w", err)
	}
	if file.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("parse media file updated_at: %w", err)
	}
	return file, libraryID, nil
}

// GetFileOrigin возвращает полный контекст media-файла: локатор, библиотека-
// владелец и публикация. Используется диагностическим endpoint'ом origin.
func (store *PublicationStore) GetFileOrigin(
	ctx context.Context,
	fileID uuid.UUID,
) (catalog.FileOrigin, error) {
	var (
		origin    catalog.FileOrigin
		fileIDRaw []byte
		libIDRaw  []byte
		pubIDRaw  []byte
		mtime     sql.NullInt64
		createdAt string
		updatedAt string
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT
			f.id, f.publication_id, f.source_item_key,
			f.relative_path, f.archive_path, f.inner_path, f.insno,
			f.container_kind, f.format, f.size, f.mtime, f.availability,
			f.created_at, f.updated_at,
			l.id, l.name, l.kind, l.source_type, l.root_path,
			p.id, p.title, p.libid
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		JOIN libraries l ON l.id = p.library_id
		WHERE f.id = ?
	`, encodeUUID(fileID)).Scan(
		&fileIDRaw,
		&pubIDRaw,
		&origin.File.SourceItemKey,
		&origin.File.RelativePath,
		&origin.File.ArchivePath,
		&origin.File.InnerPath,
		&origin.File.Insno,
		&origin.File.ContainerKind,
		&origin.File.Format,
		&origin.File.Size,
		&mtime,
		&origin.File.Availability,
		&createdAt,
		&updatedAt,
		&libIDRaw,
		&origin.LibraryName,
		&origin.LibraryKind,
		&origin.LibrarySourceType,
		&origin.LibraryRootPath,
		&pubIDRaw,
		&origin.PublicationTitle,
		&origin.PublicationLibID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.FileOrigin{}, fmt.Errorf("%w: %s", catalog.ErrMediaFileNotFound, fileID)
	}
	if err != nil {
		logger().Error("query file origin failed", "error", err)
		return catalog.FileOrigin{}, fmt.Errorf("query file origin: %w", err)
	}
	if origin.File.ID, err = decodeUUID(fileIDRaw); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("decode media file ID: %w", err)
	}
	if origin.File.PublicationID, err = decodeUUID(pubIDRaw); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("decode publication ID: %w", err)
	}
	if origin.LibraryID, err = decodeUUID(libIDRaw); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("decode library ID: %w", err)
	}
	if origin.PublicationID, err = decodeUUID(pubIDRaw); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("decode origin publication ID: %w", err)
	}
	if mtime.Valid {
		origin.File.Mtime = time.Unix(mtime.Int64, 0).UTC()
	}
	if origin.File.CreatedAt, err = parseTime(createdAt); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("parse media file created_at: %w", err)
	}
	if origin.File.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return catalog.FileOrigin{}, fmt.Errorf("parse media file updated_at: %w", err)
	}
	return origin, nil
}

// GetCoverSource возвращает контекст извлечения обложки media-файла:
// внешний каталог обложек библиотеки (по LIBID) и формат для встроенного
// извлечения. Используется сервисом covers.
func (store *PublicationStore) GetCoverSource(
	ctx context.Context,
	fileID uuid.UUID,
) (catalog.CoverSource, error) {
	var (
		source catalog.CoverSource
		mtime  sql.NullInt64
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT
			f.format, f.availability, f.mtime, f.source_item_key,
			f.archive_path, f.inner_path,
			l.root_path, l.covers_path, p.libid
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		JOIN libraries l ON l.id = p.library_id
		WHERE f.id = ?
	`, encodeUUID(fileID)).Scan(
		&source.Format,
		&source.Availability,
		&mtime,
		&source.SourceItemKey,
		&source.ArchivePath,
		&source.InnerPath,
		&source.RootPath,
		&source.CoversPath,
		&source.LibID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.CoverSource{}, fmt.Errorf("%w: %s", catalog.ErrMediaFileNotFound, fileID)
	}
	if err != nil {
		logger().Error("query cover source failed", "error", err)
		return catalog.CoverSource{}, fmt.Errorf("query cover source: %w", err)
	}
	if mtime.Valid {
		source.Mtime = time.Unix(mtime.Int64, 0).UTC()
	}
	return source, nil
}

// BeginImport открывает staging-сессию импорта: фиксирует поколение с новой
// ревизией (видно в истории как staging всё время импорта) и открывает
// первую транзакцию-чанк массовой записи. Прежние публикации НЕ помечаются
// удалёнными заранее: каталог остаётся видимым всё время импорта, а
// «исчезнувшие из источника» книги помечаются одной инвертированной
// операцией в финальном Commit. Активация поколения — только в Commit.
func (store *PublicationStore) BeginImport(ctx context.Context, libraryID uuid.UUID) (catalog.PublicationImportSession, error) {
	now := store.now().UTC()

	var revision int64
	err := store.db.Writer().QueryRowContext(ctx, `
		SELECT COALESCE(MAX(revision), 0) + 1
		FROM import_generations
		WHERE library_id = ?
	`, encodeUUID(libraryID)).Scan(&revision)
	if err != nil {
		logger().Error("calculate import revision failed", "library_id", libraryID, "error", err)
		return nil, fmt.Errorf("calculate import revision: %w", err)
	}

	generationID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate import generation UUIDv7: %w", err)
	}
	generation := catalog.ImportGeneration{
		ID:        generationID,
		LibraryID: libraryID,
		Revision:  revision,
		Status:    catalog.GenerationStatusStaging,
		StartedAt: now,
	}

	// Реестр активных импортов пополняется до вставки строки поколения:
	// recovery-воркер не должен принять живой импорт за прерванный.
	store.registerActiveImport(generationID)

	// Строка поколения фиксируется сразу и отдельно от данных: при падении
	// процесса фоновый recovery находит её по статусу staging.
	_, err = store.db.Writer().ExecContext(ctx, `
		INSERT INTO import_generations (
			id, library_id, revision, status, fingerprint,
			started_at, finished_at, error
		) VALUES (?, ?, ?, ?, ?, ?, NULL, '')
	`,
		encodeUUID(generation.ID),
		encodeUUID(generation.LibraryID),
		generation.Revision,
		string(generation.Status),
		generation.Fingerprint,
		formatTime(generation.StartedAt),
	)
	if err != nil {
		store.unregisterActiveImport(generationID)
		logger().Error("insert import generation failed",
			"library_id", libraryID, "generation_id", generationID, "error", err)
		return nil, fmt.Errorf("insert import generation: %w", err)
	}

	session := &publicationImportSession{
		store:      store,
		generation: generation,
		libraryID:  libraryID,
		now:        func() time.Time { return store.now().UTC() },
	}

	logger().Debug("import session started",
		"library_id", libraryID,
		"generation_id", generation.ID,
		"revision", revision,
	)
	return session, nil
}

// importStatements — подготовленные выражения массовой записи чанка
// импорта. Привязаны к транзакции и пересоздаются на каждый чанк.
type importStatements struct {
	tx                    *sql.Tx
	insertPublication     *sql.Stmt
	insertMediaFile       *sql.Stmt
	setAvailableFormat    *sql.Stmt
	insertContributor     *sql.Stmt
	insertContributorLink *sql.Stmt
	insertScanIssue       *sql.Stmt
	deleteAuthors         *sql.Stmt
}

// prepareImportStatements готовит выражения массовой записи в транзакции
// чанка. Владение транзакцией остаётся у вызывающего: при ошибке он же
// делает Rollback.
func prepareImportStatements(ctx context.Context, tx *sql.Tx) (*importStatements, error) {
	// Upsert по естественному ключу (library_id, source_item_key): повторный
	// импорт обновляет существующую запись, а не плодит дубликаты.
	// RETURNING id, created_at отдаёт стабильный ID записи и время создания.
	// available_format сбрасывается в '': upsert публикации начинает новое
	// поколение, колонка выставится следом upsert'ом её файла (см.
	// setAvailableFormat) — так она всегда отражает файлы активного поколения.
	insertPublication, err := tx.PrepareContext(ctx, `
		INSERT INTO publications (
			id, library_id, generation_id, source_item_key,
			title, sort_title, annotation, annotation_checked, language, publication_type,
			year, rating, isbn, series_name, sort_series_name, series_number,
			genres, keywords, libid, raw_data, deleted, available_format,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '{}', 0, '', ?, ?)
		ON CONFLICT (library_id, source_item_key) DO UPDATE SET
			generation_id = excluded.generation_id,
			title = excluded.title,
			sort_title = excluded.sort_title,
			-- Аннотация: свежий разбор метаданных (folder-импорт, checked=1)
			-- перезаписывает; запись без разбора (INPX, checked=0) сохраняет
			-- аннотацию, извлечённую фоновой задачей library.annotations.
			annotation = CASE
				WHEN excluded.annotation_checked = 1 THEN excluded.annotation
				ELSE publications.annotation
			END,
			annotation_checked = MAX(publications.annotation_checked, excluded.annotation_checked),
			language = excluded.language,
			publication_type = excluded.publication_type,
			year = excluded.year,
			rating = excluded.rating,
			isbn = excluded.isbn,
			series_name = excluded.series_name,
			sort_series_name = excluded.sort_series_name,
			series_number = excluded.series_number,
			genres = excluded.genres,
			keywords = excluded.keywords,
			libid = excluded.libid,
			raw_data = excluded.raw_data,
			deleted = 0,
			available_format = '',
			updated_at = excluded.updated_at
		RETURNING id, created_at
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare publication upsert: %w", err)
	}

	insertMediaFile, err := tx.PrepareContext(ctx, `
		INSERT INTO media_files (
			id, publication_id, generation_id, source_item_key,
			relative_path, archive_path, inner_path, insno,
			container_kind, format, size, mtime, hash,
			availability, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (publication_id, relative_path) DO UPDATE SET
			generation_id = excluded.generation_id,
			source_item_key = excluded.source_item_key,
			archive_path = excluded.archive_path,
			inner_path = excluded.inner_path,
			insno = excluded.insno,
			container_kind = excluded.container_kind,
			format = excluded.format,
			-- Контентный хэш: свежий от сканера принимается всегда; иначе
			-- сохраняется, пока файл неизменен (size+mtime), и сбрасывается
			-- при изменении — фоновая задача library.hash_files пересчитает.
			hash = CASE
				WHEN excluded.hash != '' THEN excluded.hash
				WHEN excluded.size != media_files.size OR excluded.mtime != media_files.mtime THEN ''
				ELSE media_files.hash
			END,
			size = excluded.size,
			mtime = excluded.mtime,
			availability = excluded.availability,
			updated_at = excluded.updated_at
		RETURNING id, created_at
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare media insert: %w", err)
	}

	// setAvailableFormat выставляет материализованный формат доступного
	// файла после upsert'а файла. MAX(...) — детерминированный агрегат по
	// файлам публикации (как в бэкфилле и пересчёте availability): пустая
	// строка недоступного файла никогда не затирает формат доступного.
	setAvailableFormat, err := tx.PrepareContext(ctx, `
		UPDATE publications SET available_format = MAX(available_format, ?)
		WHERE id = ?
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare available format update: %w", err)
	}

	insertContributor, err := tx.PrepareContext(ctx, `
		INSERT INTO contributors (id, canonical_name, sort_name)
		VALUES (?, ?, ?)
		ON CONFLICT (canonical_name) DO UPDATE SET
			sort_name = CASE
				WHEN excluded.sort_name != '' THEN excluded.sort_name
				ELSE contributors.sort_name
			END
		RETURNING id
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare contributor upsert: %w", err)
	}

	insertContributorLink, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO publication_contributors (
			publication_id, contributor_id, role
		) VALUES (?, ?, ?)
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare contributor link insert: %w", err)
	}

	insertScanIssue, err := tx.PrepareContext(ctx, `
		INSERT INTO scan_issues (
			id, library_id, generation_id, path, code, message, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare scan issue insert: %w", err)
	}

	deleteAuthors, err := tx.PrepareContext(ctx, `
		DELETE FROM publication_contributors
		WHERE publication_id = ? AND role = 'author'
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare author link delete: %w", err)
	}

	return &importStatements{
		tx:                    tx,
		insertPublication:     insertPublication,
		insertMediaFile:       insertMediaFile,
		setAvailableFormat:    setAvailableFormat,
		insertContributor:     insertContributor,
		insertContributorLink: insertContributorLink,
		insertScanIssue:       insertScanIssue,
		deleteAuthors:         deleteAuthors,
	}, nil
}

// publicationImportSession — реализация catalog.PublicationImportSession
// с буферизованными чанками: записи копятся в памяти, а транзакция
// открывается только на запись готового чанка (chunkSize записей) и сразу
// коммитится. Всё время сканирования источника (минуты на большой
// библиотеке) writer-соединение свободно — очередь писателей (создание
// библиотеки, настройки) обслуживается, не дожидаясь конца импорта.
// Откат после закоммиченных чанков невозможен — вместо него Rollback
// перепривязывает строки failed-поколения обратно к активному
// (см. repointGeneration).
type publicationImportSession struct {
	store      *PublicationStore
	generation catalog.ImportGeneration
	libraryID  uuid.UUID
	now        func() time.Time

	pendingPublications []catalog.Publication
	pendingIssues       []catalog.ScanIssue

	committedChunks int
	importedCount   int
	issueCount      int
	closed          bool
	// flushDuration — суммарное время записи чанков в базу. Вместе с общей
	// длительностью импорта показывает расклад «сканирование против записи»:
	// по нему видно, что тормозит — источник (диск/разбор) или SQLite.
	flushDuration time.Duration
}

// Generation возвращает поколение, в которое пишет сессия.
func (session *publicationImportSession) Generation() catalog.ImportGeneration {
	return session.generation
}

// flushChunk записывает буферизованные публикации и проблемы одной
// транзакцией и очищает буферы. Пустой буфер — no-op (без транзакции).
func (session *publicationImportSession) flushChunk(ctx context.Context) error {
	if len(session.pendingPublications) == 0 && len(session.pendingIssues) == 0 {
		return nil
	}
	startedAt := time.Now()
	defer func() { session.flushDuration += time.Since(startedAt) }()

	tx, err := session.store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		logger().Error("begin import chunk transaction failed",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return fmt.Errorf("begin import transaction: %w", err)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		logger().Error("import chunk failed, transaction rolled back",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return err
	}

	statements, err := prepareImportStatements(ctx, tx)
	if err != nil {
		return rollback(err)
	}
	for _, publication := range session.pendingPublications {
		if err := session.writePublication(ctx, statements, publication); err != nil {
			return rollback(err)
		}
	}
	for _, issue := range session.pendingIssues {
		if err := session.writeIssue(ctx, statements, issue); err != nil {
			return rollback(err)
		}
	}
	if err := tx.Commit(); err != nil {
		logger().Error("commit import chunk failed",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return fmt.Errorf("commit import chunk: %w", err)
	}

	session.committedChunks++
	session.pendingPublications = session.pendingPublications[:0]
	session.pendingIssues = session.pendingIssues[:0]
	logger().Debug("import chunk committed",
		"library_id", session.libraryID,
		"generation_id", session.generation.ID,
		"chunks", session.committedChunks,
		"imported", session.importedCount,
		"duration", time.Since(startedAt),
	)
	return nil
}

// flushIfFull сбрасывает буфер, когда он достиг размера чанка.
func (session *publicationImportSession) flushIfFull(ctx context.Context) error {
	if len(session.pendingPublications)+len(session.pendingIssues) < session.store.chunkSize {
		return nil
	}
	return session.flushChunk(ctx)
}

// AddPublication валидирует публикацию и добавляет её в буфер текущего
// чанка; запись в базу выполняется при заполнении чанка (flushChunk)
// или финальном Commit. Возвращает ошибку при несоответствии библиотеки
// сессии и невалидных обязательных полях.
func (session *publicationImportSession) AddPublication(
	ctx context.Context,
	publication catalog.Publication,
) error {
	if session.closed {
		return errors.New("import session is closed")
	}
	if publication.LibraryID != session.libraryID {
		return fmt.Errorf("publication belongs to library %s, import session belongs to %s", publication.LibraryID, session.libraryID)
	}
	if publication.SourceItemKey == "" || publication.Title == "" {
		return errors.New("publication source item key and title are required")
	}

	session.pendingPublications = append(session.pendingPublications, publication)
	session.importedCount++
	return session.flushIfFull(ctx)
}

// writePublication upsert'ит публикацию и её media-файл в staging-поколение
// в транзакции чанка. Публикации без явного ID получают UUIDv7; пустой
// SortTitle выводится из названия.
func (session *publicationImportSession) writePublication(
	ctx context.Context,
	statements *importStatements,
	publication catalog.Publication,
) error {
	candidateID := publication.ID
	if candidateID == uuid.Nil {
		var err error
		candidateID, err = uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate publication UUIDv7: %w", err)
		}
	}
	if publication.SortTitle == "" {
		publication.SortTitle = strings.ToLower(publication.Title)
	}
	now := session.now()

	// Год 0 означает «не задан»: в колонку пишется NULL, а не 0.
	var yearValue any
	if publication.Year != 0 {
		yearValue = publication.Year
	}
	// Легаси-JSON-колонка genres больше не хранит данные: жанры пишутся в
	// денормализованные таблицы связей (ReplacePublicationGenreInputs).
	// Колонка остаётся пустым массивом до окончательного удаления схемы.
	genresJSON, keywordsJSON, err := encodeStringLists([]string{}, publication.Keywords)
	if err != nil {
		return err
	}

	var (
		publicationID []byte
		createdAt     string
	)
	err = statements.insertPublication.QueryRowContext(ctx,
		encodeUUID(candidateID),
		encodeUUID(publication.LibraryID),
		encodeUUID(session.generation.ID),
		publication.SourceItemKey,
		publication.Title,
		publication.SortTitle,
		publication.Annotation,
		publication.AnnotationChecked,
		publication.Language,
		"",
		yearValue,
		publication.Rating,
		publication.ISBN,
		publication.SeriesName,
		// Фильтр по серии сравнивается с нижним регистром — нормализуем
		// сортируемое имя серии сразу при записи.
		strings.ToLower(publication.SeriesName),
		publication.SeriesNumber,
		genresJSON,
		keywordsJSON,
		publication.LibID,
		formatTime(now),
		formatTime(now),
	).Scan(&publicationID, &createdAt)
	if err != nil {
		return fmt.Errorf("upsert publication: %w", err)
	}

	publication.ID, err = decodeUUID(publicationID)
	if err != nil {
		return fmt.Errorf("decode imported publication ID: %w", err)
	}
	publication.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return fmt.Errorf("parse imported publication created_at: %w", err)
	}
	publication.UpdatedAt = now
	publication.GenerationID = &session.generation.ID

	if publication.ComicSeries != nil {
		seriesID, err := upsertComicSeries(ctx, statements.tx, publication.LibraryID, session.generation.ID, publication.ComicSeries, now)
		if err != nil {
			return err
		}
		publication.ComicSeries.ID = seriesID
		if publication.Comic != nil {
			publication.Comic.SeriesID = &seriesID
		}
	}
	if publication.Comic != nil {
		if err := upsertComicMetadata(ctx, statements.tx, publication.ID, publication.Comic, now); err != nil {
			return err
		}
	}

	if err := session.replaceAuthors(ctx, statements, publication); err != nil {
		return err
	}
	if err := genres.ReplacePublicationGenreInputs(
		ctx,
		statements.tx,
		encodeUUID(publication.ID),
		session.store.genreResolver,
		"import",
		publication.Genres,
	); err != nil {
		return fmt.Errorf("replace publication genres: %w", err)
	}

	if publication.File != nil {
		file := publication.File
		if file.ID == uuid.Nil {
			fileID, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("generate media file UUIDv7: %w", err)
			}
			file.ID = fileID
		}
		if file.SourceItemKey == "" {
			file.SourceItemKey = publication.SourceItemKey
		}
		if file.RelativePath == "" {
			file.RelativePath = publication.SourceItemKey
		}
		if file.Format == "" {
			return fmt.Errorf("media file format is required for %q", publication.SourceItemKey)
		}
		if file.Availability == "" {
			// Импорт всегда видит файлы на диске: доступность по умолчанию
			// available, missing выставляется позже пересчётом по архивам.
			file.Availability = "available"
		}
		file.PublicationID = publication.ID
		file.CreatedAt = publication.CreatedAt
		file.UpdatedAt = publication.UpdatedAt

		var (
			fileID    []byte
			createdAt string
		)
		err = statements.insertMediaFile.QueryRowContext(ctx,
			encodeUUID(file.ID),
			encodeUUID(file.PublicationID),
			encodeUUID(session.generation.ID),
			file.SourceItemKey,
			file.RelativePath,
			file.ArchivePath,
			file.InnerPath,
			file.Insno,
			file.ContainerKind,
			file.Format,
			file.Size,
			file.Mtime.Unix(),
			file.Hash,
			file.Availability,
			formatTime(file.CreatedAt),
			formatTime(file.UpdatedAt),
		).Scan(&fileID, &createdAt)
		if err != nil {
			return fmt.Errorf("upsert media file: %w", err)
		}
		file.ID, err = decodeUUID(fileID)
		if err != nil {
			return fmt.Errorf("decode media file ID: %w", err)
		}
		file.CreatedAt, err = parseTime(createdAt)
		if err != nil {
			return fmt.Errorf("parse media file created_at: %w", err)
		}

		// Материализованный формат дефолтного browse-режима: upsert
		// публикации выше сбросил его в '', доступный файл выставляет свой
		// формат, недоступный не меняет ничего.
		availableFormat := ""
		if file.Availability == "available" {
			availableFormat = file.Format
		}
		if _, err := statements.setAvailableFormat.ExecContext(ctx, availableFormat, encodeUUID(publication.ID)); err != nil {
			return fmt.Errorf("update available format: %w", err)
		}
	}

	return nil
}

// replaceAuthors пересоздаёт состав авторов публикации: старые связи
// с ролью 'author' удаляются, затем каждый автор upsert'ится по каноническому
// имени и привязывается к публикации. Пустые имена пропускаются.
func (session *publicationImportSession) replaceAuthors(
	ctx context.Context,
	statements *importStatements,
	publication catalog.Publication,
) error {
	_, err := statements.deleteAuthors.ExecContext(ctx, encodeUUID(publication.ID))
	if err != nil {
		return fmt.Errorf("remove previous authors: %w", err)
	}

	for index := range publication.Authors {
		author := &publication.Authors[index]
		if strings.TrimSpace(author.Name) == "" {
			continue
		}
		if author.ID == uuid.Nil {
			authorID, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("generate contributor UUIDv7: %w", err)
			}
			author.ID = authorID
		}
		if author.Role == "" {
			author.Role = "author"
		}
		if author.SortName == "" {
			author.SortName = strings.ToLower(author.Name)
		}

		var contributorID []byte
		err = statements.insertContributor.QueryRowContext(ctx,
			encodeUUID(author.ID),
			author.Name,
			author.SortName,
		).Scan(&contributorID)
		if err != nil {
			return fmt.Errorf("upsert contributor %q: %w", author.Name, err)
		}
		author.ID, err = decodeUUID(contributorID)
		if err != nil {
			return fmt.Errorf("decode contributor ID: %w", err)
		}

		_, err = statements.insertContributorLink.ExecContext(ctx,
			encodeUUID(publication.ID),
			encodeUUID(author.ID),
			author.Role,
		)
		if err != nil {
			return fmt.Errorf("link contributor %q: %w", author.Name, err)
		}
	}
	return nil
}

// encodeStringLists сериализует жанры и ключевые слова в JSON-строки для
// TEXT-колонок схемы; nil заменяется пустым массивом, чтобы json.Marshal
// не выдавал null.
func encodeStringLists(genres []string, keywords []string) (string, string, error) {
	if genres == nil {
		genres = []string{}
	}
	if keywords == nil {
		keywords = []string{}
	}
	genresJSON, err := json.Marshal(genres)
	if err != nil {
		return "", "", fmt.Errorf("encode genres: %w", err)
	}
	keywordsJSON, err := json.Marshal(keywords)
	if err != nil {
		return "", "", fmt.Errorf("encode keywords: %w", err)
	}
	return string(genresJSON), string(keywordsJSON), nil
}

// Commit завершает импорт финальным чанком: записывает остаток буфера,
// помечает удалёнными публикации, которых нет в новом поколении, удаляет
// media-файлы предыдущих поколений, активирует текущее поколение в
// библиотеке, помечает его published и фиксирует транзакцию.
func (session *publicationImportSession) Commit(ctx context.Context) error {
	startedAt := time.Now()
	now := session.now()
	session.closed = true
	defer session.store.unregisterActiveImport(session.generation.ID)

	tx, err := session.store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		logger().Error("begin import commit transaction failed",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return fmt.Errorf("begin import commit transaction: %w", err)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		logger().Error("import commit failed, transaction rolled back",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return err
	}

	statements, err := prepareImportStatements(ctx, tx)
	if err != nil {
		return rollback(err)
	}
	for _, publication := range session.pendingPublications {
		if err := session.writePublication(ctx, statements, publication); err != nil {
			return rollback(err)
		}
	}
	for _, issue := range session.pendingIssues {
		if err := session.writeIssue(ctx, statements, issue); err != nil {
			return rollback(err)
		}
	}

	// Инвертированная пометка удаления: всё, до чего импорт не добрался
	// (generation_id остался прежним или NULL), покидает каталог. Раньше
	// вся библиотека помечалась deleted = 1 при BeginImport — в чанкованной
	// модели это было бы видно читателям как исчезновение каталога.
	_, err = tx.ExecContext(ctx, `
		UPDATE publications
		SET deleted = 1
		WHERE library_id = ?
		AND deleted = 0
		AND (generation_id IS NULL OR generation_id != ?)
	`,
		encodeUUID(session.libraryID),
		encodeUUID(session.generation.ID),
	)
	if err != nil {
		logger().Error("mark missing publications deleted failed",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return rollback(fmt.Errorf("mark missing publications deleted: %w", err))
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE comic_series
		SET deleted = 1
		WHERE library_id = ?
		AND deleted = 0
		AND (generation_id IS NULL OR generation_id != ?)
	`,
		encodeUUID(session.libraryID),
		encodeUUID(session.generation.ID),
	)
	if err != nil {
		return rollback(fmt.Errorf("mark missing comic series deleted: %w", err))
	}

	// Файлы, не перезаписанные текущим поколением (generation_id отличается
	// или NULL), физически удаляются — их публикации помечены deleted = 1.
	_, err = tx.ExecContext(ctx, `
		DELETE FROM media_files
		WHERE publication_id IN (
			SELECT id FROM publications WHERE library_id = ?
		)
		AND (generation_id IS NULL OR generation_id != ?)
	`,
		encodeUUID(session.libraryID),
		encodeUUID(session.generation.ID),
	)
	if err != nil {
		logger().Error("remove files from previous generations failed",
			"generation_id", session.generation.ID, "error", err)
		return rollback(fmt.Errorf("remove files from previous generations: %w", err))
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE libraries
		SET active_generation_id = ?, updated_at = ?
		WHERE id = ?
	`,
		encodeUUID(session.generation.ID),
		formatTime(now),
		encodeUUID(session.libraryID),
	)
	if err != nil {
		logger().Error("activate import generation failed",
			"library_id", session.libraryID, "generation_id", session.generation.ID, "error", err)
		return rollback(fmt.Errorf("activate import generation: %w", err))
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE import_generations
		SET status = ?, finished_at = ?, error = ''
		WHERE id = ?
	`,
		string(catalog.GenerationStatusPublished),
		formatTime(now),
		encodeUUID(session.generation.ID),
	)
	if err != nil {
		logger().Error("publish import generation failed",
			"generation_id", session.generation.ID, "error", err)
		return rollback(fmt.Errorf("publish import generation: %w", err))
	}

	if err := tx.Commit(); err != nil {
		logger().Error("commit import transaction failed",
			"generation_id", session.generation.ID, "error", err)
		return fmt.Errorf("commit import transaction: %w", err)
	}
	session.committedChunks++
	session.pendingPublications = nil
	session.pendingIssues = nil

	session.generation.Status = catalog.GenerationStatusPublished
	session.generation.FinishedAt = &now
	// Info, а не Debug: раз в импорт, и это главный источник расклада
	// «сканирование против записи в SQLite»: flush_total_duration против
	// общей длительности импорта из лога importing.
	finalCommitDuration := time.Since(startedAt)
	logger().Info("import staging committed",
		"library_id", session.libraryID,
		"generation_id", session.generation.ID,
		"imported_count", session.importedCount,
		"issue_count", session.issueCount,
		"chunks", session.committedChunks,
		"flush_total_duration", session.flushDuration+finalCommitDuration,
		"final_commit_duration", finalCommitDuration,
	)
	return nil
}

// Rollback отменяет импорт: буферизованные записи просто отбрасываются
// (открытой транзакции у сессии нет), а если часть чанков уже закоммичена —
// их строки перепривязываются обратно к активному поколению (upsert
// переносит существующие строки в failed-поколение, и без перепривязки
// очистка поколений удалила бы живые книги). Ремонт выполняется вне
// контекста запроса: отмена задачи не должна оставлять каталог
// в промежуточном состоянии.
func (session *publicationImportSession) Rollback(ctx context.Context) error {
	if session.closed {
		return nil
	}
	session.closed = true
	defer session.store.unregisterActiveImport(session.generation.ID)

	session.pendingPublications = nil
	session.pendingIssues = nil

	var repairErr error
	if session.committedChunks > 0 {
		repairErr = session.store.repointGeneration(
			context.WithoutCancel(ctx), session.libraryID, session.generation.ID)
	}
	logger().Info("import rolled back",
		"library_id", session.libraryID,
		"generation_id", session.generation.ID,
		"imported_count", session.importedCount,
		"committed_chunks", session.committedChunks,
	)
	return repairErr
}

// repointGeneration перепривязывает публикации и media-файлы поколения
// обратно к активному поколению библиотеки. Используется откатом импорта
// и фоновым recovery прерванных импортов: upsert импорта переносит
// существующие строки в своё поколение, поэтому «удалить строки failed-
// поколения» нельзя — среди них живые книги активного каталога.
func (store *PublicationStore) repointGeneration(
	ctx context.Context,
	libraryID uuid.UUID,
	generationID uuid.UUID,
) error {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin generation repoint transaction: %w", err)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}

	// media_files не хранит library_id — привязка через публикации,
	// поэтому файлы перепривязываются первыми, пока публикации ещё
	// указывают на ремонтируемое поколение.
	if _, err := tx.ExecContext(ctx, `
		UPDATE media_files
		SET generation_id = (
			SELECT active_generation_id FROM libraries WHERE id = ?
		)
		WHERE generation_id = ?
		AND publication_id IN (
			SELECT id FROM publications WHERE library_id = ?
		)
	`, encodeUUID(libraryID), encodeUUID(generationID), encodeUUID(libraryID)); err != nil {
		return rollback(fmt.Errorf("repoint media files: %w", err))
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE publications
		SET generation_id = (
			SELECT active_generation_id FROM libraries WHERE id = ?
		)
		WHERE library_id = ?
		AND generation_id = ?
	`, encodeUUID(libraryID), encodeUUID(libraryID), encodeUUID(generationID)); err != nil {
		return rollback(fmt.Errorf("repoint publications: %w", err))
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE comic_series
		SET generation_id = (
			SELECT active_generation_id FROM libraries WHERE id = ?
		)
		WHERE library_id = ?
		AND generation_id = ?
	`, encodeUUID(libraryID), encodeUUID(libraryID), encodeUUID(generationID)); err != nil {
		return rollback(fmt.Errorf("repoint comic series: %w", err))
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit generation repoint transaction: %w", err)
	}
	return nil
}

// RecoverInterruptedImports прибирает staging-поколения, оставшиеся от
// прерванных импортов (падение процесса, отмена задачи до FailImport):
// перепривязывает их строки к активному поколению и помечает поколения
// failed. Поколения живых импортов этого процесса пропускаются по реестру
// activeImports. Возвращает число прибранных поколений.
func (store *PublicationStore) RecoverInterruptedImports(ctx context.Context) (int, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, library_id FROM import_generations WHERE status = ?
	`, string(catalog.GenerationStatusStaging))
	if err != nil {
		return 0, fmt.Errorf("list staging generations: %w", err)
	}
	type stagingGeneration struct {
		id        uuid.UUID
		libraryID uuid.UUID
	}
	var stale []stagingGeneration
	for rows.Next() {
		var idBytes, libraryBytes []byte
		if err := rows.Scan(&idBytes, &libraryBytes); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan staging generation: %w", err)
		}
		id, err := decodeUUID(idBytes)
		if err != nil {
			rows.Close()
			return 0, fmt.Errorf("decode staging generation ID: %w", err)
		}
		libraryID, err := decodeUUID(libraryBytes)
		if err != nil {
			rows.Close()
			return 0, fmt.Errorf("decode staging generation library ID: %w", err)
		}
		stale = append(stale, stagingGeneration{id: id, libraryID: libraryID})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate staging generations: %w", err)
	}

	recovered := 0
	for _, candidate := range stale {
		if store.isActiveImport(candidate.id) {
			continue
		}
		ok, err := store.recoverStagingGeneration(ctx, candidate.libraryID, candidate.id)
		if err != nil {
			return recovered, err
		}
		if ok {
			recovered++
		}
	}
	return recovered, nil
}

// recoverStagingGeneration прибирает одно прерванное поколение. Пометка
// failed идёт первой и условно (WHERE status = 'staging'): если поколение
// успело опубликоваться или быть прибранным параллельно, перепривязка
// не выполняется. Возвращает true, если поколение прибрано этим вызовом.
func (store *PublicationStore) recoverStagingGeneration(
	ctx context.Context,
	libraryID uuid.UUID,
	generationID uuid.UUID,
) (bool, error) {
	finishedAt := store.now().UTC()
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE import_generations
		SET status = ?, finished_at = ?, error = ?
		WHERE id = ? AND status = ?
	`,
		string(catalog.GenerationStatusFailed),
		formatTime(finishedAt),
		"import interrupted before completion (recovered by background worker)",
		encodeUUID(generationID),
		string(catalog.GenerationStatusStaging),
	)
	if err != nil {
		return false, fmt.Errorf("mark interrupted generation failed: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("interrupted generation rows affected: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	if err := store.repointGeneration(ctx, libraryID, generationID); err != nil {
		return false, err
	}
	logger().Warn("interrupted import recovered",
		"library_id", libraryID,
		"generation_id", generationID,
	)
	return true, nil
}

// AddIssue валидирует проблему сканирования и добавляет её в буфер текущего
// чанка; запись в базу выполняется при сбросе чанка или финальном Commit.
// Если в задаче не задан GenerationID, используется поколение сессии.
func (session *publicationImportSession) AddIssue(ctx context.Context, issue catalog.ScanIssue) error {
	if session.closed {
		return errors.New("import session is closed")
	}
	if issue.LibraryID != session.libraryID {
		return fmt.Errorf("issue belongs to library %s, import session belongs to %s", issue.LibraryID, session.libraryID)
	}
	if issue.Path == "" || issue.Code == "" {
		return errors.New("scan issue path and code are required")
	}

	session.pendingIssues = append(session.pendingIssues, issue)
	session.issueCount++
	return session.flushIfFull(ctx)
}

// writeIssue записывает проблему сканирования в транзакции чанка.
func (session *publicationImportSession) writeIssue(
	ctx context.Context,
	statements *importStatements,
	issue catalog.ScanIssue,
) error {
	if issue.ID == uuid.Nil {
		issueID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate scan issue UUIDv7: %w", err)
		}
		issue.ID = issueID
	}
	generationID := session.generation.ID
	if issue.GenerationID != nil {
		generationID = *issue.GenerationID
	}

	_, err := statements.insertScanIssue.ExecContext(ctx,
		encodeUUID(issue.ID),
		encodeUUID(issue.LibraryID),
		encodeUUID(generationID),
		issue.Path,
		issue.Code,
		issue.Message,
		formatTime(session.now()),
	)
	if err != nil {
		return fmt.Errorf("insert scan issue for %q: %w", issue.Path, err)
	}
	return nil
}

// ImportedCount возвращает число публикаций, добавленных в сессию.
func (session *publicationImportSession) ImportedCount() int {
	return session.importedCount
}

// IssueCount возвращает число записей о проблемах, добавленных в сессию.
func (session *publicationImportSession) IssueCount() int {
	return session.issueCount
}

// FailImport фиксирует провал импорта: помечает строку поколения статусом
// failed и причиной. Строка обычно уже существует (BeginImport фиксирует её
// при старте), поэтому запись — upsert: при провале до BeginImport строки
// может ещё не быть.
func (store *PublicationStore) FailImport(
	ctx context.Context,
	generation catalog.ImportGeneration,
	reason string,
) error {
	finishedAt := store.now().UTC()
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO import_generations (
			id, library_id, revision, status, fingerprint, skipped_count,
			started_at, finished_at, error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			status = excluded.status,
			skipped_count = excluded.skipped_count,
			finished_at = excluded.finished_at,
			error = excluded.error
	`,
		encodeUUID(generation.ID),
		encodeUUID(generation.LibraryID),
		generation.Revision,
		string(catalog.GenerationStatusFailed),
		generation.Fingerprint,
		generation.SkippedCount,
		formatTime(generation.StartedAt),
		formatTime(finishedAt),
		reason,
	)
	if err != nil {
		logger().Error("mark import generation failed",
			"generation_id", generation.ID, "library_id", generation.LibraryID, "error", err)
		return fmt.Errorf("mark import generation failed: %w", err)
	}
	logger().Error("import generation failed",
		"generation_id", generation.ID,
		"library_id", generation.LibraryID,
		"revision", generation.Revision,
		"error", reason,
	)
	return nil
}

// ListPublications возвращает страницу публикаций по фильтрам запроса.
// Горячий путь UI: логируется только на уровне Debug. Выборка запрашивает
// PageSize+1 строк, чтобы определить HasMore одним запросом.
func (store *PublicationStore) ListPublications(
	ctx context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	logger().Debug("list publications",
		"library_ids", query.LibraryIDs,
		"search", query.Search,
		"formats", query.Formats,
		"languages", query.Languages,
		"authors", query.Authors,
		"series", query.Series,
		"genres", query.Genres,
		"availability", query.Availability,
		"sort", query.Sort,
		"order", query.Order,
		"page", query.Page,
		"page_size", query.PageSize,
		"cursor_set", query.Cursor != "",
	)
	where := strings.Builder{}
	where.WriteString("WHERE p.deleted = 0")
	args := make([]any, 0, 8)
	if len(query.LibraryIDs) != 0 {
		where.WriteString(" AND p.library_id IN (" + sqlPlaceholders(len(query.LibraryIDs)) + ")")
		for _, libraryID := range query.LibraryIDs {
			args = append(args, encodeUUID(libraryID))
		}
	}
	if query.Kind != "" {
		where.WriteString(" AND p.library_id IN (SELECT id FROM libraries WHERE kind = ?)")
		args = append(args, string(query.Kind))
	}

	if query.Search != "" {
		pattern := "%" + escapeLikePattern(query.Search) + "%"
		where.WriteString(`
			AND (
				p.title LIKE ? ESCAPE '\'
				OR p.sort_title LIKE ? ESCAPE '\'
				OR p.source_item_key LIKE ? ESCAPE '\'
				OR EXISTS (
					SELECT 1
					FROM publication_contributors pc
					JOIN contributors c ON c.id = pc.contributor_id
					WHERE pc.publication_id = p.id
					AND c.canonical_name LIKE ? ESCAPE '\'
				)
			)
		`)
		args = append(args, pattern, pattern, pattern, pattern)
	}
	if len(query.Formats) != 0 {
		where.WriteString(" AND f.format IN (" + sqlPlaceholders(len(query.Formats)) + ")")
		args = appendStringArgs(args, query.Formats)
	}
	if query.Availability != "" {
		where.WriteString(" AND f.availability = ?")
		args = append(args, query.Availability)
	}
	if len(query.Languages) != 0 {
		where.WriteString(" AND p.language IN (" + sqlPlaceholders(len(query.Languages)) + ")")
		args = appendStringArgs(args, query.Languages)
	}
	// Фильтры-списки: OR-группа — одно условие с IN/набором значений,
	// AND-группа — отдельное условие на каждое значение (публикация обязана
	// совпадать со всеми). Семантика сравнения одного значения (точное
	// sort_name/sort_series_name, lower(value) в json_each) не менялась.
	if len(query.Authors) != 0 {
		authorCondition := `
			EXISTS (
				SELECT 1
				FROM publication_contributors pc
				JOIN contributors c ON c.id = pc.contributor_id
				WHERE pc.publication_id = p.id
				AND c.sort_name IN (%s)
			)`
		if query.AuthorOperation == catalog.FilterOperationAnd {
			for _, author := range query.Authors {
				where.WriteString(" AND " + fmt.Sprintf(authorCondition, "?"))
				args = append(args, author)
			}
		} else {
			where.WriteString(" AND " + fmt.Sprintf(authorCondition, sqlPlaceholders(len(query.Authors))))
			args = appendStringArgs(args, query.Authors)
		}
	}
	if len(query.Series) != 0 {
		if query.SeriesOperation == catalog.FilterOperationAnd {
			for _, series := range query.Series {
				where.WriteString(" AND p.sort_series_name = ?")
				args = append(args, series)
			}
		} else {
			where.WriteString(" AND p.sort_series_name IN (" + sqlPlaceholders(len(query.Series)) + ")")
			args = appendStringArgs(args, query.Series)
		}
	}
	if len(query.Genres) != 0 {
		// Канонические жанры и сырые значения живут в отдельных таблицах
		// связей; фильтр проверяет обе по индексам.
		genreCondition := func(placeholders string) string {
			return `(EXISTS (SELECT 1 FROM publication_genres pg WHERE pg.publication_id = p.id AND pg.genre_id IN (` + placeholders + `))
				OR EXISTS (SELECT 1 FROM publication_raw_genres prg JOIN raw_genres rg ON rg.id = prg.raw_id
					WHERE prg.publication_id = p.id AND rg.norm IN (` + placeholders + `)))`
		}
		if query.GenreOperation == catalog.FilterOperationAnd {
			for _, genre := range query.Genres {
				where.WriteString(" AND " + genreCondition("?"))
				args = append(args, genre, genre)
			}
		} else {
			where.WriteString(" AND " + genreCondition(sqlPlaceholders(len(query.Genres))))
			args = appendStringArgs(args, query.Genres)
			args = appendStringArgs(args, query.Genres)
		}
	}
	if len(query.Keywords) != 0 {
		keywordCondition := "EXISTS (SELECT 1 FROM json_each(p.keywords) WHERE lower(value) IN (%s))"
		if query.KeywordOperation == catalog.FilterOperationAnd {
			for _, keyword := range query.Keywords {
				where.WriteString(" AND " + fmt.Sprintf(keywordCondition, "?"))
				args = append(args, keyword)
			}
		} else {
			where.WriteString(" AND " + fmt.Sprintf(keywordCondition, sqlPlaceholders(len(query.Keywords))))
			args = appendStringArgs(args, query.Keywords)
		}
	}
	if len(query.ISBNs) != 0 {
		where.WriteString(" AND p.isbn IN (" + sqlPlaceholders(len(query.ISBNs)) + ")")
		args = appendStringArgs(args, query.ISBNs)
	}
	if query.Year != 0 {
		where.WriteString(" AND p.year = ?")
		args = append(args, query.Year)
	}
	if query.YearMin != 0 {
		where.WriteString(" AND p.year >= ?")
		args = append(args, query.YearMin)
	}
	if query.YearMax != 0 {
		where.WriteString(" AND p.year <= ?")
		args = append(args, query.YearMax)
	}
	if query.Rating != 0 {
		where.WriteString(" AND p.rating = ?")
		args = append(args, query.Rating)
	}
	if query.RatingMin != 0 {
		where.WriteString(" AND p.rating >= ?")
		args = append(args, query.RatingMin)
	}
	args = appendFilterIDs(&where, args, query.FilterIDs)
	args = appendExcludeIDs(&where, args, query.ExcludeIDs)

	var cursor *publicationCursor
	if query.Cursor != "" {
		decodedCursor, err := decodePublicationCursor(query.Cursor)
		if err != nil {
			return catalog.PublicationPage{}, err
		}
		if err := decodedCursor.matches(query); err != nil {
			return catalog.PublicationPage{}, err
		}
		cursor = decodedCursor
		where.WriteString(cursor.whereClause())
		args = append(args, cursor.args()...)
	}

	orderColumn := "p.id"
	switch query.Sort {
	case catalog.PublicationSortTitle:
		orderColumn = "p.sort_title"
	case catalog.PublicationSortCreatedAt:
		orderColumn = "p.created_at"
	}
	orderDirection := "ASC"
	if query.Order == catalog.SortOrderDescending {
		orderDirection = "DESC"
	}
	limitClause := "LIMIT ?"
	// +1 к PageSize: «лишняя» строка сигнализирует о наличии следующей
	// страницы без отдельного COUNT-запроса.
	args = append(args, query.PageSize+1)
	if query.Cursor == "" {
		limitClause += " OFFSET ?"
		args = append(args, query.Offset)
	}

	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			p.id, p.library_id, p.generation_id,
			p.source_item_key, p.title, p.sort_title, p.annotation,
			p.language, p.year, p.rating, p.isbn, p.series_name, p.series_number,
			p.keywords, p.created_at, p.updated_at,
			f.id, f.source_item_key, f.relative_path, f.archive_path,
			f.inner_path, f.insno, f.container_kind, f.format,
			f.size, f.mtime, f.availability, f.created_at, f.updated_at
		FROM publications p
		-- Файл берётся только из активного поколения публикации, иначе
		-- старые файлы предыдущих поколений «просвечивали» бы в списке.
		-- Порядок соединения намеренно отдан оптимизатору: принудительный
		-- CROSS JOIN (publications первой) мгновенен при плотных совпадениях
		-- фильтра по файлу, но вырождается в полный обход таблицы на редких
		-- (format=epub&availability=missing), см. isBrowseQuery в search.
		LEFT JOIN media_files f
			ON f.publication_id = p.id AND f.generation_id = p.generation_id
		`+where.String()+`
		-- Тай-брейкер id в том же направлении, что и основная колонка:
		-- смешанное направление не ложится в индекс (sort_title, id) и
		-- заставляет SQLite сортировать всю выборку во TEMP B-TREE.
		ORDER BY `+orderColumn+` `+orderDirection+`, p.id `+orderDirection+`
		`+limitClause+`
	`, args...)
	if err != nil {
		logger().Error("query publications failed", "library_ids", query.LibraryIDs, "error", err)
		return catalog.PublicationPage{}, fmt.Errorf("query publications: %w", err)
	}
	defer rows.Close()

	publications := make([]catalog.Publication, 0, query.PageSize)
	for rows.Next() {
		publication, err := scanPublication(rows)
		if err != nil {
			return catalog.PublicationPage{}, err
		}
		publications = append(publications, publication)
	}
	if err := rows.Err(); err != nil {
		logger().Error("iterate publications failed", "library_ids", query.LibraryIDs, "error", err)
		return catalog.PublicationPage{}, fmt.Errorf("iterate publications: %w", err)
	}
	if err := store.loadPublicationAuthors(ctx, publications); err != nil {
		return catalog.PublicationPage{}, err
	}
	if err := store.loadPublicationGenres(ctx, publications); err != nil {
		return catalog.PublicationPage{}, err
	}
	if err := store.loadPublicationComicMetadata(ctx, publications); err != nil {
		return catalog.PublicationPage{}, err
	}

	hasMore := len(publications) > query.PageSize
	nextCursor := ""
	if hasMore {
		publications = publications[:query.PageSize]
	}
	if hasMore && len(publications) != 0 {
		nextCursor = encodePublicationCursor(query, publications[len(publications)-1])
	}

	page := query.Page
	if query.Cursor != "" {
		page = 0
	}
	logger().Debug("publications page loaded",
		"library_ids", query.LibraryIDs,
		"count", len(publications),
		"has_more", hasMore,
	)
	return catalog.PublicationPage{
		Items:      publications,
		Page:       page,
		PageSize:   query.PageSize,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// ListSeriesPublications возвращает все доступные публикации одной серии
// в библиотеке (по sort_series_name, включая файлы активного поколения).
// Только для серверного выбора «следующего тома»: авторы/жанры/комиксные
// метаданные не подгружаются. Порядок серии определяется вызывающим кодом
// по series_number — строковая сортировка SQLite для номеров «2.5»/«№4»
// ненадёжна, поэтому здесь сортировка только по id для стабильности.
func (store *PublicationStore) ListSeriesPublications(
	ctx context.Context,
	libraryID uuid.UUID,
	sortSeriesName string,
) ([]catalog.Publication, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			p.id, p.library_id, p.generation_id,
			p.source_item_key, p.title, p.sort_title, p.annotation,
			p.language, p.year, p.rating, p.isbn, p.series_name, p.series_number,
			p.keywords, p.created_at, p.updated_at,
			f.id, f.source_item_key, f.relative_path, f.archive_path,
			f.inner_path, f.insno, f.container_kind, f.format,
			f.size, f.mtime, f.availability, f.created_at, f.updated_at
		FROM publications p
		LEFT JOIN media_files f
			ON f.publication_id = p.id AND f.generation_id = p.generation_id
		WHERE p.library_id = ?
			AND p.sort_series_name = ?
			AND `+availablePublicationCond+`
		ORDER BY p.id ASC
	`, encodeUUID(libraryID), sortSeriesName)
	if err != nil {
		logger().Error("list series publications failed", "library_id", libraryID, "error", err)
		return nil, fmt.Errorf("list series publications: %w", err)
	}
	defer rows.Close()

	publications := make([]catalog.Publication, 0, 16)
	for rows.Next() {
		publication, err := scanPublication(rows)
		if err != nil {
			return nil, err
		}
		publications = append(publications, publication)
	}
	if err := rows.Err(); err != nil {
		logger().Error("iterate series publications failed", "library_id", libraryID, "error", err)
		return nil, fmt.Errorf("iterate series publications: %w", err)
	}
	return publications, nil
}

// ListAvailableBrowseIDs возвращает страницу идентификаторов дефолтного
// browse-режима (availability=available, опционально format и скоуп одной
// библиотеки, без других фильтров) по частичным индексам материализованного
// available_format. Выборка — keyset-скан индекса сортировки (для format —
// индекса с ведущей колонкой available_format, для libraryId — индекса
// с ведущей колонкой library_id, миграция 00007): миллисекунды на любой
// странице, включая глубокие и номерные (OFFSET по доступным записям тоже
// идёт по индексу). Колонка эквивалентна условию join файла в
// ListPublications («доступный файл активного поколения», его формат),
// поэтому множество записей совпадает с выдачей Bleve по фильтрам
// availability=available[&format=...][&libraryId=...].
func (store *PublicationStore) ListAvailableBrowseIDs(
	ctx context.Context,
	query catalog.AvailableBrowseQuery,
) (catalog.AvailableBrowsePage, error) {
	// Колонка сортировки и выражение курсора под каждую сортировку.
	// created_at хранится строкой RFC3339Nano, сравнимой лексикографически;
	// sort_title сортируется побайтово (BINARY) — так же, как термы Bleve.
	orderColumn := "p.id"
	cursorClause := ""
	switch query.Sort {
	case catalog.PublicationSortTitle:
		orderColumn = "p.sort_title"
		cursorClause = " AND (p.sort_title {cmp} ? OR (p.sort_title = ? AND p.id {cmp} ?))"
	case catalog.PublicationSortCreatedAt:
		orderColumn = "p.created_at"
		cursorClause = " AND (p.created_at {cmp} ? OR (p.created_at = ? AND p.id {cmp} ?))"
	}

	comparison := ">"
	orderDirection := "ASC"
	if query.Order == catalog.SortOrderDescending {
		comparison = "<"
		orderDirection = "DESC"
	}

	where := strings.Builder{}
	where.WriteString("WHERE p.deleted = 0 AND p.available_format != ''")
	args := make([]any, 0, 8)
	if query.LibraryID != uuid.Nil {
		// Частичные индексы с ведущей колонкой library_id (00007) сужают
		// скан до одной библиотеки, дальше — порядок сортировки.
		where.WriteString(" AND p.library_id = ?")
		args = append(args, encodeUUID(query.LibraryID))
	}
	if query.Format != "" {
		// Частичные индексы с ведущими колонками available_format (00006)
		// и library_id+available_format (00007) сужают скан до одного
		// формата, дальше — порядок сортировки.
		where.WriteString(" AND p.available_format = ?")
		args = append(args, query.Format)
	}
	args = appendFilterIDs(&where, args, query.FilterIDs)
	args = appendExcludeIDs(&where, args, query.ExcludeIDs)
	if query.HasCursor {
		if query.Sort == catalog.PublicationSortID {
			where.WriteString(" AND p.id " + comparison + " ?")
			args = append(args, encodeUUID(query.AfterID))
		} else {
			where.WriteString(strings.ReplaceAll(cursorClause, "{cmp}", comparison))
			args = append(args, query.AfterKey, query.AfterKey, encodeUUID(query.AfterID))
		}
	}

	limitClause := "LIMIT ?"
	args = append(args, query.PageSize+1)
	if !query.HasCursor {
		limitClause += " OFFSET ?"
		args = append(args, query.Offset)
	}

	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT p.id, `+orderColumn+`
		FROM publications p
		`+where.String()+`
		-- Тай-брейкер id в том же направлении, что и основная колонка, —
		-- как в ListPublications и Bleve-пути: единый порядок всех путей.
		ORDER BY `+orderColumn+` `+orderDirection+`, p.id `+orderDirection+`
		`+limitClause+`
	`, args...)
	if err != nil {
		logger().Error("query available browse page failed", "error", err)
		return catalog.AvailableBrowsePage{}, fmt.Errorf("query available browse page: %w", err)
	}
	defer rows.Close()

	page := catalog.AvailableBrowsePage{
		IDs: make([]uuid.UUID, 0, query.PageSize+1),
	}
	keys := make([]string, 0, query.PageSize+1)
	for rows.Next() {
		var idBytes []byte
		var key string
		if err := rows.Scan(&idBytes, &key); err != nil {
			return catalog.AvailableBrowsePage{}, fmt.Errorf("scan available browse row: %w", err)
		}
		id, err := decodeUUID(idBytes)
		if err != nil {
			return catalog.AvailableBrowsePage{}, err
		}
		page.IDs = append(page.IDs, id)
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		logger().Error("iterate available browse page failed", "error", err)
		return catalog.AvailableBrowsePage{}, fmt.Errorf("iterate available browse page: %w", err)
	}

	page.HasMore = len(page.IDs) > query.PageSize
	if page.HasMore {
		page.IDs = page.IDs[:query.PageSize]
	}
	if len(page.IDs) != 0 {
		last := len(page.IDs) - 1
		page.LastKey = keys[last]
		page.LastID = page.IDs[last]
	}
	logger().Debug("available browse page loaded",
		"sort", string(query.Sort), "order", string(query.Order),
		"count", len(page.IDs), "has_more", page.HasMore,
	)
	return page, nil
}

// CleanupLibrary удаляет устаревшие данные библиотеки одной транзакцией:
// файлы и публикации неактивных поколений, неактивные поколения импорта,
// все записи о проблемах сканирования и контрибуторов-сирот.
func (store *PublicationStore) CleanupLibrary(
	ctx context.Context,
	libraryID uuid.UUID,
) (catalog.CleanupResult, error) {
	startedAt := time.Now()
	logger().Debug("library cleanup started", "library_id", libraryID)
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		logger().Error("begin library cleanup transaction failed", "library_id", libraryID, "error", err)
		return catalog.CleanupResult{}, fmt.Errorf("begin library cleanup transaction: %w", err)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		logger().Error("library cleanup failed, transaction rolled back", "library_id", libraryID, "error", err)
		return err
	}

	var activeGenerationID []byte
	err = tx.QueryRowContext(ctx, `
		SELECT active_generation_id
		FROM libraries
		WHERE id = ?
	`, encodeUUID(libraryID)).Scan(&activeGenerationID)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, libraryID))
	}
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("load active generation: %w", err))
	}

	// Фильтр «не активное поколение»: CAST(? AS BLOB) IS NULL ловит случай
	// NULL active_generation_id — тогда удаляются записи любых поколений.
	result := catalog.CleanupResult{}
	result.RemovedMediaFiles, err = deleteRows(ctx, tx, `
		DELETE FROM media_files
		WHERE publication_id IN (
			SELECT id
			FROM publications
			WHERE library_id = ?
			AND (CAST(? AS BLOB) IS NULL OR generation_id != CAST(? AS BLOB))
		)
	`, encodeUUID(libraryID), activeGenerationID, activeGenerationID)
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove old media files: %w", err))
	}

	result.RemovedPublications, err = deleteRows(ctx, tx, `
		DELETE FROM publications
		WHERE library_id = ?
		AND (CAST(? AS BLOB) IS NULL OR generation_id != CAST(? AS BLOB))
	`, encodeUUID(libraryID), activeGenerationID, activeGenerationID)
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove old publications: %w", err))
	}

	if _, err := deleteRows(ctx, tx, `
		DELETE FROM comic_series
		WHERE library_id = ?
		AND (CAST(? AS BLOB) IS NULL OR generation_id != CAST(? AS BLOB))
	`, encodeUUID(libraryID), activeGenerationID, activeGenerationID); err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove old comic series: %w", err))
	}

	result.RemovedGenerations, err = deleteRows(ctx, tx, `
		DELETE FROM import_generations
		WHERE library_id = ?
		AND (CAST(? AS BLOB) IS NULL OR id != CAST(? AS BLOB))
	`, encodeUUID(libraryID), activeGenerationID, activeGenerationID)
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove old import generations: %w", err))
	}

	result.RemovedScanIssues, err = deleteRows(ctx, tx, `
		DELETE FROM scan_issues
		WHERE library_id = ?
	`, encodeUUID(libraryID))
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove scan issues: %w", err))
	}

	result.RemovedContributors, err = deleteRows(ctx, tx, `
		DELETE FROM contributors
		WHERE NOT EXISTS (
			SELECT 1
			FROM publication_contributors
			WHERE publication_contributors.contributor_id = contributors.id
		)
	`)
	if err != nil {
		return catalog.CleanupResult{}, rollback(fmt.Errorf("remove orphan contributors: %w", err))
	}

	if err := tx.Commit(); err != nil {
		logger().Error("commit library cleanup transaction failed", "library_id", libraryID, "error", err)
		return catalog.CleanupResult{}, fmt.Errorf("commit library cleanup transaction: %w", err)
	}
	logger().Info("library cleanup finished",
		"library_id", libraryID,
		"duration", time.Since(startedAt),
		"removed_publications", result.RemovedPublications,
		"removed_media_files", result.RemovedMediaFiles,
		"removed_generations", result.RemovedGenerations,
		"removed_scan_issues", result.RemovedScanIssues,
		"removed_contributors", result.RemovedContributors,
	)
	return result, nil
}

// DeleteLibrary удаляет библиотеку и контрибуторов-сирот одной транзакцией.
// Записи связанных таблиц удаляются каскадом на уровне схемы.
func (store *PublicationStore) DeleteLibrary(ctx context.Context, libraryID uuid.UUID) error {
	startedAt := time.Now()
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		logger().Error("begin library delete transaction failed", "library_id", libraryID, "error", err)
		return fmt.Errorf("begin library delete transaction: %w", err)
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		logger().Error("delete library failed, transaction rolled back", "library_id", libraryID, "error", err)
		return err
	}

	removed, err := deleteRows(ctx, tx, `
		DELETE FROM libraries
		WHERE id = ?
	`, encodeUUID(libraryID))
	if err != nil {
		return rollback(fmt.Errorf("delete library: %w", err))
	}
	if removed == 0 {
		return rollback(fmt.Errorf("%w: %s", catalog.ErrLibraryNotFound, libraryID))
	}

	_, err = deleteRows(ctx, tx, `
		DELETE FROM contributors
		WHERE NOT EXISTS (
			SELECT 1
			FROM publication_contributors
			WHERE publication_contributors.contributor_id = contributors.id
		)
	`)
	if err != nil {
		return rollback(fmt.Errorf("remove orphan contributors: %w", err))
	}

	if err := tx.Commit(); err != nil {
		logger().Error("commit library delete transaction failed", "library_id", libraryID, "error", err)
		return fmt.Errorf("commit library delete transaction: %w", err)
	}
	logger().Info("library deleted",
		"library_id", libraryID,
		"duration", time.Since(startedAt),
	)
	return nil
}

// CleanupImportGenerations удаляет неактивные поколения импорта библиотеки,
// на которые не ссылаются публикации, media-файлы и записи о проблемах.
func (store *PublicationStore) CleanupImportGenerations(
	ctx context.Context,
	request catalog.ImportGenerationCleanupRequest,
) (int64, error) {
	removed, err := deleteRows(ctx, store.db.Writer(), `
		DELETE FROM import_generations
		WHERE library_id = ?
		-- x'' — пустой BLOB: при отсутствии active_generation_id сравнение
		-- id != x'' истинно для любого поколения, ничего не исключая.
		AND id != COALESCE((SELECT active_generation_id FROM libraries WHERE id = ?), x'')
		AND NOT EXISTS (
			SELECT 1 FROM publications WHERE publications.generation_id = import_generations.id
		)
		AND NOT EXISTS (
			SELECT 1 FROM media_files WHERE media_files.generation_id = import_generations.id
		)
		AND NOT EXISTS (
			SELECT 1 FROM scan_issues WHERE scan_issues.generation_id = import_generations.id
		)
	`, encodeUUID(request.LibraryID), encodeUUID(request.LibraryID))
	if err != nil {
		logger().Error("clean import generations failed", "library_id", request.LibraryID, "error", err)
		return 0, fmt.Errorf("clean import generations: %w", err)
	}
	logger().Info("import generations cleaned up", "library_id", request.LibraryID, "count", removed)
	return removed, nil
}

// CleanupScanIssues удаляет записи о проблемах сканирования по фильтрам
// libraryId и/или generationId.
func (store *PublicationStore) CleanupScanIssues(
	ctx context.Context,
	request catalog.ScanIssueCleanupRequest,
) (int64, error) {
	codes, err := catalog.NormalizeScanIssueCodes(request.Codes)
	if err != nil {
		return 0, err
	}
	where := strings.Builder{}
	where.WriteString("WHERE 1 = 1")
	args := make([]any, 0, 4)
	if request.LibraryID != uuid.Nil {
		where.WriteString(" AND library_id = ?")
		args = append(args, encodeUUID(request.LibraryID))
	}
	if request.GenerationID != uuid.Nil {
		where.WriteString(" AND generation_id = ?")
		args = append(args, encodeUUID(request.GenerationID))
	}
	if len(codes) > 0 {
		where.WriteString(" AND code IN (" + sqlPlaceholders(len(codes)) + ")")
		for _, code := range codes {
			args = append(args, code)
		}
	}

	removed, err := deleteRows(ctx, store.db.Writer(), `
		DELETE FROM scan_issues
		`+where.String()+`
	`, args...)
	if err != nil {
		logger().Error("clean scan issues failed",
			"library_id", request.LibraryID, "generation_id", request.GenerationID, "error", err)
		return 0, fmt.Errorf("clean scan issues: %w", err)
	}
	logger().Info("scan issues cleaned up",
		"library_id", request.LibraryID,
		"generation_id", request.GenerationID,
		"count", removed,
	)
	return removed, nil
}

// deleteRows выполняет DELETE (или UPDATE — используется и там ради
// RowsAffected) и возвращает число затронутых строк.
func deleteRows(ctx context.Context, executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, query string, args ...any) (int64, error) {
	result, err := executor.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ListPublicationsByIDs возвращает публикации (с файлами и авторами) по
// списку UUID; пустой список даёт пустой результат без запроса.
func (store *PublicationStore) ListPublicationsByIDs(
	ctx context.Context,
	ids []uuid.UUID,
) ([]catalog.Publication, error) {
	if len(ids) == 0 {
		return []catalog.Publication{}, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, encodeUUID(id))
	}

	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			p.id, p.library_id, p.generation_id,
			p.source_item_key, p.title, p.sort_title, p.annotation,
			p.language, p.year, p.rating, p.isbn, p.series_name, p.series_number,
			p.keywords, p.created_at, p.updated_at,
			f.id, f.source_item_key, f.relative_path, f.archive_path,
			f.inner_path, f.insno, f.container_kind, f.format,
			f.size, f.mtime, f.availability, f.created_at, f.updated_at
		FROM publications p
		LEFT JOIN media_files f
			ON f.publication_id = p.id AND f.generation_id = p.generation_id
		WHERE p.id IN (`+placeholders+`)
	`, args...)
	if err != nil {
		logger().Error("query publications by IDs failed", "count", len(ids), "error", err)
		return nil, fmt.Errorf("query publications by IDs: %w", err)
	}
	defer rows.Close()

	publications := make([]catalog.Publication, 0, len(ids))
	for rows.Next() {
		publication, err := scanPublication(rows)
		if err != nil {
			return nil, err
		}
		publications = append(publications, publication)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate publications by IDs: %w", err)
	}
	if err := store.loadPublicationAuthors(ctx, publications); err != nil {
		return nil, err
	}
	if err := store.loadPublicationGenres(ctx, publications); err != nil {
		return nil, err
	}
	if err := store.loadPublicationComicMetadata(ctx, publications); err != nil {
		return nil, err
	}
	return publications, nil
}

// ListGenerations возвращает страницу поколений импорта библиотеки,
// отсортированных от новых к старым.
func (store *PublicationStore) ListGenerations(
	ctx context.Context,
	query catalog.ImportGenerationQuery,
) (catalog.ImportGenerationPage, error) {
	where := strings.Builder{}
	where.WriteString("WHERE 1 = 1")
	args := make([]any, 0, 4)
	if query.LibraryID != uuid.Nil {
		where.WriteString(" AND library_id = ?")
		args = append(args, encodeUUID(query.LibraryID))
	}

	// считаем total, для этих запросов  бесплатен в отличии от COUNT(*) по каталогу
	var total int
	if err := store.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM import_generations `+where.String(), args...,
	).Scan(&total); err != nil {
		logger().Error("count import generations failed", "library_id", query.LibraryID, "error", err)
		return catalog.ImportGenerationPage{}, fmt.Errorf("count import generations: %w", err)
	}

	args = append(args, query.PageSize+1, query.Offset)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, library_id, revision, status, fingerprint, skipped_count, started_at, finished_at, error
		FROM import_generations
		`+where.String()+`
		ORDER BY started_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		logger().Error("query import generations failed", "library_id", query.LibraryID, "error", err)
		return catalog.ImportGenerationPage{}, fmt.Errorf("query import generations: %w", err)
	}
	defer rows.Close()

	generations := make([]catalog.ImportGeneration, 0, query.PageSize)
	for rows.Next() {
		generation, err := scanImportGeneration(rows)
		if err != nil {
			return catalog.ImportGenerationPage{}, err
		}
		generations = append(generations, generation)
	}
	if err := rows.Err(); err != nil {
		return catalog.ImportGenerationPage{}, fmt.Errorf("iterate import generations: %w", err)
	}

	hasMore := len(generations) > query.PageSize
	if hasMore {
		generations = generations[:query.PageSize]
	}
	return catalog.ImportGenerationPage{
		Items:    generations,
		Page:     query.Page,
		PageSize: query.PageSize,
		HasMore:  hasMore,
		Total:    total,
	}, nil
}

// scanImportGeneration сканирует строку таблицы import_generations.
// UUID приходят 16-байтовыми BLOB, время — строками RFC3339Nano, пропуски,
// finished_at и error — nullable.
func scanImportGeneration(scanner interface{ Scan(dest ...any) error }) (catalog.ImportGeneration, error) {
	var (
		generation      catalog.ImportGeneration
		id              []byte
		libraryID       []byte
		skipped         sql.NullInt64
		startedAt       string
		finishedAt      sql.NullString
		generationError sql.NullString
	)
	err := scanner.Scan(
		&id,
		&libraryID,
		&generation.Revision,
		&generation.Status,
		&generation.Fingerprint,
		&skipped,
		&startedAt,
		&finishedAt,
		&generationError,
	)
	if err != nil {
		return catalog.ImportGeneration{}, fmt.Errorf("scan import generation: %w", err)
	}
	if skipped.Valid {
		generation.SkippedCount = int(skipped.Int64)
	}
	generation.ID, err = decodeUUID(id)
	if err != nil {
		return catalog.ImportGeneration{}, fmt.Errorf("decode import generation ID: %w", err)
	}
	generation.LibraryID, err = decodeUUID(libraryID)
	if err != nil {
		return catalog.ImportGeneration{}, fmt.Errorf("decode import generation library ID: %w", err)
	}
	generation.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return catalog.ImportGeneration{}, fmt.Errorf("parse import generation started_at: %w", err)
	}
	if finishedAt.Valid {
		finished, err := parseTime(finishedAt.String)
		if err != nil {
			return catalog.ImportGeneration{}, fmt.Errorf("parse import generation finished_at: %w", err)
		}
		generation.FinishedAt = &finished
	}
	if generationError.Valid {
		generation.Error = generationError.String
	}
	return generation, nil
}

// UpdateAvailabilityByArchives пересчитывает availability media-файлов
// библиотеки по фактическому набору архивов на диске: присутствующие в
// presentArchives (относительные пути) missing-записи становятся available,
// архивные файлы, чьи архивы отсутствуют, — missing. Файлы folder-источников
// (container_kind = ”) не затрагиваются.
func (store *PublicationStore) UpdateAvailabilityByArchives(
	ctx context.Context,
	libraryID uuid.UUID,
	presentArchives []string,
) (catalog.AvailabilityRefreshResult, error) {
	startedAt := time.Now()
	result := catalog.AvailabilityRefreshResult{LibraryID: libraryID}
	encodedID := encodeUUID(libraryID)
	now := formatTime(store.now().UTC())

	if len(presentArchives) != 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(presentArchives)), ",")
		args := make([]any, 0, len(presentArchives)+2)
		args = append(args, now)
		for _, archive := range presentArchives {
			args = append(args, archive)
		}
		args = append(args, encodedID)
		affected, err := deleteRows(ctx, store.db.Writer(), `
			UPDATE media_files SET availability = 'available', updated_at = ?
			WHERE availability = 'missing'
			AND archive_path IN (`+placeholders+`)
			AND publication_id IN (SELECT id FROM publications WHERE library_id = ?)
		`, args...)
		if err != nil {
			logger().Error("mark present archives available failed", "library_id", libraryID, "error", err)
			return result, fmt.Errorf("mark present archives available: %w", err)
		}
		result.SetAvailable = affected
	}

	markMissing := `
		UPDATE media_files SET availability = 'missing', updated_at = ?
		WHERE availability = 'available'
		AND container_kind != '' AND archive_path != ''
		AND publication_id IN (SELECT id FROM publications WHERE library_id = ?)
	`
	args := []any{now, encodedID}
	if len(presentArchives) != 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(presentArchives)), ",")
		markMissing += ` AND archive_path NOT IN (` + placeholders + `)`
		for _, archive := range presentArchives {
			args = append(args, archive)
		}
	}
	affected, err := deleteRows(ctx, store.db.Writer(), markMissing, args...)
	if err != nil {
		logger().Error("mark absent archives missing failed", "library_id", libraryID, "error", err)
		return result, fmt.Errorf("mark absent archives missing: %w", err)
	}
	result.SetMissing = affected

	// Пересчёт материализованного available_format под новые availability:
	// тем же условием, что join файла в ListPublications (файл активного
	// поколения), тем же агрегатом MAX, что в импорте и бэкфилле.
	// Запускается, только когда что-то изменилось: полный пересчёт по
	// библиотеке — секунды на больших каталогах, а refresh availability —
	// редкая операция.
	if result.SetAvailable+result.SetMissing != 0 {
		if _, err := deleteRows(ctx, store.db.Writer(), `
			UPDATE publications SET available_format = COALESCE((
				SELECT MAX(f.format) FROM media_files f
				WHERE f.publication_id = publications.id
				  AND f.generation_id = publications.generation_id
				  AND f.availability = 'available'
			), '')
			WHERE library_id = ? AND deleted = 0
		`, encodedID); err != nil {
			logger().Error("recompute available formats failed", "library_id", libraryID, "error", err)
			return result, fmt.Errorf("recompute available formats: %w", err)
		}
	}

	logger().Info("availability refreshed",
		"library_id", libraryID,
		"duration", time.Since(startedAt),
		"set_available", result.SetAvailable,
		"set_missing", result.SetMissing,
	)
	return result, nil
}

// ListScanIssues возвращает страницу записей о проблемах сканирования
// по фильтрам libraryId, generationId, active и кодам, от новых к старым.
// ByCode содержит сводку по кодам без учёта фильтра Codes.
func (store *PublicationStore) ListScanIssues(
	ctx context.Context,
	query catalog.ScanIssueQuery,
) (catalog.ScanIssuePage, error) {
	if err := catalog.NormalizeScanIssueQuery(&query); err != nil {
		return catalog.ScanIssuePage{}, err
	}
	baseWhere := strings.Builder{}
	baseWhere.WriteString("WHERE 1 = 1")
	baseArgs := make([]any, 0, 4)
	if query.LibraryID != uuid.Nil {
		baseWhere.WriteString(" AND library_id = ?")
		baseArgs = append(baseArgs, encodeUUID(query.LibraryID))
	}
	if query.GenerationID != uuid.Nil {
		baseWhere.WriteString(" AND generation_id = ?")
		baseArgs = append(baseArgs, encodeUUID(query.GenerationID))
	}
	if query.ActiveOnly {
		baseWhere.WriteString(" AND generation_id = (SELECT active_generation_id FROM libraries WHERE id = ?)")
		baseArgs = append(baseArgs, encodeUUID(query.LibraryID))
	}

	var byCode map[string]int
	codeRows, err := store.db.Reader().QueryContext(ctx,
		`SELECT code, COUNT(*) FROM scan_issues `+baseWhere.String()+` GROUP BY code`, baseArgs...,
	)
	if err != nil {
		logger().Error("group scan issues by code failed", "library_id", query.LibraryID, "generation_id", query.GenerationID, "error", err)
		return catalog.ScanIssuePage{}, fmt.Errorf("group scan issues by code: %w", err)
	}
	byCode = make(map[string]int)
	for codeRows.Next() {
		var code string
		var count int
		if err := codeRows.Scan(&code, &count); err != nil {
			_ = codeRows.Close()
			return catalog.ScanIssuePage{}, fmt.Errorf("scan issue code count: %w", err)
		}
		byCode[code] = count
	}
	if err := codeRows.Err(); err != nil {
		_ = codeRows.Close()
		return catalog.ScanIssuePage{}, fmt.Errorf("iterate scan issue codes: %w", err)
	}
	if err := codeRows.Close(); err != nil {
		return catalog.ScanIssuePage{}, fmt.Errorf("close scan issue codes: %w", err)
	}
	if len(byCode) == 0 {
		byCode = nil
	}

	itemsWhere := baseWhere.String()
	itemsArgs := append([]any(nil), baseArgs...)
	if len(query.Codes) > 0 {
		itemsWhere += " AND code IN (" + sqlPlaceholders(len(query.Codes)) + ")"
		for _, code := range query.Codes {
			itemsArgs = append(itemsArgs, code)
		}
	}

	// считаем total, для этих запросов  бесплатен в отличии от COUNT(*) по каталогу
	var total int
	if err := store.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM scan_issues `+itemsWhere, itemsArgs...,
	).Scan(&total); err != nil {
		logger().Error("count scan issues failed", "library_id", query.LibraryID, "generation_id", query.GenerationID, "error", err)
		return catalog.ScanIssuePage{}, fmt.Errorf("count scan issues: %w", err)
	}

	limitArgs := make([]any, 0, len(itemsArgs)+2)
	limitArgs = append(limitArgs, itemsArgs...)
	limitArgs = append(limitArgs, query.PageSize+1, query.Offset)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, library_id, generation_id, path, code, message, created_at
		FROM scan_issues
		`+itemsWhere+`
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, limitArgs...)
	if err != nil {
		logger().Error("query scan issues failed",
			"library_id", query.LibraryID, "generation_id", query.GenerationID, "error", err)
		return catalog.ScanIssuePage{}, fmt.Errorf("query scan issues: %w", err)
	}
	defer rows.Close()

	issues := make([]catalog.ScanIssue, 0, query.PageSize)
	for rows.Next() {
		issue, err := scanScanIssue(rows)
		if err != nil {
			return catalog.ScanIssuePage{}, err
		}
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		return catalog.ScanIssuePage{}, fmt.Errorf("iterate scan issues: %w", err)
	}

	hasMore := len(issues) > query.PageSize
	if hasMore {
		issues = issues[:query.PageSize]
	}
	return catalog.ScanIssuePage{
		Items:    issues,
		Page:     query.Page,
		PageSize: query.PageSize,
		HasMore:  hasMore,
		Total:    total,
		ByCode:   byCode,
	}, nil
}

// scanScanIssue сканирует строку таблицы scan_issues. UUID приходят
// 16-байтовыми BLOB, generation_id может быть NULL.
func scanScanIssue(scanner interface{ Scan(dest ...any) error }) (catalog.ScanIssue, error) {
	var (
		issue        catalog.ScanIssue
		id           []byte
		libraryID    []byte
		generationID []byte
		createdAt    string
	)
	err := scanner.Scan(
		&id,
		&libraryID,
		&generationID,
		&issue.Path,
		&issue.Code,
		&issue.Message,
		&createdAt,
	)
	if err != nil {
		return catalog.ScanIssue{}, fmt.Errorf("scan scan issue: %w", err)
	}
	issue.ID, err = decodeUUID(id)
	if err != nil {
		return catalog.ScanIssue{}, fmt.Errorf("decode scan issue ID: %w", err)
	}
	issue.LibraryID, err = decodeUUID(libraryID)
	if err != nil {
		return catalog.ScanIssue{}, fmt.Errorf("decode scan issue library ID: %w", err)
	}
	if len(generationID) != 0 {
		id, err := decodeUUID(generationID)
		if err != nil {
			return catalog.ScanIssue{}, fmt.Errorf("decode scan issue generation ID: %w", err)
		}
		issue.GenerationID = &id
	}
	issue.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return catalog.ScanIssue{}, fmt.Errorf("parse scan issue created_at: %w", err)
	}
	return issue, nil
}

// loadPublicationAuthors дозагружает авторов уже выбранных публикаций одним
// запросом с IN (...) и распределяет их по индексу в срезе. Без публикаций
// запрос не выполняется.
func (store *PublicationStore) loadPublicationAuthors(
	ctx context.Context,
	publications []catalog.Publication,
) error {
	if len(publications) == 0 {
		return nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(publications)), ",")
	args := make([]any, 0, len(publications))
	publicationIndex := make(map[uuid.UUID]int, len(publications))
	for index, publication := range publications {
		args = append(args, encodeUUID(publication.ID))
		publicationIndex[publication.ID] = index
	}

	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			pc.publication_id, c.id, c.canonical_name, c.sort_name, pc.role
		FROM publication_contributors pc
		JOIN contributors c ON c.id = pc.contributor_id
		WHERE pc.publication_id IN (`+placeholders+`)
		ORDER BY pc.publication_id, c.sort_name, c.canonical_name
	`, args...)
	if err != nil {
		return fmt.Errorf("query publication authors: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			publicationID []byte
			contributorID []byte
			contributor   catalog.Contributor
		)
		if err := rows.Scan(
			&publicationID,
			&contributorID,
			&contributor.Name,
			&contributor.SortName,
			&contributor.Role,
		); err != nil {
			return fmt.Errorf("scan publication author: %w", err)
		}

		publicationUUID, err := decodeUUID(publicationID)
		if err != nil {
			return fmt.Errorf("decode author publication ID: %w", err)
		}
		contributor.ID, err = decodeUUID(contributorID)
		if err != nil {
			return fmt.Errorf("decode author contributor ID: %w", err)
		}

		index, ok := publicationIndex[publicationUUID]
		if !ok {
			continue
		}
		publications[index].Authors = append(publications[index].Authors, contributor)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate publication authors: %w", err)
	}
	return nil
}

// loadPublicationGenres подставляет жанры страницы публикаций из
// денормализованных таблиц: сначала канонические ID, затем нераспознанные
// сырые значения (для отображения/поиска/фильтра как есть).
func (store *PublicationStore) loadPublicationGenres(
	ctx context.Context,
	publications []catalog.Publication,
) error {
	if len(publications) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(publications)), ",")
	args := make([]any, 0, len(publications))
	publicationIndex := make(map[uuid.UUID]int, len(publications))
	for index, publication := range publications {
		args = append(args, encodeUUID(publication.ID))
		publicationIndex[publication.ID] = index
	}
	for index := range publications {
		publications[index].Genres = []string{}
	}

	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT publication_id, genre_id
		FROM publication_genres
		WHERE publication_id IN (`+placeholders+`)
		ORDER BY publication_id, genre_id
	`, args...)
	if err != nil {
		return fmt.Errorf("query publication genres: %w", err)
	}
	for rows.Next() {
		var publicationID []byte
		var genreID string
		if err := rows.Scan(&publicationID, &genreID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan publication genre: %w", err)
		}
		id, err := decodeUUID(publicationID)
		if err != nil {
			_ = rows.Close()
			return fmt.Errorf("decode genre publication ID: %w", err)
		}
		if index, ok := publicationIndex[id]; ok {
			publications[index].Genres = append(publications[index].Genres, genreID)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate publication genres: %w", err)
	}
	_ = rows.Close()

	rows, err = store.db.Reader().QueryContext(ctx, `
		SELECT prg.publication_id, rg.display
		FROM publication_raw_genres prg
		JOIN raw_genres rg ON rg.id = prg.raw_id
		WHERE prg.publication_id IN (`+placeholders+`)
		ORDER BY prg.publication_id, rg.display, rg.id
	`, args...)
	if err != nil {
		return fmt.Errorf("query publication raw genres: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var publicationID []byte
		var display string
		if err := rows.Scan(&publicationID, &display); err != nil {
			return fmt.Errorf("scan publication raw genre: %w", err)
		}
		id, err := decodeUUID(publicationID)
		if err != nil {
			return fmt.Errorf("decode raw genre publication ID: %w", err)
		}
		if index, ok := publicationIndex[id]; ok {
			publications[index].Genres = append(publications[index].Genres, display)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate publication raw genres: %w", err)
	}
	return nil
}

// publicationCursor — сериализованная позиция постраничной выборки для
// бесконечного скролла: сортировка, фильтры и ключ последней записи.
type publicationCursor struct {
	Version   int                     `json:"v"`
	Sort      catalog.PublicationSort `json:"sort"`
	Order     catalog.SortOrder       `json:"order"`
	Search    string                  `json:"search,omitempty"`
	Formats   []string                `json:"formats,omitempty"`
	ID        string                  `json:"id"`
	Title     string                  `json:"title,omitempty"`
	CreatedAt string                  `json:"createdAt,omitempty"`
}

// publicationCursorVersion — версия протокола курсора листинга. Версия 2:
// фильтры-списки (format → formats).
const publicationCursorVersion = 2

// encodePublicationCursor сериализует позицию последней записи страницы
// в base64url(JSON). Ошибка сериализации даёт пустую строку — клиент
// просто не получит nextCursor.
func encodePublicationCursor(query catalog.PublicationQuery, last catalog.Publication) string {
	cursor := publicationCursor{
		Version:   publicationCursorVersion,
		Sort:      query.Sort,
		Order:     query.Order,
		Search:    query.Search,
		Formats:   query.Formats,
		ID:        last.ID.String(),
		Title:     last.SortTitle,
		CreatedAt: formatTime(last.CreatedAt),
	}
	encoded, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// decodePublicationCursor разбирает cursor, проверяя формат, версию
// протокола и валидность UUID записи.
func decodePublicationCursor(value string) (*publicationCursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, catalog.ValidationError("cursor is invalid")
	}
	var cursor publicationCursor
	if err := json.Unmarshal(decoded, &cursor); err != nil {
		return nil, catalog.ValidationError("cursor is invalid")
	}
	if cursor.Version != publicationCursorVersion {
		return nil, catalog.ValidationError("cursor version is not supported")
	}
	if _, err := uuid.Parse(cursor.ID); err != nil {
		return nil, catalog.ValidationError("cursor contains invalid id")
	}
	return &cursor, nil
}

// matches проверяет, что cursor соответствует текущему запросу: сортировка
// и ключевые фильтры должны совпадать, иначе позиция бессмысленна.
func (cursor *publicationCursor) matches(query catalog.PublicationQuery) error {
	if cursor.Sort != query.Sort || cursor.Order != query.Order ||
		cursor.Search != query.Search || !slices.Equal(cursor.Formats, query.Formats) {
		return catalog.ValidationError("cursor does not match the current query")
	}
	return nil
}

// whereClause возвращает SQL-условие позиции после курсора. Для сортировки
// по title/createdAt нужен составной предикат «значение, затем id» как
// стабильный тай-брейкер; для сортировки по id — сравнение только ключа.
// Направление сравнения id совпадает с направлением сортировки — так же,
// как в ORDER BY листинга.
func (cursor *publicationCursor) whereClause() string {
	comparison := ">"
	if cursor.Order == catalog.SortOrderDescending {
		comparison = "<"
	}

	switch cursor.Sort {
	case catalog.PublicationSortTitle:
		return " AND (p.sort_title " + comparison + " ? OR (p.sort_title = ? AND p.id " + comparison + " ?))"
	case catalog.PublicationSortCreatedAt:
		return " AND (p.created_at " + comparison + " ? OR (p.created_at = ? AND p.id " + comparison + " ?))"
	default:
		return " AND p.id " + comparison + " ?"
	}
}

// args возвращает аргументы whereClause: составному предикату нужны
// значение курсора дважды плюс id, предикату по id — только id.
func (cursor *publicationCursor) args() []any {
	id, err := uuid.Parse(cursor.ID)
	if err != nil {
		return nil
	}
	encodedID := encodeUUID(id)

	switch cursor.Sort {
	case catalog.PublicationSortTitle, catalog.PublicationSortCreatedAt:
		return []any{cursor.value(), cursor.value(), encodedID}
	default:
		return []any{encodedID}
	}
}

// value возвращает строковое значение курсора для сортируемой колонки:
// created_at хранится строкой RFC3339Nano, сравнимой лексикографически.
func (cursor *publicationCursor) value() string {
	if cursor.Sort == catalog.PublicationSortCreatedAt {
		return cursor.CreatedAt
	}
	return cursor.Title
}

// sqlPlaceholders возвращает список плейсхолдеров «?,?,...» для IN-условий.
func sqlPlaceholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

// excludeIDsChunkSize — размер чанка NOT IN при pushdown read-set фильтра
// hideRead: у «суперчитака» множество прочитанного исчисляется тысячами,
// а лимит переменных SQLite конечен, поэтому список режется на несколько
// AND-условий (их конъюнкция эквивалентна одному NOT IN).
const excludeIDsChunkSize = 500

// appendExcludeIDs добавляет в запрос исключение публикаций из списка
// (read-set пользователя фильтра hideRead). NOT IN по PK не меняет план
// keyset-скана индекса сортировки — лишь пропускает строки.
func appendExcludeIDs(where *strings.Builder, args []any, ids []uuid.UUID) []any {
	for start := 0; start < len(ids); start += excludeIDsChunkSize {
		chunk := ids[start:min(start+excludeIDsChunkSize, len(ids))]
		where.WriteString(" AND p.id NOT IN (" + sqlPlaceholders(len(chunk)) + ")")
		for _, id := range chunk {
			args = append(args, encodeUUID(id))
		}
	}
	return args
}

// appendFilterIDs добавляет ограничение выдачи списком публикаций (pushdown
// IN для выбранных статусов чтения; список режется на чанки и объединяется
// OR-условиями по чанкам).
func appendFilterIDs(where *strings.Builder, args []any, ids []uuid.UUID) []any {
	if len(ids) == 0 {
		return args
	}
	where.WriteString(" AND (")
	for start := 0; start < len(ids); start += excludeIDsChunkSize {
		chunk := ids[start:min(start+excludeIDsChunkSize, len(ids))]
		if start > 0 {
			where.WriteString(" OR ")
		}
		where.WriteString("p.id IN (" + sqlPlaceholders(len(chunk)) + ")")
		for _, id := range chunk {
			args = append(args, encodeUUID(id))
		}
	}
	where.WriteString(")")
	return args
}

// appendStringArgs добавляет строковые значения в список аргументов запроса.
func appendStringArgs(args []any, values []string) []any {
	for _, value := range values {
		args = append(args, value)
	}
	return args
}

// escapeLikePattern экранирует служебные символы LIKE (\, %, _), чтобы
// пользовательский поисковый запрос трактовался буквально.
func escapeLikePattern(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}

// scanPublication сканирует строку выборки публикаций с LEFT JOIN
// media_files: файловые колонки nullable, непустой f.id означает наличие
// файла активного поколения. UUID приходят 16-байтовыми BLOB, списки
// жанров/ключевых слов — JSON-строками, время — строками RFC3339Nano.
func scanPublication(scanner interface{ Scan(dest ...any) error }) (catalog.Publication, error) {
	var (
		publication   catalog.Publication
		publicationID []byte
		libraryID     []byte
		generationID  []byte
		year          sql.NullInt64
		rating        int
		isbn          string
		seriesName    string
		seriesNumber  string
		keywordsJSON  string
		createdAt     string
		updatedAt     string

		fileID           []byte
		fileSourceKey    sql.NullString
		fileRelativePath sql.NullString
		fileArchivePath  sql.NullString
		fileInnerPath    sql.NullString
		fileInsno        sql.NullInt64
		fileContainer    sql.NullString
		fileFormat       sql.NullString
		fileSize         sql.NullInt64
		fileMtime        sql.NullInt64
		fileAvailability sql.NullString
		fileCreatedAt    sql.NullString
		fileUpdatedAt    sql.NullString
	)

	err := scanner.Scan(
		&publicationID,
		&libraryID,
		&generationID,
		&publication.SourceItemKey,
		&publication.Title,
		&publication.SortTitle,
		&publication.Annotation,
		&publication.Language,
		&year,
		&rating,
		&isbn,
		&seriesName,
		&seriesNumber,
		&keywordsJSON,
		&createdAt,
		&updatedAt,
		&fileID,
		&fileSourceKey,
		&fileRelativePath,
		&fileArchivePath,
		&fileInnerPath,
		&fileInsno,
		&fileContainer,
		&fileFormat,
		&fileSize,
		&fileMtime,
		&fileAvailability,
		&fileCreatedAt,
		&fileUpdatedAt,
	)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("scan publication: %w", err)
	}

	publication.ID, err = decodeUUID(publicationID)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("decode publication ID: %w", err)
	}
	publication.LibraryID, err = decodeUUID(libraryID)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("decode publication library ID: %w", err)
	}
	if len(generationID) != 0 {
		id, err := decodeUUID(generationID)
		if err != nil {
			return catalog.Publication{}, fmt.Errorf("decode publication generation ID: %w", err)
		}
		publication.GenerationID = &id
	}
	if year.Valid {
		publication.Year = int(year.Int64)
	}
	publication.Rating = rating
	publication.ISBN = isbn
	publication.SeriesName = seriesName
	publication.SeriesNumber = seriesNumber
	publication.Keywords, err = decodeStringListJSON(keywordsJSON)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("decode publication keywords: %w", err)
	}
	publication.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("parse publication created_at: %w", err)
	}
	publication.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return catalog.Publication{}, fmt.Errorf("parse publication updated_at: %w", err)
	}

	if len(fileID) != 0 {
		file := &catalog.MediaFile{
			SourceItemKey: fileSourceKey.String,
			RelativePath:  fileRelativePath.String,
			ArchivePath:   fileArchivePath.String,
			InnerPath:     fileInnerPath.String,
			ContainerKind: fileContainer.String,
			Format:        fileFormat.String,
			Size:          fileSize.Int64,
			Availability:  fileAvailability.String,
		}
		if fileInsno.Valid {
			file.Insno = fileInsno.Int64
		}
		file.ID, err = decodeUUID(fileID)
		if err != nil {
			return catalog.Publication{}, fmt.Errorf("decode media file ID: %w", err)
		}
		file.PublicationID = publication.ID
		if fileMtime.Valid {
			file.Mtime = time.Unix(fileMtime.Int64, 0).UTC()
		}
		if fileCreatedAt.Valid {
			file.CreatedAt, err = parseTime(fileCreatedAt.String)
			if err != nil {
				return catalog.Publication{}, fmt.Errorf("parse media file created_at: %w", err)
			}
		}
		if fileUpdatedAt.Valid {
			file.UpdatedAt, err = parseTime(fileUpdatedAt.String)
			if err != nil {
				return catalog.Publication{}, fmt.Errorf("parse media file updated_at: %w", err)
			}
		}
		publication.File = file
	}

	return publication, nil
}

// decodeStringListJSON разбирает JSON-массив строк из TEXT-колонки;
// пустые и повреждённые значения трактуются как пустой список.
func decodeStringListJSON(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return []string{}, nil
	}
	var result []string
	if err := json.Unmarshal([]byte(value), &result); err != nil {
		return nil, err
	}
	if result == nil {
		result = []string{}
	}
	return result, nil
}
