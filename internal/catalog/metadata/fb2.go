package metadata

import (
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"
)

type fb2Document struct {
	Description fb2Description `xml:"description"`
}

type fb2Description struct {
	TitleInfo   fb2TitleInfo   `xml:"title-info"`
	PublishInfo fb2PublishInfo `xml:"publish-info"`
}

type fb2TitleInfo struct {
	Genres    []string      `xml:"genre"`
	Authors   []fb2Author   `xml:"author"`
	BookTitle string        `xml:"book-title"`
	Keywords  string        `xml:"keywords"`
	Date      fb2Date       `xml:"date"`
	Language  string        `xml:"lang"`
	Sequences []fb2Sequence `xml:"sequence"`
}

type fb2Author struct {
	FirstName  string `xml:"first-name"`
	MiddleName string `xml:"middle-name"`
	LastName   string `xml:"last-name"`
	Nickname   string `xml:"nickname"`
}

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

type fb2Sequence struct {
	Name   string `xml:"name,attr"`
	Number string `xml:"number,attr"`
}

type fb2PublishInfo struct {
	Year string   `xml:"year"`
	ISBN []string `xml:"isbn"`
}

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
		Keywords: splitKeywordString(titleInfo.Keywords),
		Year:     parseYear(titleInfo.Date.text()),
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

	result.normalize()
	return result, nil
}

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
