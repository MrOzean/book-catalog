package catalogsqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	err := tx.QueryRowContext(ctx, `
		INSERT INTO comic_series (
			id, library_id, generation_id, source_key,
			name, localized_name, sort_name, publisher, imprint, folder_path,
			starting_year, summary, age_rating, language, deleted,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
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
			issue_kind, is_special, format, story_arc, story_arc_number,
			age_rating, page_count, reading_direction, sort_key,
			parser_version, comic_info_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
			issue_kind = excluded.issue_kind,
			is_special = excluded.is_special,
			format = excluded.format,
			story_arc = excluded.story_arc,
			story_arc_number = excluded.story_arc_number,
			age_rating = excluded.age_rating,
			page_count = excluded.page_count,
			reading_direction = excluded.reading_direction,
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
		string(meta.IssueKind),
		meta.IsSpecial,
		meta.Format,
		meta.StoryArc,
		meta.StoryArcNumber,
		meta.AgeRating,
		meta.PageCount,
		string(meta.ReadingDirection),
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
			m.issue_kind, m.is_special, m.format, m.story_arc, m.story_arc_number,
			m.age_rating, m.page_count, m.reading_direction, m.sort_key,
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
		)
		if err := rows.Scan(
			&pubIDBytes, &seriesIDBytes, &meta.Publisher, &meta.Imprint,
			&meta.Volume, &volumeSort, &meta.Number, &numberSort, &meta.Chapter, &chapterSort,
			&issueKind, &meta.IsSpecial, &meta.Format, &meta.StoryArc, &meta.StoryArcNumber,
			&meta.AgeRating, &meta.PageCount, &readingDir, &meta.SortKey,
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

	var total int
	if err := store.db.Reader().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM comic_series s "+where, args...).Scan(&total); err != nil {
		return catalog.ComicSeriesPage{}, fmt.Errorf("count comic series: %w", err)
	}
	args = append(args, query.PageSize+1, (query.Page-1)*query.PageSize)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.created_at, s.updated_at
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

// GetComicSeries возвращает серию по UUID.
func (store *PublicationStore) GetComicSeries(ctx context.Context, id uuid.UUID) (catalog.ComicSeries, error) {
	series, err := scanComicSeries(store.db.Reader().QueryRowContext(ctx, `
		SELECT s.id, s.library_id, s.source_key, s.name, s.localized_name, s.sort_name,
			s.publisher, s.imprint, s.folder_path, s.starting_year, s.summary,
			s.age_rating, s.language, s.created_at, s.updated_at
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

// ListComicPublishers возвращает издателей комиксов с числом активных серий
// и доступных выпусков.
func (store *PublicationStore) ListComicPublishers(
	ctx context.Context,
	libraryID uuid.UUID,
) ([]catalog.ComicPublisherFacet, error) {
	query := `
		SELECT s.publisher, COUNT(DISTINCT s.id), COUNT(p.id)
		FROM comic_series s
		LEFT JOIN comic_publication_metadata m ON m.series_id = s.id
		LEFT JOIN publications p ON p.id = m.publication_id AND p.deleted = 0 AND p.available_format != ''
		WHERE s.deleted = 0 AND s.publisher != ''
	`
	args := make([]any, 0, 1)
	if libraryID != uuid.Nil {
		query += " AND s.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	query += " GROUP BY s.publisher ORDER BY COUNT(DISTINCT s.id) DESC, s.publisher"
	rows, err := store.db.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query comic publishers: %w", err)
	}
	defer rows.Close()
	items := make([]catalog.ComicPublisherFacet, 0, 16)
	for rows.Next() {
		var item catalog.ComicPublisherFacet
		if err := rows.Scan(&item.Name, &item.SeriesCount, &item.IssuesCount); err != nil {
			return nil, fmt.Errorf("scan comic publisher: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanComicSeries(scanner rowScanner) (catalog.ComicSeries, error) {
	var (
		series       catalog.ComicSeries
		idBytes      []byte
		libraryBytes []byte
		startingYear sql.NullInt64
		createdAt    string
		updatedAt    string
	)
	if err := scanner.Scan(
		&idBytes, &libraryBytes, &series.SourceKey, &series.Name, &series.LocalizedName,
		&series.SortName, &series.Publisher, &series.Imprint, &series.FolderPath,
		&startingYear, &series.Summary, &series.AgeRating, &series.Language,
		&createdAt, &updatedAt,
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
