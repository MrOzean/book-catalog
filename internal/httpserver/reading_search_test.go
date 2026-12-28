package httpserver

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

func TestShelfPublicationMatches(t *testing.T) {
	t.Parallel()
	publication := catalog.Publication{
		Title:      "Война и мир",
		Authors:    []catalog.Contributor{{Name: "Толстой Лев Николаевич"}},
		SeriesName: "Русская классика",
	}
	cases := []struct {
		query string
		want  bool
	}{
		{"война", true},
		{"ВОЙНА мир", true},
		{"толстой война", true},
		{"война классика", true},
		{"  лев   мир  ", true},
		{"война дюма", false},
		{"достоевский", false},
	}
	for _, tc := range cases {
		if got := shelfPublicationMatches(publication, shelfSearchWords(tc.query)); got != tc.want {
			t.Errorf("shelfPublicationMatches(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}

	yoBook := catalog.Publication{Title: "Преступление и наказание", Authors: []catalog.Contributor{{Name: "Достоевский Фёдор"}}}
	if !shelfPublicationMatches(yoBook, shelfSearchWords("федор")) {
		t.Fatal("ё/е в авторе должны совпадать")
	}
	if !shelfPublicationMatches(catalog.Publication{Title: "Ёлки"}, shelfSearchWords("елки")) {
		t.Fatal("ё/е в названии должны совпадать")
	}
}

func TestReadingStatusShelfSearch(t *testing.T) {
	t.Parallel()
	handler, importer, _ := newReadingTestServer(t, "auto")

	books := []catalog.Publication{
		{ID: uuid.Must(uuid.NewV7()), Title: "Война и мир. Книга первая", Authors: []catalog.Contributor{{Name: "Толстой Лев"}}},
		{ID: uuid.Must(uuid.NewV7()), Title: "Война и мир. Книга вторая", Authors: []catalog.Contributor{{Name: "Толстой Лев"}}},
		{ID: uuid.Must(uuid.NewV7()), Title: "Мастер и Маргарита", Authors: []catalog.Contributor{{Name: "Булгаков Михаил"}}},
		{ID: uuid.Must(uuid.NewV7()), Title: "Ёлочки", Authors: []catalog.Contributor{{Name: "Сергеев Сергей"}}, SeriesName: "Зимний цикл"},
		{ID: uuid.Must(uuid.NewV7()), Title: "Преступление и наказание", Authors: []catalog.Contributor{{Name: "Достоевский Фёдор"}}},
	}
	importer.page.Items = append(importer.page.Items, books...)

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	for index, book := range books {
		stamp := base.Add(time.Duration(index) * time.Minute)
		status := "reading"
		if book.ID == books[2].ID {
			// Книга с другим статусом не должна попадать на полку reading.
			status = "done"
		}
		body := PutReadingStatusRequest{PublicationID: book.ID, Status: reading.Status(status), UpdatedAt: &stamp}
		doJSON(t, handler, http.MethodPut, "/api/v1/reading/status", body, http.StatusOK)
	}

	shelfSearch := func(params url.Values, wantStatus int) ReadingStatusShelfResponse {
		t.Helper()
		params.Set("status", "reading")
		body := doJSON(t, handler, http.MethodGet, "/api/v1/reading/statuses?"+params.Encode(), nil, wantStatus)
		var response ReadingStatusShelfResponse
		if wantStatus == http.StatusOK {
			if err := json.Unmarshal(body, &response); err != nil {
				t.Fatalf("decode shelf response: %v", err)
			}
		}
		return response
	}

	// Без q — вся полка reading (4 книги: все, кроме ушедшей в done books[2]).
	all := shelfSearch(url.Values{}, http.StatusOK)
	if all.Total != 4 || len(all.Items) != 4 {
		t.Fatalf("all reading shelf = %+v, want 4 items", all)
	}

	// Слова в разных полях (название + автор) независимо от порядка слов.
	matched := shelfSearch(url.Values{"q": {"лев война"}}, http.StatusOK)
	if matched.Total != 2 || len(matched.Items) != 2 ||
		matched.Items[0].Publication.ID != books[1].ID || matched.Items[1].Publication.ID != books[0].ID {
		t.Fatalf("q=лев война = %+v, want books[1], books[0] total 2", matched)
	}

	// Регистр и ё/е не влияют; серия участвует в поиске; done-полка не смешивается.
	yo := shelfSearch(url.Values{"q": {"зимний елоч"}}, http.StatusOK)
	if yo.Total != 1 || len(yo.Items) != 1 || yo.Items[0].Publication.ID != books[3].ID {
		t.Fatalf("q=зимний елоч = %+v, want single book[3]", yo)
	}

	// Пагинация идёт по отфильтрованной выборке.
	page1 := shelfSearch(url.Values{"q": {"толстой"}, "page": {"1"}, "pageSize": {"1"}}, http.StatusOK)
	if page1.Total != 2 || !page1.HasMore || len(page1.Items) != 1 || page1.Items[0].Publication.ID != books[1].ID {
		t.Fatalf("search page 1 = %+v", page1)
	}
	page2 := shelfSearch(url.Values{"q": {"толстой"}, "page": {"2"}, "pageSize": {"1"}}, http.StatusOK)
	if page2.Total != 2 || page2.HasMore || len(page2.Items) != 1 || page2.Items[0].Publication.ID != books[0].ID {
		t.Fatalf("search page 2 = %+v", page2)
	}

	// Cursor-режим с фильтром.
	cur1 := shelfSearch(url.Values{"q": {"толстой"}, "pageSize": {"1"}}, http.StatusOK)
	if cur1.HasMore == false || cur1.NextCursor == "" {
		t.Fatalf("search cursor page 1 = %+v, want hasMore", cur1)
	}
	cur2 := shelfSearch(url.Values{"q": {"толстой"}, "cursor": {cur1.NextCursor}, "pageSize": {"1"}}, http.StatusOK)
	if cur2.HasMore || len(cur2.Items) != 1 || cur2.Items[0].Publication.ID != books[0].ID {
		t.Fatalf("search cursor page 2 = %+v", cur2)
	}

	// Пустое совпадение — пустая выборка с total=0 (не вся полка).
	none := shelfSearch(url.Values{"q": {"несуществующаякнига"}}, http.StatusOK)
	if none.Total != 0 || len(none.Items) != 0 {
		t.Fatalf("search without matches = %+v, want empty", none)
	}

	// Слишком длинный запрос — 400.
	shelfSearch(url.Values{"q": {strings.Repeat("а", maxShelfSearchQueryLen+1)}}, http.StatusBadRequest)
	// Невалидный статус с q тоже валидируется сервисом — 400.
	params := url.Values{"q": {"война"}, "status": {"bogus"}}
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/statuses?"+params.Encode(), nil, http.StatusBadRequest)
}
