package i18n

// Message — ключ локализованного сообщения бэкенда.
type Message string

// Ключи сообщений OPDS/OpenSearch. Тексты для всех поддерживаемых языков
// лежат в catalogs; полнота проверяется тестом.
const (
	MsgCatalogTitle      Message = "catalog.title"
	MsgSearch            Message = "search"
	MsgSearchDescription Message = "search.description"
	MsgNewArrivals       Message = "new_arrivals"
	MsgRecentlyAdded     Message = "recently_added"
	MsgTitles            Message = "titles"
	MsgAllByTitle        Message = "all_by_title"
	MsgLibraries         Message = "libraries"
	MsgLibrarySources    Message = "library_sources"
	MsgAuthors           Message = "authors"
	MsgBooksByAuthor     Message = "books_by_author"
	MsgSeries            Message = "series"
	MsgBooksBySeries     Message = "books_by_series"
	MsgGenres            Message = "genres"
	MsgBooksByGenre      Message = "books_by_genre"
	MsgMyReading         Message = "my_reading"
	MsgMyReadingSummary  Message = "my_reading_summary"
	MsgContinueReading   Message = "continue_reading"
	MsgWantToRead        Message = "want_to_read"
	MsgReading           Message = "reading"
	MsgRead              Message = "read"
	MsgMyShelves         Message = "my_shelves"
	MsgMySmartLists      Message = "my_smart_lists"
	MsgBooksCount        Message = "books_count"
	MsgProgress          Message = "progress"
	MsgStatusTitle       Message = "status_title"
	MsgFormat            Message = "format"
	MsgAllFormats        Message = "all_formats"
	MsgSort              Message = "sort"
	MsgByTitle           Message = "by_title"
	MsgAuthorTitle       Message = "author_title"
	MsgSeriesTitle       Message = "series_title"
	MsgGenreTitle        Message = "genre_title"
	MsgCompleteEntry     Message = "complete_entry"
	MsgOPDS2             Message = "opds2"
	MsgPreviousPage      Message = "previous_page"
	MsgNextPage          Message = "next_page"
	MsgComics            Message = "comics"
	MsgManga             Message = "manga"
	MsgComicSeries       Message = "comic_series"
	MsgPublishers        Message = "publishers"
	MsgComicsSummary     Message = "comics_summary"
)

var catalogs = map[Lang]map[Message]string{
	RU: {
		MsgCatalogTitle:      "Каталог книг",
		MsgSearch:            "Поиск",
		MsgSearchDescription: "Поиск по каталогу книг",
		MsgNewArrivals:       "Новинки",
		MsgRecentlyAdded:     "Недавно добавленные книги",
		MsgTitles:            "Названия",
		MsgAllByTitle:        "Все книги по названию",
		MsgLibraries:         "Библиотеки",
		MsgLibrarySources:    "Источники библиотек",
		MsgAuthors:           "Авторы",
		MsgBooksByAuthor:     "Книги по авторам",
		MsgSeries:            "Серии",
		MsgBooksBySeries:     "Книги по сериям",
		MsgGenres:            "Жанры",
		MsgBooksByGenre:      "Книги по жанрам",
		MsgMyReading:         "Моё чтение",
		MsgMyReadingSummary:  "Читаю сейчас, полки и умные списки",
		MsgContinueReading:   "Читаю сейчас",
		MsgWantToRead:        "Хочу прочитать",
		MsgReading:           "Читаю",
		MsgRead:              "Прочитано",
		MsgMyShelves:         "Мои полки",
		MsgMySmartLists:      "Мои умные списки",
		MsgBooksCount:        "Книг: %d",
		MsgProgress:          "Прочитано: %d%%",
		MsgStatusTitle:       "Статус: %s",
		MsgFormat:            "Формат",
		MsgAllFormats:        "Все форматы",
		MsgSort:              "Сортировка",
		MsgByTitle:           "По названию",
		MsgAuthorTitle:       "Автор: %s",
		MsgSeriesTitle:       "Серия: %s",
		MsgGenreTitle:        "Жанр: %s",
		MsgCompleteEntry:     "Полная запись",
		MsgOPDS2:             "Каталог OPDS 2.0 (JSON)",
		MsgPreviousPage:      "← Назад (стр. %d)",
		MsgNextPage:          "Далее (стр. %d) →",
		MsgComics:            "Комиксы",
		MsgManga:             "Манга",
		MsgComicSeries:       "Серии комиксов",
		MsgPublishers:        "Издатели",
		MsgComicsSummary:     "Комиксы и манга",
	},
	EN: {
		MsgCatalogTitle:      "Book Catalog",
		MsgSearch:            "Search",
		MsgSearchDescription: "Search the book catalog",
		MsgNewArrivals:       "New arrivals",
		MsgRecentlyAdded:     "Recently added books",
		MsgTitles:            "Titles",
		MsgAllByTitle:        "All books by title",
		MsgLibraries:         "Libraries",
		MsgLibrarySources:    "Library sources",
		MsgAuthors:           "Authors",
		MsgBooksByAuthor:     "Books by author",
		MsgSeries:            "Series",
		MsgBooksBySeries:     "Books by series",
		MsgGenres:            "Genres",
		MsgBooksByGenre:      "Books by genre",
		MsgMyReading:         "My reading",
		MsgMyReadingSummary:  "Continue reading, shelves and smart lists",
		MsgContinueReading:   "Continue reading",
		MsgWantToRead:        "Want to read",
		MsgReading:           "Reading",
		MsgRead:              "Read",
		MsgMyShelves:         "My shelves",
		MsgMySmartLists:      "My smart lists",
		MsgBooksCount:        "Books: %d",
		MsgProgress:          "Progress: %d%%",
		MsgStatusTitle:       "Status: %s",
		MsgFormat:            "Format",
		MsgAllFormats:        "All formats",
		MsgSort:              "Sort",
		MsgByTitle:           "By title",
		MsgAuthorTitle:       "Author: %s",
		MsgSeriesTitle:       "Series: %s",
		MsgGenreTitle:        "Genre: %s",
		MsgCompleteEntry:     "Complete entry",
		MsgOPDS2:             "OPDS 2.0 catalog (JSON)",
		MsgPreviousPage:      "← Previous (page %d)",
		MsgNextPage:          "Next (page %d) →",
		MsgComics:            "Comics",
		MsgManga:             "Manga",
		MsgComicSeries:       "Comic series",
		MsgPublishers:        "Publishers",
		MsgComicsSummary:     "Comics and manga",
	},
}

// Text возвращает сообщение на выбранном языке с подстановкой аргументов.
// Неизвестный язык сводится к ru, отсутствующий перевод — к ru.
func Text(lang Lang, message Message, args ...any) string {
	resolved := Resolve(lang, Default)
	text := catalogs[resolved][message]
	if text == "" {
		text = catalogs[Default][message]
	}
	if text == "" {
		text = string(message)
	}
	return Format(text, args...)
}
