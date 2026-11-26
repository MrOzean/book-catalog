package search

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestIsDefaultBrowseQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query catalog.PublicationQuery
		want  bool
	}{
		{name: "available only", query: catalog.PublicationQuery{Availability: "available"}, want: true},
		{name: "available with sort", query: catalog.PublicationQuery{Availability: "available", Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderDescending}, want: true},
		{name: "available with format", query: catalog.PublicationQuery{Availability: "available", Formats: []string{"fb2"}}, want: true},
		{name: "no availability filter", query: catalog.PublicationQuery{}, want: false},
		{name: "format without availability", query: catalog.PublicationQuery{Formats: []string{"fb2"}}, want: false},
		{name: "multiple formats", query: catalog.PublicationQuery{Availability: "available", Formats: []string{"fb2", "epub"}}, want: false},
		{name: "missing availability", query: catalog.PublicationQuery{Availability: "missing"}, want: false},
		{name: "single library scope", query: catalog.PublicationQuery{Availability: "available", LibraryIDs: []uuid.UUID{uuid.Must(uuid.NewV7())}}, want: true},
		{name: "multiple libraries", query: catalog.PublicationQuery{Availability: "available", LibraryIDs: []uuid.UUID{uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())}}, want: false},
		{name: "search text", query: catalog.PublicationQuery{Availability: "available", Search: "хорус"}, want: false},
		{name: "extra language filter", query: catalog.PublicationQuery{Availability: "available", Languages: []string{"ru"}}, want: false},
		{name: "hide duplicates", query: catalog.PublicationQuery{Availability: "available", HideDuplicates: true}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := isDefaultBrowseQuery(test.query); got != test.want {
				t.Errorf("isDefaultBrowseQuery(%+v) = %v, want %v", test.query, got, test.want)
			}
		})
	}
}

// TestSearchServesDefaultBrowseFromAvailabilityIndex проверяет маршрутизацию:
// дефолтный browse-запрос обслуживается листингом SQLite по материализованному
// флагу (engine == nil — Bleve не трогается), курсор кодируется в формате
// Bleve-пути.
func TestSearchServesDefaultBrowseFromAvailabilityIndex(t *testing.T) {
	t.Parallel()

	firstID := uuid.Must(uuid.NewV7())
	secondID := uuid.Must(uuid.NewV7())
	repository := &fakePublicationRepository{
		byIDs: map[uuid.UUID]catalog.Publication{
			firstID:  {ID: firstID, Title: "Анна Каренина"},
			secondID: {ID: secondID, Title: "Братья Карамазовы"},
		},
		browsePage: catalog.AvailableBrowsePage{
			IDs:     []uuid.UUID{firstID, secondID},
			HasMore: true,
			LastKey: "братья карамазовы",
			LastID:  secondID,
		},
	}
	service := NewService(nil, repository, nil)

	page, err := service.Search(context.Background(), catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortTitle,
		Order:        catalog.SortOrderAscending,
		PageSize:     2,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if repository.browseCalls != 1 {
		t.Fatalf("ListAvailableBrowseIDs calls = %d, want 1", repository.browseCalls)
	}
	if repository.lastBrowseQuery.Format != "" {
		t.Errorf("browse query Format = %q, want empty", repository.lastBrowseQuery.Format)
	}
	if len(page.Items) != 2 || page.Items[0].ID != firstID || page.Items[1].ID != secondID {
		t.Fatalf("page.Items = %+v, want [%s %s]", page.Items, firstID, secondID)
	}
	if !page.HasMore || page.NextCursor == "" {
		t.Fatalf("page = hasMore %v cursor %q, want true and non-empty", page.HasMore, page.NextCursor)
	}

	// Курсор — в формате Bleve-пути: [sortTitle, id]. Запрос нормализуется,
	// как на боевом пути: курсор сверяется с нормализованными условиями.
	decodeQuery := catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortTitle,
		Order:        catalog.SortOrderAscending,
		Cursor:       page.NextCursor,
	}
	if err := catalog.NormalizePublicationQuery(&decodeQuery); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	cursor, err := decodeSearchCursor(decodeQuery)
	if err != nil {
		t.Fatalf("decodeSearchCursor() error = %v", err)
	}
	if len(cursor.After) != 2 || cursor.After[0] != "братья карамазовы" || cursor.After[1] != secondID.String() {
		t.Errorf("cursor After = %v, want [братья карамазовы %s]", cursor.After, secondID)
	}
}

// TestAvailableBrowseCreatedAtCursorConversion проверяет конвертацию курсора
// сортировки createdAt: наружу — prefix-coded наносекунды (формат Bleve),
// в SQLite-листинг — строка RFC3339Nano колонки created_at. Так старые
// курсоры Bleve-пути продолжают работать.
func TestAvailableBrowseCreatedAtCursorConversion(t *testing.T) {
	t.Parallel()

	created := time.Date(2026, 1, 10, 12, 30, 0, 123456789, time.UTC)
	lastID := uuid.Must(uuid.NewV7())
	repository := &fakePublicationRepository{
		browsePage: catalog.AvailableBrowsePage{
			IDs:     []uuid.UUID{lastID},
			HasMore: true,
			LastKey: created.Format(time.RFC3339Nano),
			LastID:  lastID,
		},
	}
	service := NewService(nil, repository, nil)

	page, err := service.Search(context.Background(), catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortCreatedAt,
		Order:        catalog.SortOrderAscending,
		PageSize:     1,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	// В курсоре — prefix-coded наносекунды, как у Bleve. Запрос нормализуется,
	// как на боевом пути: курсор сверяется с нормализованными условиями.
	decodeQuery := catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortCreatedAt,
		Order:        catalog.SortOrderAscending,
		Cursor:       page.NextCursor,
	}
	if err := catalog.NormalizePublicationQuery(&decodeQuery); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	cursor, err := decodeSearchCursor(decodeQuery)
	if err != nil {
		t.Fatalf("decodeSearchCursor() error = %v", err)
	}
	wantKey := encodeCreatedSortKey(created.UnixNano())
	if cursor.After[0] != wantKey {
		t.Errorf("cursor After[0] = %q, want prefix-coded %q", cursor.After[0], wantKey)
	}

	// Обратная конвертация: курсор с prefix-coded значением превращается
	// в строку RFC3339Nano для листинга.
	second := catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortCreatedAt,
		Order:        catalog.SortOrderAscending,
		PageSize:     1,
		Cursor:       page.NextCursor,
	}
	if _, err := service.Search(context.Background(), second); err != nil {
		t.Fatalf("Search(cursor) error = %v", err)
	}
	got := repository.lastBrowseQuery
	if !got.HasCursor || got.AfterKey != created.Format(time.RFC3339Nano) || got.AfterID != lastID {
		t.Errorf("browse query = %+v, want cursor (%q, %s)",
			got, created.Format(time.RFC3339Nano), lastID)
	}
}

// TestSearchAvailableBrowsePassesFormatThrough проверяет, что фильтры format
// и libraryId дефолтного режима доезжают до листинга SQLite.
func TestSearchAvailableBrowsePassesFormatThrough(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	id := uuid.Must(uuid.NewV7())
	repository := &fakePublicationRepository{
		byIDs: map[uuid.UUID]catalog.Publication{id: {ID: id, Title: "Книга"}},
		browsePage: catalog.AvailableBrowsePage{
			IDs: []uuid.UUID{id}, HasMore: false, LastKey: "книга", LastID: id,
		},
	}
	service := NewService(nil, repository, nil)

	page, err := service.Search(context.Background(), catalog.PublicationQuery{
		LibraryIDs:   []uuid.UUID{libraryID},
		Availability: availabilityValue,
		Formats:      []string{"fb2"},
		Sort:         catalog.PublicationSortTitle,
		PageSize:     10,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if repository.browseCalls != 1 {
		t.Fatalf("ListAvailableBrowseIDs calls = %d, want 1 (format+library обслуживаются SQLite)", repository.browseCalls)
	}
	if repository.lastBrowseQuery.Format != "fb2" {
		t.Errorf("browse query Format = %q, want fb2", repository.lastBrowseQuery.Format)
	}
	if repository.lastBrowseQuery.LibraryID != libraryID {
		t.Errorf("browse query LibraryID = %s, want %s", repository.lastBrowseQuery.LibraryID, libraryID)
	}
	if len(page.Items) != 1 || page.Items[0].ID != id {
		t.Errorf("page.Items = %+v, want [%s]", page.Items, id)
	}
}

func TestAvailableBrowseRejectsMismatchedCursor(t *testing.T) {
	t.Parallel()

	lastID := uuid.Must(uuid.NewV7())
	repository := &fakePublicationRepository{
		browsePage: catalog.AvailableBrowsePage{
			IDs: []uuid.UUID{lastID}, HasMore: true, LastKey: "ключ", LastID: lastID,
		},
	}
	service := NewService(nil, repository, nil)

	page, err := service.Search(context.Background(), catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortTitle,
		PageSize:     1,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	// Курсор, полученный под другую сортировку, отклоняется.
	_, err = service.Search(context.Background(), catalog.PublicationQuery{
		Availability: availabilityValue,
		Sort:         catalog.PublicationSortCreatedAt,
		PageSize:     1,
		Cursor:       page.NextCursor,
	})
	if err == nil {
		t.Error("Search() with mismatched cursor error = nil, want rejection")
	}
}
