package catalog

import (
	"testing"
)

func TestNormalizePublicationQueryTrimsEnumParams(t *testing.T) {
	t.Parallel()

	// Параметры приходят из query-string, где случайные пробелы (%20)
	// не должны превращать валидный запрос в ошибку валидации.
	query := PublicationQuery{
		Sort:   " title ",
		Order:  " desc\t",
		Cursor: " ",
	}
	if err := NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if query.Sort != PublicationSortTitle {
		t.Errorf("Sort = %q, want %q", query.Sort, PublicationSortTitle)
	}
	if query.Order != SortOrderDescending {
		t.Errorf("Order = %q, want %q", query.Order, SortOrderDescending)
	}
	// Курсор из одних пробелов — отсутствующий курсор: номерная пагинация.
	if query.Cursor != "" {
		t.Errorf("Cursor = %q, want пусто", query.Cursor)
	}
	if query.Page != 1 {
		t.Errorf("Page = %d, want 1", query.Page)
	}

	// Sort из одних пробелов — дефолт: id без текста, relevance с текстом.
	blank := PublicationQuery{Sort: "   "}
	if err := NormalizePublicationQuery(&blank); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if blank.Sort != PublicationSortID {
		t.Errorf("Sort = %q, want %q", blank.Sort, PublicationSortID)
	}
	blankSearch := PublicationQuery{Sort: "   ", Search: "wizard"}
	if err := NormalizePublicationQuery(&blankSearch); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if blankSearch.Sort != PublicationSortRelevance {
		t.Errorf("Sort = %q, want %q", blankSearch.Sort, PublicationSortRelevance)
	}

	// Поисковая строка из одних пробелов — пустой поиск: дефолт id,
	// а не relevance (Search тримится до выбора сортировки).
	blankSpaces := PublicationQuery{Search: "   "}
	if err := NormalizePublicationQuery(&blankSpaces); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if blankSpaces.Search != "" {
		t.Errorf("Search = %q, want пусто", blankSpaces.Search)
	}
	if blankSpaces.Sort != PublicationSortID {
		t.Errorf("Sort = %q, want %q", blankSpaces.Sort, PublicationSortID)
	}

	// Невалидное значение после тримма по-прежнему отклоняется.
	invalid := PublicationQuery{Sort: " size "}
	if err := NormalizePublicationQuery(&invalid); err == nil {
		t.Error("NormalizePublicationQuery() error = nil, want validation error")
	}
}
