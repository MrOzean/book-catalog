package catalogsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// availablePublicationCond ограничивает выборку активными публикациями с
// доступным файлом активного поколения. Использует материализованную
// колонку available_format (частичные индексы 00006/00007/00013), а не
// коррелированный EXISTS по media_files: на миллионном каталоге EXISTS на
// каждую строку превращал OPDS-фасеты в минуты.
const availablePublicationCond = `
	p.deleted = 0
	AND p.available_format != ''`

// GetPublication возвращает публикацию по UUID (для OPDS-записей). Метод
// повторяет семантику importing.Service.GetPublication поверх того же
// хранилища.
func (store *PublicationStore) GetPublication(ctx context.Context, id uuid.UUID) (catalog.Publication, error) {
	if id == uuid.Nil {
		return catalog.Publication{}, catalog.ValidationError("publication id is required")
	}
	publications, err := store.ListPublicationsByIDs(ctx, []uuid.UUID{id})
	if err != nil {
		return catalog.Publication{}, err
	}
	if len(publications) == 0 {
		return catalog.Publication{}, fmt.Errorf("%w: %s", catalog.ErrPublicationNotFound, id)
	}
	return publications[0], nil
}

// ListAuthorFacets возвращает страницу авторов активного каталога с числом
// доступных публикаций. hasMore определяется запросом limit+1.
//
// Запрос идёт от индекса contributors_sort_name_idx в его порядке; GROUP BY
// повторяет порядок индекса, поэтому SQLite не строит TEMP B-TREE и может
// остановиться после LIMIT групп. COUNT(*) корректен: PK
// publication_contributors гарантирует одну связь publication+contributor+role.
func (store *PublicationStore) ListAuthorFacets(
	ctx context.Context,
	libraryID uuid.UUID,
	kind catalog.LibraryKind,
	offset, limit int,
) ([]catalog.AuthorFacet, bool, error) {
	if limit < 1 {
		return nil, false, fmt.Errorf("author facets limit must be positive")
	}
	where := availablePublicationCond
	args := make([]any, 0, 4)
	if libraryID != uuid.Nil {
		where += " AND p.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	if kind != "" {
		where += " AND p.library_id IN (SELECT id FROM libraries WHERE kind = ?)"
		args = append(args, string(kind))
	}
	args = append(args, limit+1, offset)
	// INDEXED BY + CROSS JOIN намеренно фиксируют план: без INDEXED BY
	// статистика SQLite на реальной базе выбирает скан PK contributors
	// (порядок id) с TEMP B-TREE для ORDER BY — это 30+ секунд на 230k
	// авторов. С внешним индексом авторов строки уже упорядочены по
	// GROUP BY/ORDER BY, группировка потоковая и LIMIT останавливает чтение
	// после 51 автора (~40 мс на базе 2.37M публикаций).
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT c.id, c.canonical_name, c.sort_name, COUNT(*)
		FROM contributors c INDEXED BY contributors_sort_name_idx
		CROSS JOIN publication_contributors pc
		CROSS JOIN publications p
		WHERE pc.contributor_id = c.id AND pc.role = 'author'
			AND p.id = pc.publication_id
			AND `+where+`
		GROUP BY c.sort_name, c.canonical_name, c.id
		ORDER BY c.sort_name, c.canonical_name, c.id
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query author facets: %w", err)
	}
	defer rows.Close()
	items := make([]catalog.AuthorFacet, 0, limit)
	for rows.Next() {
		var rawID []byte
		var item catalog.AuthorFacet
		if err := rows.Scan(&rawID, &item.Name, &item.SortName, &item.Count); err != nil {
			return nil, false, fmt.Errorf("scan author facet: %w", err)
		}
		if item.ID, err = decodeUUID(rawID); err != nil {
			return nil, false, fmt.Errorf("decode author facet ID: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate author facets: %w", err)
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}

// GetAuthorFacet возвращает автора по UUID с числом доступных публикаций.
func (store *PublicationStore) GetAuthorFacet(ctx context.Context, id uuid.UUID) (catalog.AuthorFacet, error) {
	var rawID []byte
	var item catalog.AuthorFacet
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT c.id, c.canonical_name, c.sort_name, COUNT(*)
		FROM contributors c
		JOIN publication_contributors pc ON pc.contributor_id = c.id AND pc.role = 'author'
		JOIN publications p ON p.id = pc.publication_id
		WHERE c.id = ? AND `+availablePublicationCond+`
		GROUP BY c.id, c.canonical_name, c.sort_name
	`, encodeUUID(id)).Scan(&rawID, &item.Name, &item.SortName, &item.Count)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.AuthorFacet{}, catalog.ErrAuthorNotFound
	}
	if err != nil {
		return catalog.AuthorFacet{}, fmt.Errorf("query author facet: %w", err)
	}
	if item.ID, err = decodeUUID(rawID); err != nil {
		return catalog.AuthorFacet{}, fmt.Errorf("decode author facet ID: %w", err)
	}
	return item, nil
}

// ListSeriesFacets возвращает страницу серий активного каталога с числом
// доступных публикаций. Частичный индекс publications_available_series_idx
// покрывает фильтр и порядок, поэтому выборка потоковая и с ранним LIMIT.
func (store *PublicationStore) ListSeriesFacets(
	ctx context.Context,
	libraryID uuid.UUID,
	kind catalog.LibraryKind,
	offset, limit int,
) ([]catalog.SeriesFacet, bool, error) {
	if limit < 1 {
		return nil, false, fmt.Errorf("series facets limit must be positive")
	}
	where := availablePublicationCond + " AND p.sort_series_name != ''"
	args := make([]any, 0, 4)
	if libraryID != uuid.Nil {
		where += " AND p.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	if kind != "" {
		where += " AND p.library_id IN (SELECT id FROM libraries WHERE kind = ?)"
		args = append(args, string(kind))
	}
	args = append(args, limit+1, offset)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT MIN(p.series_name), p.sort_series_name, COUNT(*)
		FROM publications p
		WHERE `+where+`
		GROUP BY p.sort_series_name
		ORDER BY p.sort_series_name
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query series facets: %w", err)
	}
	defer rows.Close()
	items := make([]catalog.SeriesFacet, 0, limit)
	for rows.Next() {
		var item catalog.SeriesFacet
		if err := rows.Scan(&item.Name, &item.SortName, &item.Count); err != nil {
			return nil, false, fmt.Errorf("scan series facet: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate series facets: %w", err)
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}

// GetSeriesFacet возвращает серию по нормализованному имени.
func (store *PublicationStore) GetSeriesFacet(ctx context.Context, sortName string) (catalog.SeriesFacet, error) {
	var item catalog.SeriesFacet
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT MIN(p.series_name), p.sort_series_name, COUNT(*)
		FROM publications p
		WHERE p.sort_series_name = ? AND `+availablePublicationCond+`
		GROUP BY p.sort_series_name
	`, sortName).Scan(&item.Name, &item.SortName, &item.Count)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.SeriesFacet{}, catalog.ErrSeriesNotFound
	}
	if err != nil {
		return catalog.SeriesFacet{}, fmt.Errorf("query series facet: %w", err)
	}
	return item, nil
}

// ListGenreFacets возвращает страницу канонических жанров активного каталога,
// у которых есть хотя бы одна доступная публикация. Счётчики намеренно не
// считаются: COUNT по 3.6M связей на миллионной базе занимает ~1.4 с, тогда
// как DISTINCT по индексу genre_id с EXISTS по PK публикации отдаёт страницу
// за десятки миллисекунд (Count остаётся 0 — OPDS-навигации он не обязателен).
func (store *PublicationStore) ListGenreFacets(
	ctx context.Context,
	libraryID uuid.UUID,
	kind catalog.LibraryKind,
	offset, limit int,
) ([]catalog.GenreFacet, bool, error) {
	if limit < 1 {
		return nil, false, fmt.Errorf("genre facets limit must be positive")
	}
	existsCond := availablePublicationCond
	args := make([]any, 0, 4)
	if libraryID != uuid.Nil {
		existsCond += " AND p.library_id = ?"
		args = append(args, encodeUUID(libraryID))
	}
	if kind != "" {
		existsCond += " AND p.library_id IN (SELECT id FROM libraries WHERE kind = ?)"
		args = append(args, string(kind))
	}
	args = append(args, limit+1, offset)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT pg.genre_id
		FROM publication_genres pg
		WHERE EXISTS (
			SELECT 1 FROM publications p
			WHERE p.id = pg.publication_id AND `+existsCond+`
		)
		ORDER BY pg.genre_id
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query genre facets: %w", err)
	}
	defer rows.Close()
	items := make([]catalog.GenreFacet, 0, limit)
	for rows.Next() {
		var item catalog.GenreFacet
		if err := rows.Scan(&item.ID); err != nil {
			return nil, false, fmt.Errorf("scan genre facet: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate genre facets: %w", err)
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}
