package httpserver

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

const (
	// maxShelfSearchQueryLen — максимальная длина запроса поиска по полке (в рунах).
	maxShelfSearchQueryLen = 200
	// shelfSearchBatchSize — порция чтения записей полки и размер батча карточек
	// (не больше reading.MaxPageSize).
	shelfSearchBatchSize = 200
)

var shelfSearchReplacer = strings.NewReplacer("ё", "е", "Ё", "е")

// normalizeShelfSearchText приводит текст к нижнему регистру и унифицирует ё/е.
func normalizeShelfSearchText(value string) string {
	return strings.ToLower(shelfSearchReplacer.Replace(value))
}

// shelfSearchWords разбивает запрос на нормализованные слова для AND-поиска.
func shelfSearchWords(query string) []string {
	return strings.Fields(normalizeShelfSearchText(query))
}

// shelfPublicationMatches проверяет, что каждое слово запроса входит подстрокой
// в название, имена авторов или серию публикации (независимо от порядка слов).
func shelfPublicationMatches(publication catalog.Publication, words []string) bool {
	authors := make([]string, 0, len(publication.Authors))
	for _, author := range publication.Authors {
		authors = append(authors, author.Name)
	}
	haystack := normalizeShelfSearchText(
		publication.Title + " " + strings.Join(authors, " ") + " " + publication.SeriesName,
	)
	for _, word := range words {
		if !strings.Contains(haystack, word) {
			return false
		}
	}
	return true
}

// filterShelfPageByQuery заполняет page.FilterIDs публикациями полки, подходящими
// под запрос q. Работает без поискового индекса: собирает ID статусных записей
// из users.sqlite курсорными порциями и фильтрует их карточки батчами через
// Importer. Пагинация и итоговый порядок остаются на ListStatuses.
func (s *Server) filterShelfPageByQuery(
	ctx context.Context,
	userID uuid.UUID,
	status reading.Status,
	query string,
	page reading.PageRequest,
) (reading.PageRequest, error) {
	shelfIDs := make([]uuid.UUID, 0)
	cursor := ""
	for {
		pageReq := reading.PageRequest{Page: 1, PageSize: shelfSearchBatchSize, Cursor: cursor}
		if cursor != "" {
			pageReq.Page = 0
		}
		chunk, err := s.deps.ReadingState.ListStatuses(ctx, userID, status, pageReq)
		if err != nil {
			return page, err
		}
		for _, record := range chunk.Items {
			shelfIDs = append(shelfIDs, record.PublicationID)
		}
		if len(chunk.Items) == 0 || !chunk.HasMore || chunk.NextCursor == "" {
			break
		}
		cursor = chunk.NextCursor
	}

	matched := make([]uuid.UUID, 0)
	words := shelfSearchWords(query)
	for start := 0; start < len(shelfIDs) && len(words) > 0; start += shelfSearchBatchSize {
		ids := shelfIDs[start:min(start+shelfSearchBatchSize, len(shelfIDs))]
		publications, err := s.deps.Importer.ListPublicationsByIDs(ctx, ids)
		if err != nil {
			return page, err
		}
		byID := make(map[uuid.UUID]catalog.Publication, len(publications))
		for _, publication := range publications {
			byID[publication.ID] = publication
		}
		// Порядок полки важнее порядка батча каталога.
		for _, id := range ids {
			if publication, ok := byID[id]; ok && shelfPublicationMatches(publication, words) {
				matched = append(matched, id)
			}
		}
	}
	page.FilterIDs = matched
	return page, nil
}
