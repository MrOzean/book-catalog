package catalog

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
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

func TestNormalizePublicationQueryFilterLists(t *testing.T) {
	t.Parallel()

	firstLibrary := uuid.Must(uuid.NewV7())
	secondLibrary := uuid.Must(uuid.NewV7())
	query := PublicationQuery{
		LibraryIDs: []uuid.UUID{firstLibrary, uuid.Nil, firstLibrary, secondLibrary},
		Formats:    []string{" FB2 ", ".epub", "fb2", ""},
		Languages:  []string{" RU ", "en"},
		Authors:    []string{" Пушкин ", "пушкин", "Гоголь"},
		ISBNs:      []string{"978-5-17-012345-6", "9785170123456"},
	}
	if err := NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if len(query.LibraryIDs) != 2 || query.LibraryIDs[0] != firstLibrary || query.LibraryIDs[1] != secondLibrary {
		t.Errorf("LibraryIDs = %v, want [first second] без Nil и дубликатов", query.LibraryIDs)
	}
	if len(query.Formats) != 2 || query.Formats[0] != "fb2" || query.Formats[1] != "epub" {
		t.Errorf("Formats = %v, want [fb2 epub]", query.Formats)
	}
	if len(query.Languages) != 2 || query.Languages[0] != "ru" {
		t.Errorf("Languages = %v, want [ru en]", query.Languages)
	}
	if len(query.Authors) != 2 || query.Authors[0] != "пушкин" || query.Authors[1] != "гоголь" {
		t.Errorf("Authors = %v, want [пушкин гоголь]", query.Authors)
	}
	// ISBN с дефисами и без — одно нормализованное значение.
	if len(query.ISBNs) != 1 || query.ISBNs[0] != "9785170123456" {
		t.Errorf("ISBNs = %v, want [9785170123456]", query.ISBNs)
	}
	// Операции по умолчанию — OR.
	if query.AuthorOperation != FilterOperationOr || query.GenreOperation != FilterOperationOr {
		t.Errorf("operations = %q/%q, want or", query.AuthorOperation, query.GenreOperation)
	}
}

func TestNormalizePublicationQueryFilterValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query PublicationQuery
	}{
		{name: "invalid operation", query: PublicationQuery{GenreOperation: "xor"}},
		{name: "year with yearMin", query: PublicationQuery{Year: 2000, YearMin: 1990}},
		{name: "year with yearMax", query: PublicationQuery{Year: 2000, YearMax: 2010}},
		{name: "negative yearMin", query: PublicationQuery{YearMin: -1}},
		{name: "inverted range", query: PublicationQuery{YearMin: 2010, YearMax: 2000}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if err := NormalizePublicationQuery(&test.query); err == nil {
				t.Error("NormalizePublicationQuery() error = nil, want validation error")
			}
		})
	}

	// Лимит значений одного фильтра.
	tooMany := PublicationQuery{Genres: make([]string, MaxPublicationFilterValues+1)}
	for index := range tooMany.Genres {
		tooMany.Genres[index] = fmt.Sprintf("genre-%d", index)
	}
	if err := NormalizePublicationQuery(&tooMany); err == nil {
		t.Error("NormalizePublicationQuery() error = nil, want limit error")
	}

	// Валидный диапазон и AND-операция проходят.
	valid := PublicationQuery{YearMin: 1990, YearMax: 2000, AuthorOperation: " AND "}
	if err := NormalizePublicationQuery(&valid); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if valid.AuthorOperation != FilterOperationAnd {
		t.Errorf("AuthorOperation = %q, want and", valid.AuthorOperation)
	}
}
