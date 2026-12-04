package metadata

import (
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"
)

// fb2Document — корень FictionBook-документа. Элементы FB2 живут в
// XML-пространстве имён xmlns="http://gribuser.ru/xml/fictionbook/2.0",
// но encoding/xml сопоставляет теги по локальному имени, поэтому
// namespace в тегах структур не указывается.
type fb2Document struct {
	Description fb2Description `xml:"description"`
}

// fb2Description — блок description FB2: title-info (метаданные книги)
// и publish-info (издательские сведения: год, ISBN).
type fb2Description struct {
	TitleInfo   fb2TitleInfo   `xml:"title-info"`
	PublishInfo fb2PublishInfo `xml:"publish-info"`
}

// fb2TitleInfo — title-info: жанры, авторы, заголовок, аннотация,
// ключевые слова, дата, язык и серии книги.
type fb2TitleInfo struct {
	Genres     []string      `xml:"genre"`
	Authors    []fb2Author   `xml:"author"`
	BookTitle  string        `xml:"book-title"`
	Annotation []string      `xml:"annotation>p"`
	Keywords   string        `xml:"keywords"`
	Date       fb2Date       `xml:"date"`
	Language   string        `xml:"lang"`
	Sequences  []fb2Sequence `xml:"sequence"`
}

// fb2Author — автор книги (или создатель документа): ФИО по частям либо
// никнейм, когда частей нет.
type fb2Author struct {
	FirstName  string `xml:"first-name"`
	MiddleName string `xml:"middle-name"`
	LastName   string `xml:"last-name"`
	Nickname   string `xml:"nickname"`
}

// name склеивает отображаемое имя из непустых частей ФИО; если частей нет,
// возвращает никнейм. Порядок — «имя отчество фамилия» (как принято
// в библиотечных каталогах).
func (author fb2Author) name() string {
	parts := make([]string, 0, 3)
	for _, part := range []string{author.FirstName, author.MiddleName, author.LastName} {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if len(parts) != 0 {
		return strings.Join(parts, " ")
	}
	return strings.TrimSpace(author.Nickname)
}

// fb2Date — дата: текстовое содержимое и/или машиночитаемый атрибут value
// (YYYY-MM-DD), который приоритетнее свободного текста.
type fb2Date struct {
	Value          string `xml:",chardata"`
	ValueAttribute string `xml:"value,attr"`
}

func (date fb2Date) text() string {
	if strings.TrimSpace(date.ValueAttribute) != "" {
		return date.ValueAttribute
	}
	return date.Value
}

// fb2Sequence — серия (sequence): имя и номер в серии атрибутами.
type fb2Sequence struct {
	Name   string `xml:"name,attr"`
	Number string `xml:"number,attr"`
}

// fb2PublishInfo — publish-info: год издания и список ISBN (в документах
// встречается несколько isbn-элементов).
type fb2PublishInfo struct {
	Year string   `xml:"year"`
	ISBN []string `xml:"isbn"`
}

// ParseFB2 разбирает FB2-документ и извлекает метаданные импорта. Объявленная
// в заголовке файла кодировка (часто windows-1251 у старых документов)
// обрабатывается через CharsetReader, поэтому на вход достаточно сырого потока.
// Ошибка декодирования XML возвращается вызывающему — здесь не логгируется,
// чтобы не дублировать запись в scan issues.
func ParseFB2(reader io.Reader) (Metadata, error) {
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = charset.NewReaderLabel
	var document fb2Document
	if err := decoder.Decode(&document); err != nil {
		return Metadata{}, err
	}

	titleInfo := document.Description.TitleInfo
	result := Metadata{
		Title:    strings.TrimSpace(titleInfo.BookTitle),
		Language: strings.TrimSpace(titleInfo.Language),
		Genres:   append([]string(nil), titleInfo.Genres...),
		// normalizeAnnotation (общая с ParseFB2Details) склеивает абзацы
		// и урезает аннотацию до maxAnnotationLength.
		Annotation: normalizeAnnotation(titleInfo.Annotation),
		Keywords:   splitKeywordString(titleInfo.Keywords),
		Year:       parseYear(titleInfo.Date.text()),
	}

	for _, author := range titleInfo.Authors {
		result.Authors = append(result.Authors, author.name())
	}
	for _, isbn := range document.Description.PublishInfo.ISBN {
		if isbn = normalizeISBN(isbn); isbn != "" {
			result.ISBN = isbn
			break
		}
	}
	if result.Year == 0 {
		result.Year = parseYear(document.Description.PublishInfo.Year)
	}
	for _, sequence := range titleInfo.Sequences {
		if strings.TrimSpace(sequence.Name) != "" {
			result.SeriesName = sequence.Name
			result.SeriesNumber = sequence.Number
			break
		}
	}
	if result.Title == "" {
		// Не ошибка разбора: документ валиден, но без заголовка — caller
		// подставит fallback из имени файла, здесь только фиксируем факт.
		logger().Warn("FB2 document has no title")
	}

	result.normalize()
	return result, nil
}

// splitKeywordString разбивает строку ключевых слов по запятой и точке с
// запятой (в FB2 keywords — одной строкой через разделители).
func splitKeywordString(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';'
	})
	result := make([]string, 0, len(fields))
	for _, field := range fields {
		result = append(result, strings.TrimSpace(field))
	}
	return result
}

// parseYear извлекает год из свободной строки даты: берётся только первый
// 4-символьный префикс (YYYY), всё остальное игнорируется. Невалидный или
// отрицательный год — 0 (не задан).
func parseYear(value string) int {
	value = strings.TrimSpace(value)
	if len(value) >= 4 {
		value = value[:4]
	}
	year, err := strconv.Atoi(value)
	if err != nil || year < 0 {
		return 0
	}
	return year
}

// parseRating разбирает рейтинг из строки. Диапазон каталога — 1..10,
// значения вне его (в т.ч. 0 и мусор) трактуются как «рейтинг не задан».
func parseRating(value string) int {
	var rating int
	if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d", &rating); err != nil {
		return 0
	}
	if rating < 1 || rating > 10 {
		return 0
	}
	return rating
}

// normalizeISBN оставляет от нормализованного ISBN только значащие символы:
// цифры и X (контрольный символ ISBN-10 может быть «X»). Дефисы, пробелы
// и прочий мусор отбрасываются; пустой результат — «ISBN невалиден/отсутствует».
func normalizeISBN(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == 'X':
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
