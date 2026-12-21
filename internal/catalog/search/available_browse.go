package search

import (
	"context"
	"log/slog"
	"time"

	"github.com/blevesearch/bleve/v2/numeric"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// available_browse.go — обслуживание дефолтного browse-режима
// (availability=available, опционально format и скоуп одной библиотеки,
// без других фильтров, ~99% трафика UI) через SQLite: keyset-листинг
// идентификаторов по частичным индексам материализованной колонки
// available_format (миграции 00005-00007) и гидратация карточек.
// Фильтрованный browse через Bleve стоил ~секунду на страницу (полный
// обход совпадений ради sort-ключей docvalues), листинг по частичному
// индексу — миллисекунды на любой странице; замеры и история решения:
// docs/bleve-browse-performance.md.
//
// Курсоры этого пути побайтово совместимы с курсорами Bleve-пути (те же
// значения сортировки: сырая строка sort_title, prefix-coded наносекунды
// created_at, строка UUID), поэтому курсоры, выданные старыми версиями,
// продолжают работать.

// searchAvailableBrowse обслуживает дефолтный browse-запрос листингом
// SQLite: страница идентификаторов по частичному индексу сортировки,
// затем гидратация карточек.
func (service *Service) searchAvailableBrowse(
	ctx context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	browseQuery, err := availableBrowseQuery(query)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	page, err := service.publications.ListAvailableBrowseIDs(ctx, browseQuery)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	publications, err := service.hydratePublications(ctx, page.IDs)
	if err != nil {
		return catalog.PublicationPage{}, err
	}

	nextCursor := ""
	if page.HasMore {
		nextCursor = encodeSearchCursor(query, availableBrowseSortValues(query.Sort, page))
	}
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "default browse served from availability index",
			"sort", string(query.Sort), "order", string(query.Order),
			"page_size", query.PageSize, "count", len(publications))
	}
	return catalog.PublicationPage{
		Items:      publications,
		Page:       query.Page,
		PageSize:   query.PageSize,
		HasMore:    page.HasMore,
		NextCursor: nextCursor,
	}, nil
}

// isDefaultBrowseQuery определяет режим «каталог с доступными файлами» —
// дефолтный режим UI: фильтр availability=available, опционально format,
// скоуп не больше чем одной библиотеки и никаких других условий. Только
// такие запросы обслуживаются листингом по материализованному
// available_format: его частичные индексы (00006 — глобальный режим,
// 00007 — скоуп библиотеки) построены ровно под это множество документов.
// Несколько библиотек не поддерживаются: IN-список ломает порядок keyset-
// скана индекса. Формат хранится в SQLite и индексируется в Bleve одной и
// той же строкой (без нормализации), поэтому семантика фильтра на обоих
// путях совпадает — в отличие от ISBN/языка/авторов, см. isBrowseQuery.
func isDefaultBrowseQuery(query catalog.PublicationQuery) bool {
	return len(query.LibraryIDs) <= 1 &&
		query.Search == "" &&
		query.SearchTitle == "" &&
		query.SearchAuthor == "" &&
		query.SearchContributor == "" &&
		query.Availability == availabilityValue &&
		len(query.Formats) <= 1 &&
		len(query.Languages) == 0 &&
		len(query.Authors) == 0 &&
		len(query.Series) == 0 &&
		len(query.Genres) == 0 &&
		len(query.Keywords) == 0 &&
		len(query.ISBNs) == 0 &&
		query.Year == 0 &&
		query.YearMin == 0 &&
		query.YearMax == 0 &&
		query.Rating == 0 &&
		query.RatingMin == 0 &&
		query.Comic.Empty() &&
		!query.HideDuplicates
}

// availableBrowseQuery переводит условия поискового запроса (включая курсор)
// в параметры keyset-листинга SQLite. Курсор разбирается общим
// decodeSearchCursor — проверка соответствия условиям запроса та же, что на
// Bleve-пути.
func availableBrowseQuery(query catalog.PublicationQuery) (catalog.AvailableBrowseQuery, error) {
	browseQuery := catalog.AvailableBrowseQuery{
		Sort:       query.Sort,
		Order:      query.Order,
		PageSize:   query.PageSize,
		Offset:     query.Offset,
		FilterIDs:  query.FilterIDs,
		ExcludeIDs: query.ExcludeIDs,
	}
	// isDefaultBrowseQuery допускает не больше одного формата и одной
	// библиотеки: частичные индексы построены под скалярные фильтры.
	if len(query.Formats) == 1 {
		browseQuery.Format = query.Formats[0]
	}
	if len(query.LibraryIDs) == 1 {
		browseQuery.LibraryID = query.LibraryIDs[0]
	}
	cursor, err := decodeSearchCursor(query)
	if err != nil {
		return catalog.AvailableBrowseQuery{}, err
	}
	if cursor == nil {
		return browseQuery, nil
	}

	key, id, err := availableBrowseCursorPosition(cursor)
	if err != nil {
		return catalog.AvailableBrowseQuery{}, err
	}
	browseQuery.HasCursor = true
	browseQuery.AfterID = id
	switch query.Sort {
	case catalog.PublicationSortCreatedAt:
		// В курсоре — prefix-coded наносекунды (формат Bleve), в колонке —
		// строка RFC3339Nano: конвертируем.
		createdAt, err := decodeCreatedSortKey(key)
		if err != nil {
			return catalog.AvailableBrowseQuery{}, catalog.ValidationError("cursor is invalid")
		}
		browseQuery.AfterKey = createdAt
	case catalog.PublicationSortID:
		// Ключ сортировки по id не нужен: позиция — сам идентификатор.
	default:
		browseQuery.AfterKey = key
	}
	return browseQuery, nil
}

// availableBrowseCursorPosition извлекает позицию продолжения из курсора:
// ключ сортировки и id тай-брейка.
func availableBrowseCursorPosition(cursor *searchCursor) (string, uuid.UUID, error) {
	key := cursor.After[0]
	idValue := key
	if len(cursor.After) > 1 {
		idValue = cursor.After[1]
	}
	id, err := uuid.Parse(idValue)
	if err != nil {
		return "", uuid.Nil, catalog.ValidationError("cursor is invalid")
	}
	return key, id, nil
}

// availableBrowseSortValues формирует значения сортировки курсора в формате
// Bleve: [ключ, id] для sortTitle/createdAt (createdAt — prefix-coded
// наносекунды); для сортировки по id sortOrder отдаёт поля ["id", "id"],
// поэтому курсор повторяет обе позиции. Пустой срез — страница без курсора
// продолжения (не должно случаться: вызывается только при HasMore).
func availableBrowseSortValues(sortField catalog.PublicationSort, page catalog.AvailableBrowsePage) []string {
	switch sortField {
	case catalog.PublicationSortTitle:
		return []string{page.LastKey, page.LastID.String()}
	case catalog.PublicationSortCreatedAt:
		createdAt, err := time.Parse(time.RFC3339Nano, page.LastKey)
		if err != nil {
			logger().Warn("browse cursor createdAt key parse failed", "error", err)
			return nil
		}
		return []string{encodeCreatedSortKey(createdAt.UnixNano()), page.LastID.String()}
	default:
		return []string{page.LastID.String(), page.LastID.String()}
	}
}

// encodeCreatedSortKey кодирует момент времени так же, как docvalues поля
// createdAt Bleve: prefix-coded int64 наносекунд с нулевым сдвигом. Байты
// кодировки 7-битные, поэтому строка безопасна для JSON-курсора.
func encodeCreatedSortKey(nanos int64) string {
	return string(numeric.MustNewPrefixCodedInt64(nanos, 0))
}

// decodeCreatedSortKey конвертирует prefix-coded наносекунды из курсора в
// строку RFC3339Nano — формат колонки created_at.
func decodeCreatedSortKey(value string) (string, error) {
	nanos, err := numeric.PrefixCoded(value).Int64()
	if err != nil {
		return "", err
	}
	return time.Unix(0, nanos).UTC().Format(time.RFC3339Nano), nil
}
