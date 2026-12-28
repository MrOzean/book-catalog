package opds

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/i18n"
	"bookcatalog/internal/reading"
)

// ReadingStore — персональные данные чтения для лент /opds/me/*.
type ReadingStore interface {
	ListContinue(ctx context.Context, userID uuid.UUID, page reading.PageRequest) (reading.ProgressPage, error)
	ListStatuses(ctx context.Context, userID uuid.UUID, status reading.Status, page reading.PageRequest) (reading.StatusPage, error)
	ListShelves(ctx context.Context, userID uuid.UUID) ([]reading.Shelf, error)
	GetShelf(ctx context.Context, userID, shelfID uuid.UUID) (reading.Shelf, error)
	ListShelfItems(ctx context.Context, userID, shelfID uuid.UUID) ([]reading.ShelfItem, error)
	ListSmartLists(ctx context.Context, userID uuid.UUID) ([]reading.SmartList, error)
	GetSmartList(ctx context.Context, userID, listID uuid.UUID) (reading.SmartList, error)
}

func (s *Service) publicationEntries(
	ctx context.Context,
	lang i18n.Lang,
	base string,
	ids []uuid.UUID,
	request Request,
	decorate func(*Entry, catalog.Publication),
) ([]Entry, error) {
	if len(ids) == 0 {
		return []Entry{}, nil
	}
	publications, err := s.publications.ListPublicationsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	names, err := s.loadGenreNames(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]catalog.Publication, len(publications))
	for _, publication := range publications {
		byID[publication.ID] = publication
	}
	entries := make([]Entry, 0, len(ids))
	for _, id := range ids {
		publication, ok := byID[id]
		if !ok || !hasAvailableFile(publication) {
			continue
		}
		entry := s.buildEntry(lang, base, publication, names, request)
		if decorate != nil {
			decorate(&entry, publication)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func appendSummaryLine(summary, line string) string {
	if strings.TrimSpace(summary) == "" {
		return line
	}
	return summary + "\n" + line
}

// PersonalRoot возвращает персональную навигационную ленту /opds/me.
func (s *Service) PersonalRoot(ctx context.Context, _ uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	prefix := request.prefix()
	navType := request.feedMediaType(FeedKindNavigation)
	acqType := request.feedMediaType(FeedKindAcquisition)
	now := s.now().UTC()
	feed := s.newFeed(base, prefix+"/me", i18n.Text(lang, i18n.MsgMyReading), FeedKindNavigation, request, now)
	feed.Entries = []Entry{
		s.navEntry(base, base+prefix+"/me/reading", i18n.Text(lang, i18n.MsgContinueReading),
			"", RelSubsection, acqType, now),
		s.navEntry(base, base+prefix+"/me/statuses/want", i18n.Text(lang, i18n.MsgWantToRead),
			"", RelSubsection, acqType, now),
		s.navEntry(base, base+prefix+"/me/statuses/reading", i18n.Text(lang, i18n.MsgReading),
			"", RelSubsection, acqType, now),
		s.navEntry(base, base+prefix+"/me/statuses/done", i18n.Text(lang, i18n.MsgRead),
			"", RelSubsection, acqType, now),
		s.navEntry(base, base+prefix+"/me/shelves", i18n.Text(lang, i18n.MsgMyShelves),
			"", RelSubsection, navType, now),
		s.navEntry(base, base+prefix+"/me/smart-lists", i18n.Text(lang, i18n.MsgMySmartLists),
			"", RelSubsection, navType, now),
	}
	return feed, nil
}

// ReadingFeed возвращает acquisition-ленту «Читаю сейчас» с прогрессом в
// summary записей.
func (s *Service) ReadingFeed(ctx context.Context, userID uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	result, err := s.reading.ListContinue(ctx, userID, reading.PageRequest{Page: page, PageSize: pageSize})
	if err != nil {
		return Feed{}, err
	}
	ids := make([]uuid.UUID, 0, len(result.Items))
	progressByID := make(map[uuid.UUID]reading.Progress, len(result.Items))
	for _, progress := range result.Items {
		ids = append(ids, progress.PublicationID)
		progressByID[progress.PublicationID] = progress
	}
	entries, err := s.publicationEntries(ctx, lang, base, ids, request, func(entry *Entry, publication catalog.Publication) {
		if progress, ok := progressByID[publication.ID]; ok {
			percent := int(progress.Fraction*100 + 0.5)
			if percent < 0 {
				percent = 0
			}
			if percent > 100 {
				percent = 100
			}
			line := i18n.Text(lang, i18n.MsgProgress, percent)
			entry.Summary = appendSummaryLine(entry.Summary, line)
		}
	})
	if err != nil {
		return Feed{}, err
	}
	path := request.prefix() + "/me/reading"
	feed := s.newFeed(base, path, i18n.Text(lang, i18n.MsgContinueReading), FeedKindAcquisition, request, s.now().UTC())
	feed.Entries = entries
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, nil, request.feedMediaType(FeedKindAcquisition))
	return feed, nil
}

// StatusFeed возвращает acquisition-ленту публикаций со статусом чтения.
func (s *Service) StatusFeed(ctx context.Context, userID uuid.UUID, status string, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	status = strings.ToLower(strings.TrimSpace(status))
	switch reading.Status(status) {
	case reading.StatusWant, reading.StatusReading, reading.StatusDone:
	default:
		return Feed{}, catalog.ValidationError("status must be \"want\", \"reading\" or \"done\"")
	}
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	result, err := s.reading.ListStatuses(ctx, userID, reading.Status(status), reading.PageRequest{Page: page, PageSize: pageSize})
	if err != nil {
		return Feed{}, err
	}
	ids := make([]uuid.UUID, 0, len(result.Items))
	for _, item := range result.Items {
		ids = append(ids, item.PublicationID)
	}
	entries, err := s.publicationEntries(ctx, lang, base, ids, request, nil)
	if err != nil {
		return Feed{}, err
	}
	title := i18n.Text(lang, i18n.MsgStatusTitle, status)
	switch reading.Status(status) {
	case reading.StatusWant:
		title = i18n.Text(lang, i18n.MsgWantToRead)
	case reading.StatusReading:
		title = i18n.Text(lang, i18n.MsgReading)
	case reading.StatusDone:
		title = i18n.Text(lang, i18n.MsgRead)
	}
	path := request.prefix() + "/me/statuses/" + status
	feed := s.newFeed(base, path, title, FeedKindAcquisition, request, s.now().UTC())
	feed.Entries = entries
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, nil, request.feedMediaType(FeedKindAcquisition))
	return feed, nil
}

// ShelvesFeed возвращает навигационную ленту личных полок.
func (s *Service) ShelvesFeed(ctx context.Context, userID uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	now := s.now().UTC()
	shelves, err := s.reading.ListShelves(ctx, userID)
	if err != nil {
		return Feed{}, err
	}
	prefix := request.prefix()
	feed := s.newFeed(base, prefix+"/me/shelves", i18n.Text(lang, i18n.MsgMyShelves), FeedKindNavigation, request, now)
	feed.Entries = make([]Entry, 0, len(shelves))
	for _, shelf := range shelves {
		href := base + prefix + "/me/shelves/" + shelf.ID.String()
		feed.Entries = append(feed.Entries, s.navEntry(base, href, shelf.Name, shelf.Description,
			RelSubsection, request.feedMediaType(FeedKindAcquisition), shelf.UpdatedAt))
	}
	return feed, nil
}

// ShelfFeed возвращает acquisition-ленту одной личной полки в ручном порядке.
func (s *Service) ShelfFeed(ctx context.Context, userID, shelfID uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	shelf, err := s.reading.GetShelf(ctx, userID, shelfID)
	if err != nil {
		if errors.Is(err, reading.ErrShelfNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	items, err := s.reading.ListShelfItems(ctx, userID, shelfID)
	if err != nil {
		if errors.Is(err, reading.ErrShelfNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	start := (page - 1) * pageSize
	if start > len(items) {
		start = len(items)
	}
	end := start + pageSize
	hasMore := end < len(items)
	if end > len(items) {
		end = len(items)
	}
	pageItems := items[start:end]
	ids := make([]uuid.UUID, 0, len(pageItems))
	for _, item := range pageItems {
		// Серийные элементы полок в OPDS-ленте публикаций пропускаются:
		// OPDS-карточки строятся только для публикаций (книг и выпусков).
		if item.PublicationID == nil {
			continue
		}
		ids = append(ids, *item.PublicationID)
	}
	entries, err := s.publicationEntries(ctx, lang, base, ids, request, nil)
	if err != nil {
		return Feed{}, err
	}
	path := request.prefix() + "/me/shelves/" + shelfID.String()
	feed := s.newFeed(base, path, shelf.Name, FeedKindAcquisition, request, s.now().UTC())
	feed.Entries = entries
	s.addPaging(&feed, base, path, page, pageSize, hasMore, nil, request.feedMediaType(FeedKindAcquisition))
	return feed, nil
}

// SmartListsFeed возвращает навигационную ленту умных списков пользователя.
func (s *Service) SmartListsFeed(ctx context.Context, userID uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	now := s.now().UTC()
	lists, err := s.reading.ListSmartLists(ctx, userID)
	if err != nil {
		return Feed{}, err
	}
	prefix := request.prefix()
	feed := s.newFeed(base, prefix+"/me/smart-lists", i18n.Text(lang, i18n.MsgMySmartLists), FeedKindNavigation, request, now)
	feed.Entries = make([]Entry, 0, len(lists))
	for _, list := range lists {
		href := base + prefix + "/me/smart-lists/" + list.ID.String()
		feed.Entries = append(feed.Entries, s.navEntry(base, href, list.Name, "",
			RelSubsection, request.feedMediaType(FeedKindAcquisition), list.UpdatedAt))
	}
	return feed, nil
}

// SmartListFeed вычисляет умный список пользователя через поисковый сервис
// (с персональными фильтрами чтения) и возвращает acquisition-ленту.
func (s *Service) SmartListFeed(ctx context.Context, userID, listID uuid.UUID, request Request) (Feed, error) {
	if s.reading == nil {
		return Feed{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	list, err := s.reading.GetSmartList(ctx, userID, listID)
	if err != nil {
		if errors.Is(err, reading.ErrSmartListNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	query, err := catalog.ParseSmartListRule(list.Rule)
	if err != nil {
		return Feed{}, err
	}
	query.ReaderID = userID
	query.Page = page
	query.PageSize = pageSize
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	entries, err := s.buildEntries(ctx, lang, base, result.Items, request)
	if err != nil {
		return Feed{}, err
	}
	path := request.prefix() + "/me/smart-lists/" + listID.String()
	feed := s.newFeed(base, path, list.Name, FeedKindAcquisition, request, s.now().UTC())
	feed.Entries = entries
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, nil, request.feedMediaType(FeedKindAcquisition))
	return feed, nil
}
