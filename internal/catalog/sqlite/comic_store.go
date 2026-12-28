package catalogsqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
)

// upsertComicSeries вставляет или обновляет серию по (library_id, source_key),
// сохраняя стабильный UUID серии между повторными импортами.
func upsertComicSeries(
	ctx context.Context,
	tx *sql.Tx,
	libraryID, generationID uuid.UUID,
	series *catalog.ComicSeries,
	now time.Time,
) (uuid.UUID, error) {
	candidateID := series.ID
	if candidateID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return uuid.Nil, fmt.Errorf("generate comic series UUIDv7: %w", err)
		}
		candidateID = id
	}
	if series.SortName == "" {
		series.SortName = strings.ToLower(series.Name)
	}
	var yearValue any
	if series.StartingYear != 0 {
		yearValue = series.StartingYear
	}
	var idBytes, createdAtRaw []byte
	var createdAt string
	// Серия остаётся мангой, если хотя бы один её выпуск определён как манга:
	// ComicInfo.xml часто заполнен не во всех архивах серии, и пустой тег
	// Manga у соседнего выпуска не должен сбрасывать тип серии в comic.
	err := tx.QueryRowContext(ctx, `
		INSERT INTO comic_series (
			id, library_id, generation_id, source_key,
			name, localized_name, sort_name, publisher, imprint, folder_path,
			starting_year, summary, age_rating, language, medium, deleted,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT (library_id, source_key) DO UPDATE SET
			generation_id = excluded.generation_id,
			name = excluded.name,
			localized_name = excluded.localized_name,
			sort_name = excluded.sort_name,
			publisher = excluded.publisher,
			imprint = excluded.imprint,
			folder_path = excluded.folder_path,
			starting_year = excluded.starting_year,
			summary = CASE
				WHEN excluded.summary != '' THEN excluded.summary
				ELSE comic_series.summary
			END,
			age_rating = excluded.age_rating,
			language = excluded.language,
			medium = CASE
				WHEN comic_series.medium = 'manga' OR excluded.medium = 'manga' THEN 'manga'
				ELSE excluded.medium
			END,
			deleted = 0,
			updated_at = excluded.updated_at
		RETURNING id, created_at
	`,
		encodeUUID(candidateID),
		encodeUUID(libraryID),
		encodeUUID(generationID),
		series.SourceKey,
		series.Name,
		series.LocalizedName,
		series.SortName,
		series.Publisher,
		series.Imprint,
		series.FolderPath,
		yearValue,
		series.Summary,
		series.AgeRating,
		series.Language,
		string(series.Medium),
		formatTime(now),
		formatTime(now),
	).Scan(&idBytes, &createdAt)
	if err != nil {
		return uuid.Nil, fmt.Errorf("upsert comic series %q: %w", series.SourceKey, err)
	}
	_ = createdAtRaw
	id, err := decodeUUID(idBytes)
	if err != nil {
		return uuid.Nil, fmt.Errorf("decode comic series ID: %w", err)
	}
	return id, nil
}

// upsertComicMetadata записывает метаданные выпуска (1:1 к publications).
func upsertComicMetadata(
	ctx context.Context,
	tx *sql.Tx,
	publicationID uuid.UUID,
	meta *catalog.ComicMetadata,
	now time.Time,
) error {
	if meta.IssueKind == "" {
		meta.IssueKind = catalog.ComicIssueRegular
	}
	if meta.ParserVersion == 0 {
		meta.ParserVersion = catalog.ComicParserVersion
	}
	if meta.ComicInfoJSON == "" {
		meta.ComicInfoJSON = "{}"
	}
	var seriesID any
	if meta.SeriesID != nil {
		seriesID = encodeUUID(*meta.SeriesID)
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO comic_publication_metadata (
			publication_id, series_id, publisher, imprint,
			volume, volume_sort, number, number_sort, chapter, chapter_sort,
			version, issue_kind, is_special, format, story_arc, story_arc_number,
			age_rating, page_count, reading_direction, medium, sort_key,
			parser_version, comic_info_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (publication_id) DO UPDATE SET
			series_id = excluded.series_id,
			publisher = excluded.publisher,
			imprint = excluded.imprint,
			volume = excluded.volume,
			volume_sort = excluded.volume_sort,
			number = excluded.number,
			number_sort = excluded.number_sort,
			chapter = excluded.chapter,
			chapter_sort = excluded.chapter_sort,
			version = excluded.version,
			issue_kind = excluded.issue_kind,
			is_special = excluded.is_special,
			format = excluded.format,
			story_arc = excluded.story_arc,
			story_arc_number = excluded.story_arc_number,
			age_rating = excluded.age_rating,
			page_count = excluded.page_count,
			reading_direction = excluded.reading_direction,
			medium = excluded.medium,
			sort_key = excluded.sort_key,
			parser_version = excluded.parser_version,
			comic_info_json = excluded.comic_info_json,
			updated_at = excluded.updated_at
	`,
		encodeUUID(publicationID),
		seriesID,
		meta.Publisher,
		meta.Imprint,
		meta.Volume,
		meta.VolumeSort,
		meta.Number,
		meta.NumberSort,
		meta.Chapter,
		meta.ChapterSort,
		meta.Version,
		string(meta.IssueKind),
		meta.IsSpecial,
		meta.Format,
		meta.StoryArc,
		meta.StoryArcNumber,
		meta.AgeRating,
		meta.PageCount,
		string(meta.ReadingDirection),
		string(meta.Medium),
		meta.SortKey,
		meta.ParserVersion,
		meta.ComicInfoJSON,
		formatTime(now),
		formatTime(now),
	)
	if err != nil {
		return fmt.Errorf("upsert comic metadata: %w", err)
	}
	return nil
}

// PreviousComicStates возвращает состояния архивов активного поколения
// для пропуска повторного открытия неизменённых файлов при сканировании.
func (store *PublicationStore) PreviousComicStates(
	ctx context.Context,
	libraryID uuid.UUID,
) (map[string]comics.PreviousComicState, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.relative_path, f.size, f.mtime, m.page_count, m.comic_info_json, m.parser_version
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		JOIN comic_publication_metadata m ON m.publication_id = p.id
		WHERE p.library_id = ? AND p.deleted = 0
	`, encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query previous comic states: %w", err)
	}
	defer rows.Close()

	states := make(map[string]comics.PreviousComicState)
	for rows.Next() {
		var (
			relPath     string
			size, mtime int64
			pageCount   int
			infoJSON    string
			version     int
		)
		if err := rows.Scan(&relPath, &size, &mtime, &pageCount, &infoJSON, &version); err != nil {
			return nil, fmt.Errorf("scan previous comic state: %w", err)
		}
		state := comics.PreviousComicState{
			Size:          size,
			Mtime:         time.Unix(mtime, 0).UTC(),
			PageCount:     pageCount,
			ComicInfoJSON: infoJSON,
			ParserVersion: version,
		}
		if infoJSON != "" && infoJSON != "{}" {
			var info comics.ComicInfo
			if err := json.Unmarshal([]byte(infoJSON), &info); err == nil {
				state.ComicInfo = &info
			}
		}
		states[relPath] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate previous comic states: %w", err)
	}
	// Закрываем курсор до второго запроса на том же Reader-пуле.
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close previous comic states: %w", err)
	}

	// Диагностики no_pages/comicinfo_parse_error активного поколения: неизменённые
	// архивы не открываются повторно, поэтому переносим их проблемы в новое поколение.
	issueRows, err := store.db.Reader().QueryContext(ctx, `
		SELECT path, code, message
		FROM scan_issues
		WHERE library_id = ?
		  AND generation_id = (SELECT active_generation_id FROM libraries WHERE id = ?)
		  AND code IN ('no_pages', 'comicinfo_parse_error')
	`, encodeUUID(libraryID), encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query previous comic scan issues: %w", err)
	}
	issuesByPath := make(map[string][]comics.PreviousScanIssue)
	for issueRows.Next() {
		var filePath, code, message string
		if err := issueRows.Scan(&filePath, &code, &message); err != nil {
			_ = issueRows.Close()
			return nil, fmt.Errorf("scan previous comic scan issue: %w", err)
		}
		issuesByPath[filePath] = append(issuesByPath[filePath], comics.PreviousScanIssue{
			Code:    code,
			Message: message,
		})
	}
	if err := issueRows.Err(); err != nil {
		_ = issueRows.Close()
		return nil, fmt.Errorf("iterate previous comic scan issues: %w", err)
	}
	if err := issueRows.Close(); err != nil {
		return nil, fmt.Errorf("close previous comic scan issues: %w", err)
	}
	for relPath, state := range states {
		if stored := issuesByPath[relPath]; len(stored) > 0 {
			state.ScanIssues = stored
			states[relPath] = state
		}
	}
	return states, nil
}

// loadPublicationComicMetadata подгружает метаданные комиксов для списка
// публикаций одним запросом (книжные публикации просто не имеют записи).
func (store *PublicationStore) loadPublicationComicMetadata(
	ctx context.Context,
	publications []catalog.Publication,
) error {
	if len(publications) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(publications))
	byID := make(map[uuid.UUID]*catalog.Publication, len(publications))
	for i := range publications {
		ids[i] = publications[i].ID
		byID[publications[i].ID] = &publications[i]
	}
	placeholders := sqlPlaceholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = encodeUUID(id)
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			m.publication_id, m.series_id, m.publisher, m.imprint,
			m.volume, m.volume_sort, m.number, m.number_sort, m.chapter, m.chapter_sort,
			m.version, m.issue_kind, m.is_special, m.format, m.story_arc, m.story_arc_number,
			m.age_rating, m.page_count, m.reading_direction, m.medium, m.sort_key,
			m.parser_version, m.comic_info_json
		FROM comic_publication_metadata m
		WHERE m.publication_id IN (`+placeholders+`)
	`, args...)
	if err != nil {
		return fmt.Errorf("query comic metadata: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			pubIDBytes, seriesIDBytes []byte
			meta                      catalog.ComicMetadata
			volumeSort, numberSort    sql.NullFloat64
			chapterSort               sql.NullFloat64
			issueKind, readingDir     string
			medium                    string
		)
		if err := rows.Scan(
			&pubIDBytes, &seriesIDBytes, &meta.Publisher, &meta.Imprint,
			&meta.Volume, &volumeSort, &meta.Number, &numberSort, &meta.Chapter, &chapterSort,
			&meta.Version, &issueKind, &meta.IsSpecial, &meta.Format, &meta.StoryArc, &meta.StoryArcNumber,
			&meta.AgeRating, &meta.PageCount, &readingDir, &medium, &meta.SortKey,
			&meta.ParserVersion, &meta.ComicInfoJSON,
		); err != nil {
			return fmt.Errorf("scan comic metadata: %w", err)
		}
		pubID, err := decodeUUID(pubIDBytes)
		if err != nil {
			return err
		}
		if len(seriesIDBytes) > 0 {
			sid, err := decodeUUID(seriesIDBytes)
			if err != nil {
				return err
			}
			meta.SeriesID = &sid
		}
		if volumeSort.Valid {
			v := volumeSort.Float64
			meta.VolumeSort = &v
		}
		if numberSort.Valid {
			v := numberSort.Float64
			meta.NumberSort = &v
		}
		if chapterSort.Valid {
			v := chapterSort.Float64
			meta.ChapterSort = &v
		}
		meta.PublicationID = pubID
		meta.IssueKind = catalog.ComicIssueKind(issueKind)
		meta.ReadingDirection = catalog.ComicReadingDirection(readingDir)
		meta.Medium = catalog.ComicMedium(medium)
		if pub, ok := byID[pubID]; ok {
			pub.Comic = &meta
		}
	}
	return rows.Err()
}

// ListComicSeries возвращает страницу серий комиксов с фильтрами.
func (store *PublicationStore) ListComicSeries(
	ctx context.Context,
	query catalog.ComicSeriesQuery,
) (catalog.ComicSeriesPage, error) {
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = catalog.DefaultPublicationLimit
	}
	if query.PageSize > catalog.MaxPublicationLimit {
		query.PageSize = catalog.MaxPublicationLimit
	}
	where := "WHERE s.deleted = 0"
	args := make([]any, 0, len(query.LibraryIDs)+3)
	if query.IDs != nil {
		if len(query.IDs) == 0 {
			where += " AND 1=0"
		} else {
			// Чанки объединяем OR, чтобы не превысить лимит переменных SQLite.
			orParts := make([]string, 0, (len(query.IDs)+excludeIDsChunkSize-1)/excludeIDsChunkSize)
			for start := 0; start < len(query.IDs); start += excludeIDsChunkSize {
				chunk := query.IDs[start:min(start+excludeIDsChunkSize, len(query.IDs))]
				orParts = append(orParts, "s.id IN ("+sqlPlaceholders(len(chunk))+")")
				for _, id := range chunk {
					args = append(args, encodeUUID(id))
				}
			}
			where += " AND (" + strings.Join(orParts, " OR ") + ")"
		}
	}
	if len(query.LibraryIDs) > 0 {
		where += " AND s.library_id IN (" + sqlPlaceholders(len(query.LibraryIDs)) + ")"
		for _, id := range query.LibraryIDs {
			args = append(args, encodeUUID(id))
		}
	}
	if q := strings.TrimSpace(query.Search); q != "" {
		where += " AND (s.name LIKE ? OR s.localized_name LIKE ?)"
		pattern := "%" + escapeLikePattern(q) + "%"
		args = append(args, pattern, pattern)
	}
	if p := strings.TrimSpace(query.Publisher); p != "" {
		where += " AND s.publisher = ?"
		args = append(args, p)
	}
	if query.EmptyPublisher {
		where += " AND s.publisher = ''"
	} else if p := strings.TrimSpace(query.PublisherExact); p != "" {
		where += " AND s.publisher = ?"
		args = append(args, p)
	}
	if query.FilterByFolder {
		if query.FolderPath == "" {
			if !query.IncludeSubfolders {
				where += " AND s.folder_path = ''"
			}
		} else if query.IncludeSubfolders {
			where += " AND (s.folder_path = ? OR s.folder_path LIKE ? ESCAPE '\\')"
			args = append(args, query.FolderPath, escapeLikePattern(query.FolderPath)+"/%")
		} else {
			where += " AND s.folder_path = ?"
			args = append(args, query.FolderPath)
		}
	}
	if query.Medium != "" {
		where += " AND s.medium = ?"
		args = append(args, string(query.Medium))
	}

	var total int
	if err := store.db.Reader().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM comic_series s "+where, args...).Scan(&total); err != nil {
		return catalog.ComicSeriesPage{}, fmt.Errorf("count comic series: %w", err)
	}
	args = append(args, query.PageSize+1, (query.Page-1)*query.PageSize)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.medium, s.created_at, s.updated_at,
			`+comicSeriesCoverFileSubquery+`
		FROM comic_series s
		`+where+`
		ORDER BY s.sort_name, s.name, s.id
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return catalog.ComicSeriesPage{}, fmt.Errorf("query comic series: %w", err)
	}
	defer rows.Close()

	items := make([]catalog.ComicSeries, 0, query.PageSize)
	for rows.Next() {
		series, err := scanComicSeries(rows)
		if err != nil {
			return catalog.ComicSeriesPage{}, err
		}
		items = append(items, series)
	}
	if err := rows.Err(); err != nil {
		return catalog.ComicSeriesPage{}, err
	}
	hasMore := len(items) > query.PageSize
	if hasMore {
		items = items[:query.PageSize]
	}
	return catalog.ComicSeriesPage{
		Items:    items,
		Page:     query.Page,
		PageSize: query.PageSize,
		HasMore:  hasMore,
		Total:    total,
	}, nil
}

// ListComicSeriesForIndex читает активные серии библиотеки порциями по
// возрастанию ID (keyset) для индексации Bleve — без COUNT(*) и без
// коррелированного подзапроса обложки на каждую строку.
func (store *PublicationStore) ListComicSeriesForIndex(
	ctx context.Context,
	libraryID uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.ComicSeries, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.medium, s.created_at, s.updated_at, NULL
		FROM comic_series s
		WHERE s.deleted = 0 AND s.library_id = ? AND s.id > ?
		ORDER BY s.id
		LIMIT ?
	`, encodeUUID(libraryID), encodeUUID(afterID), limit)
	if err != nil {
		return nil, fmt.Errorf("query comic series for index: %w", err)
	}
	defer rows.Close()

	items := make([]catalog.ComicSeries, 0, limit)
	for rows.Next() {
		series, err := scanComicSeries(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, series)
	}
	return items, rows.Err()
}

// ListComicSeriesByIDs загружает серии по списку ID (порядок не сохраняется —
// вызывающий восстанавливает порядок выдачи поискового движка).
func (store *PublicationStore) ListComicSeriesByIDs(
	ctx context.Context,
	ids []uuid.UUID,
) ([]catalog.ComicSeries, error) {
	if len(ids) == 0 {
		return []catalog.ComicSeries{}, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = encodeUUID(id)
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.medium, s.created_at, s.updated_at,
			`+comicSeriesCoverFileSubquery+`
		FROM comic_series s
		WHERE s.deleted = 0 AND s.id IN (`+sqlPlaceholders(len(ids))+`)
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query comic series by IDs: %w", err)
	}
	defer rows.Close()

	items := make([]catalog.ComicSeries, 0, len(ids))
	for rows.Next() {
		series, err := scanComicSeries(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, series)
	}
	return items, rows.Err()
}

// GetComicSeries возвращает серию по UUID.
func (store *PublicationStore) GetComicSeries(ctx context.Context, id uuid.UUID) (catalog.ComicSeries, error) {
	series, err := scanComicSeries(store.db.Reader().QueryRowContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.medium, s.created_at, s.updated_at,
			`+comicSeriesCoverFileSubquery+`
		FROM comic_series s
		WHERE s.id = ? AND s.deleted = 0
	`, encodeUUID(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.ComicSeries{}, fmt.Errorf("%w: %s", catalog.ErrSeriesNotFound, id)
	}
	return series, err
}

// ListComicSeriesIssues возвращает выпуски серии в порядке чтения (sort_key).
func (store *PublicationStore) ListComicSeriesIssues(
	ctx context.Context,
	seriesID uuid.UUID,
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
		FROM comic_publication_metadata m
		JOIN publications p ON p.id = m.publication_id AND p.deleted = 0
		LEFT JOIN media_files f ON f.publication_id = p.id AND f.generation_id = p.generation_id
		WHERE m.series_id = ?
		ORDER BY m.sort_key, p.id
	`, encodeUUID(seriesID))
	if err != nil {
		return nil, fmt.Errorf("query comic series issues: %w", err)
	}
	defer rows.Close()
	issues := make([]catalog.Publication, 0, 64)
	for rows.Next() {
		pub, err := scanPublication(rows)
		if err != nil {
			return nil, err
		}
		issues = append(issues, pub)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := store.loadPublicationAuthors(ctx, issues); err != nil {
		return nil, err
	}
	if err := store.loadPublicationComicMetadata(ctx, issues); err != nil {
		return nil, err
	}
	return issues, nil
}

// ListComicSeriesIssueSummaries загружает метаданные выпусков сразу для
// пачки серий (keyset-батч индексации Bleve), чтобы не открывать архивы и не
// выполнять N+1 запросов по одной серии.
func (store *PublicationStore) ListComicSeriesIssueSummaries(
	ctx context.Context,
	seriesIDs []uuid.UUID,
) (map[uuid.UUID][]catalog.ComicSeriesIssueSummary, error) {
	result := make(map[uuid.UUID][]catalog.ComicSeriesIssueSummary, len(seriesIDs))
	if len(seriesIDs) == 0 {
		return result, nil
	}
	args := make([]any, len(seriesIDs))
	for i, id := range seriesIDs {
		args[i] = encodeUUID(id)
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT
			m.series_id, m.publication_id, m.medium, m.publisher, m.imprint,
			m.age_rating, m.format, m.story_arc, m.volume, m.issue_kind, m.is_special,
			m.reading_direction, m.comic_info_json,
			p.genres, p.keywords,
			CASE WHEN COALESCE(f.availability, '') = 'available' THEN 1 ELSE 0 END
		FROM comic_publication_metadata m
		JOIN publications p ON p.id = m.publication_id AND p.deleted = 0
		LEFT JOIN media_files f ON f.publication_id = p.id AND f.generation_id = p.generation_id
		WHERE m.series_id IN (`+sqlPlaceholders(len(seriesIDs))+`)
		ORDER BY m.series_id, m.sort_key, p.id
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query comic series issue summaries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			seriesIDBytes, pubIDBytes []byte
			item                      catalog.ComicSeriesIssueSummary
			medium, issueKind         string
			readingDir                string
			available                 bool
			genresJSON, keywordsJSON  string
		)
		if err := rows.Scan(
			&seriesIDBytes, &pubIDBytes, &medium, &item.Publisher, &item.Imprint,
			&item.AgeRating, &item.Format, &item.StoryArc, &item.Volume, &issueKind, &item.IsSpecial,
			&readingDir, &item.ComicInfoJSON,
			&genresJSON, &keywordsJSON,
			&available,
		); err != nil {
			return nil, fmt.Errorf("scan comic series issue summary: %w", err)
		}
		seriesID, err := decodeUUID(seriesIDBytes)
		if err != nil {
			return nil, err
		}
		publicationID, err := decodeUUID(pubIDBytes)
		if err != nil {
			return nil, err
		}
		item.SeriesID = seriesID
		item.PublicationID = publicationID
		item.Medium = catalog.ComicMedium(medium)
		item.IssueKind = catalog.ComicIssueKind(issueKind)
		item.ReadingDirection = catalog.ComicReadingDirection(readingDir)
		item.Available = available
		if item.Genres, err = decodeStringListJSON(genresJSON); err != nil {
			return nil, fmt.Errorf("decode series issue genres: %w", err)
		}
		if item.Keywords, err = decodeStringListJSON(keywordsJSON); err != nil {
			return nil, fmt.Errorf("decode series issue keywords: %w", err)
		}
		result[seriesID] = append(result[seriesID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate comic series issue summaries: %w", err)
	}
	return result, nil
}

// ListComicLibraryFolderSummaries возвращает сводку по комикс-библиотекам
// (число активных серий и непустых папок серий) для корня навигации по папкам.
func (store *PublicationStore) ListComicLibraryFolderSummaries(
	ctx context.Context,
) ([]catalog.ComicLibraryFolderSummary, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT l.id, l.name, COALESCE(l.parser_profile, ''),
			COUNT(DISTINCT s.id),
			COUNT(DISTINCT NULLIF(s.folder_path, ''))
		FROM libraries l
		LEFT JOIN comic_series s ON s.library_id = l.id AND s.deleted = 0
		WHERE l.kind = 'comics'
		GROUP BY l.id, l.name, l.parser_profile
		ORDER BY l.name COLLATE NOCASE, l.id
	`)
	if err != nil {
		return nil, fmt.Errorf("query comic library folder summaries: %w", err)
	}
	defer rows.Close()

	items := make([]catalog.ComicLibraryFolderSummary, 0, 4)
	for rows.Next() {
		var (
			item catalog.ComicLibraryFolderSummary
			id   []byte
		)
		if err := rows.Scan(&id, &item.Name, &item.ParserProfile, &item.SeriesCount, &item.FolderCount); err != nil {
			return nil, fmt.Errorf("scan comic library summary: %w", err)
		}
		if item.LibraryID, err = decodeUUID(id); err != nil {
			return nil, fmt.Errorf("decode comic library id: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListComicFolders возвращает непосредственные подпапки parent с рекурсивными
// счётчиками серий и выпусков и обложкой первой серии поддерева.
func (store *PublicationStore) ListComicFolders(
	ctx context.Context,
	libraryID uuid.UUID,
	parent string,
) ([]catalog.ComicFolderItem, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT s.folder_path,
			`+comicSeriesCoverFileSubquery+`,
			(SELECT COUNT(*)
			 FROM comic_publication_metadata m
			 JOIN publications p ON p.id = m.publication_id AND p.deleted = 0
			 WHERE m.series_id = s.id) AS issues_count
		FROM comic_series s
		WHERE s.deleted = 0 AND s.library_id = ? AND s.folder_path != ''
		ORDER BY s.sort_name, s.name, s.id
	`, encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query comic folders: %w", err)
	}
	defer rows.Close()

	prefix := ""
	if parent != "" {
		prefix = parent + "/"
	}
	byPath := make(map[string]*catalog.ComicFolderItem)
	for rows.Next() {
		var (
			folderPath string
			coverBytes []byte
			issues     int
		)
		if err := rows.Scan(&folderPath, &coverBytes, &issues); err != nil {
			return nil, fmt.Errorf("scan comic folder row: %w", err)
		}
		if prefix != "" && !strings.HasPrefix(folderPath, prefix) {
			continue
		}
		rel := strings.TrimPrefix(folderPath, prefix)
		if rel == "" {
			continue
		}
		childName, _, _ := strings.Cut(rel, "/")
		childPath := childName
		if parent != "" {
			childPath = parent + "/" + childName
		}
		item, ok := byPath[childPath]
		if !ok {
			item = &catalog.ComicFolderItem{Path: childPath, Name: childName}
			byPath[childPath] = item
		}
		item.SeriesCount++
		item.IssuesCount += issues
		if item.CoverFileID == nil && len(coverBytes) > 0 {
			coverID, err := decodeUUID(coverBytes)
			if err != nil {
				return nil, fmt.Errorf("decode comic folder cover: %w", err)
			}
			item.CoverFileID = &coverID
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	items := make([]catalog.ComicFolderItem, 0, len(byPath))
	for _, item := range byPath {
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool {
		return comics.NaturalLess(items[i].Name, items[j].Name)
	})
	return items, nil
}

// ListComicPublishers возвращает издателей комиксов с числом активных серий
// и доступных выпусков. Серии без издателя собираются в отдельную запись
// с пустым Name в конце списка.
func (store *PublicationStore) ListComicPublishers(
	ctx context.Context,
	libraryID uuid.UUID,
) ([]catalog.ComicPublisherFacet, error) {
	coverQuery := `
		SELECT f2.id
		FROM comic_series s2
		JOIN comic_publication_metadata m2 ON m2.series_id = s2.id
		JOIN publications p2 ON p2.id = m2.publication_id AND p2.deleted = 0
		JOIN media_files f2 ON f2.publication_id = p2.id AND f2.generation_id = p2.generation_id
		WHERE s2.deleted = 0 AND s2.publisher = s.publisher AND f2.availability = 'available'
	`
	args := make([]any, 0, 3)
	if libraryID != uuid.Nil {
		coverQuery += " AND s2.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	coverQuery += " ORDER BY s2.sort_name, m2.sort_key, p2.id LIMIT 1"

	query := `
		SELECT s.publisher, COUNT(DISTINCT s.id), COUNT(DISTINCT p.id),
			(` + coverQuery + `) AS cover_file_id
		FROM comic_series s
		LEFT JOIN comic_publication_metadata m ON m.series_id = s.id
		LEFT JOIN publications p ON p.id = m.publication_id AND p.deleted = 0 AND p.available_format != ''
		WHERE s.deleted = 0
	`
	if libraryID != uuid.Nil {
		query += " AND s.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	query += " GROUP BY s.publisher ORDER BY (s.publisher = '') ASC, COUNT(DISTINCT s.id) DESC, s.publisher"
	rows, err := store.db.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query comic publishers: %w", err)
	}
	defer rows.Close()
	items := make([]catalog.ComicPublisherFacet, 0, 16)
	for rows.Next() {
		var (
			item       catalog.ComicPublisherFacet
			coverBytes []byte
		)
		if err := rows.Scan(&item.Name, &item.SeriesCount, &item.IssuesCount, &coverBytes); err != nil {
			return nil, fmt.Errorf("scan comic publisher: %w", err)
		}
		if len(coverBytes) > 0 {
			coverID, err := decodeUUID(coverBytes)
			if err != nil {
				return nil, fmt.Errorf("decode comic publisher cover: %w", err)
			}
			item.CoverFileID = &coverID
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

// comicSeriesCoverFileSubquery — обложка серии: первый доступный файл выпуска
// в порядке чтения. Используется списком и карточкой серии для UI.
const comicSeriesCoverFileSubquery = `(
	SELECT f.id
	FROM comic_publication_metadata m
	JOIN publications p ON p.id = m.publication_id AND p.deleted = 0
	JOIN media_files f ON f.publication_id = p.id AND f.generation_id = p.generation_id
	WHERE m.series_id = s.id AND f.availability = 'available'
	ORDER BY m.sort_key, p.id
	LIMIT 1
)`

func scanComicSeries(scanner rowScanner) (catalog.ComicSeries, error) {
	var (
		series       catalog.ComicSeries
		idBytes      []byte
		libraryBytes []byte
		coverBytes   []byte
		startingYear sql.NullInt64
		createdAt    string
		updatedAt    string
	)
	var medium string
	if err := scanner.Scan(
		&idBytes, &libraryBytes, &series.SourceKey, &series.Name, &series.LocalizedName,
		&series.SortName, &series.Publisher, &series.Imprint, &series.FolderPath,
		&startingYear, &series.Summary, &series.AgeRating, &series.Language, &medium,
		&createdAt, &updatedAt, &coverBytes,
	); err != nil {
		return catalog.ComicSeries{}, err
	}
	id, err := decodeUUID(idBytes)
	if err != nil {
		return catalog.ComicSeries{}, err
	}
	libraryID, err := decodeUUID(libraryBytes)
	if err != nil {
		return catalog.ComicSeries{}, err
	}
	series.ID = id
	series.LibraryID = libraryID
	series.Medium = catalog.ComicMedium(medium)
	if len(coverBytes) > 0 {
		coverID, err := decodeUUID(coverBytes)
		if err != nil {
			return catalog.ComicSeries{}, err
		}
		series.CoverFileID = &coverID
	}
	if startingYear.Valid {
		series.StartingYear = int(startingYear.Int64)
	}
	if series.CreatedAt, err = parseTime(createdAt); err != nil {
		return catalog.ComicSeries{}, err
	}
	if series.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return catalog.ComicSeries{}, err
	}
	return series, nil
}
