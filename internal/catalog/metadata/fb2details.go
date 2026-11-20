package metadata

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// FB2Section — элемент оглавления body: заголовок секции и вложенные секции.
type FB2Section struct {
	Title    string       `json:"title"`
	Children []FB2Section `json:"children,omitempty"`
}

// FB2Stats — статистика текста документа (считается по текстовым узлам body).
type FB2Stats struct {
	Letters int     `json:"letters"`
	Words   int     `json:"words"`
	Pages   float64 `json:"pages"`
	Images  int     `json:"images"`
}

// FB2Details — расширенные сведения о документе FB2 для origin-информации:
// document-info (OCR), язык оригинала, оглавление и статистика текста.
type FB2Details struct {
	Language       string   `json:"language,omitempty"`
	SourceLanguage string   `json:"sourceLanguage,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	Annotation     string   `json:"annotation,omitempty"`

	DocAuthors []string `json:"docAuthors,omitempty"`
	Program    string   `json:"program,omitempty"`
	DocDate    string   `json:"docDate,omitempty"`
	DocID      string   `json:"docID,omitempty"`
	Version    string   `json:"version,omitempty"`

	Sections []FB2Section `json:"sections,omitempty"`
	Stats    FB2Stats     `json:"stats"`
}

// wordsPerPage — оценочная ёмкость страницы; совпадает с оценкой inpx-web
// (25,5 страницы для 6 374 слов → 6374/250 ≈ 25,5).
const wordsPerPage = 250

// maxAnnotationLength — предел аннотации в символах (аналогично
// maxDescriptionLength у EPUB): аннотации FB2 бывают очень длинными,
// для origin-информации достаточно первых 4000 символов.
const maxAnnotationLength = 4000

// ParseFB2Details разбирает FB2-документ целиком (аналогично ParseFB2,
// который оставляет только метаданные импорта) и собирает сведения
// для origin-информации: document-info, src-lang, оглавление и статистику.
func ParseFB2Details(reader io.Reader) (FB2Details, error) {
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = charset.NewReaderLabel

	var document struct {
		Description struct {
			TitleInfo struct {
				Genres     []string `xml:"genre"`
				Annotation []string `xml:"annotation>p"`
				Language   string   `xml:"lang"`
				SourceLang string   `xml:"src-lang"`
			} `xml:"title-info"`
			DocumentInfo struct {
				Authors []fb2Author `xml:"author"`
				Program string      `xml:"program-used"`
				Date    fb2Date     `xml:"date"`
				ID      string      `xml:"id"`
				Version string      `xml:"version"`
			} `xml:"document-info"`
		} `xml:"description"`
		Body []struct {
			Sections []fb2Section `xml:"section"`
		} `xml:"body"`
	}
	if err := decoder.Decode(&document); err != nil {
		return FB2Details{}, fmt.Errorf("parse FB2: %w", err)
	}

	result := FB2Details{
		Language:       strings.TrimSpace(document.Description.TitleInfo.Language),
		SourceLanguage: strings.TrimSpace(document.Description.TitleInfo.SourceLang),
		Genres:         append([]string(nil), document.Description.TitleInfo.Genres...),
		Annotation:     normalizeAnnotation(document.Description.TitleInfo.Annotation),
		Program:        strings.TrimSpace(document.Description.DocumentInfo.Program),
		DocDate:        strings.TrimSpace(document.Description.DocumentInfo.Date.text()),
		DocID:          strings.TrimSpace(document.Description.DocumentInfo.ID),
		Version:        strings.TrimSpace(document.Description.DocumentInfo.Version),
	}
	for _, author := range document.Description.DocumentInfo.Authors {
		if name := author.name(); name != "" {
			result.DocAuthors = append(result.DocAuthors, name)
		}
	}

	letters, words, images := 0, 0, 0
	for _, body := range document.Body {
		for _, section := range body.Sections {
			result.Sections = append(result.Sections, section.toOutline())
		}
		bodyLetters, bodyWords, bodyImages := sectionStats(body.Sections)
		letters += bodyLetters
		words += bodyWords
		images += bodyImages
	}
	result.Stats = FB2Stats{
		Letters: letters,
		Words:   words,
		Pages:   math.Round(float64(words)/wordsPerPage*10) / 10,
		Images:  images,
	}
	return result, nil
}

// fb2Section — секция body FB2: заголовок (абзацы title) и вложенные
// секции; оглавление строится рекурсивно по вложенности.
type fb2Section struct {
	Title      []string       `xml:"title>p"`
	Paragraphs []fb2Paragraph `xml:"p"`
	Sections   []fb2Section   `xml:"section"`
}

// fb2Paragraph — абзац: весь текст (включая inline-элементы) и число
// inline-изображений. encoding/xml не складывает фрагменты chardata в срез
// строк, поэтому разбор собственный.
type fb2Paragraph struct {
	text   string
	images int
}

// UnmarshalXML собирает текст абзаца из chardata-фрагментов и считает
// inline-элементы image. Картинка в FB2 — пустой элемент <image> со ссылкой
// l:href вида "#id", указывающей на <binary id="id"> в конце документа;
// здесь ссылка не разрешается, учитывается только сам факт изображения.
func (paragraph *fb2Paragraph) UnmarshalXML(decoder *xml.Decoder, _ xml.StartElement) error {
	var builder strings.Builder
	depth := 0
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch element := token.(type) {
		case xml.StartElement:
			depth++
			if element.Name.Local == "image" {
				paragraph.images++
			}
		case xml.EndElement:
			if depth == 0 {
				paragraph.text = builder.String()
				return nil
			}
			depth--
		case xml.CharData:
			builder.Write(element)
		}
	}
}

// content возвращает накопленный текст абзаца.
func (paragraph fb2Paragraph) content() string { return paragraph.text }

// toOutline превращает секцию в элемент оглавления: заголовок из абзацев
// title и рекурсивно вложенные дочерние секции.
func (section fb2Section) toOutline() FB2Section {
	outline := FB2Section{Title: strings.Join(section.Title, " ")}
	for _, child := range section.Sections {
		outline.Children = append(outline.Children, child.toOutline())
	}
	return outline
}

// sectionStats рекурсивно суммирует статистику текста по дереву секций:
// буквы (буквенно-цифровые runes), слова (поля, разделённые пробелами)
// и inline-изображения абзацев.
func sectionStats(sections []fb2Section) (letters, words, images int) {
	for _, section := range sections {
		for _, paragraph := range section.Paragraphs {
			text := paragraph.content()
			letters += countLetters(text)
			words += len(strings.Fields(text))
			images += paragraph.images
		}
		childLetters, childWords, childImages := sectionStats(section.Sections)
		letters += childLetters
		words += childWords
		images += childImages
	}
	return letters, words, images
}

// countLetters считает буквы (буквенно-цифровые runes) текста.
func countLetters(value string) int {
	count := 0
	for len(value) > 0 {
		r, size := utf8.DecodeRuneInString(value)
		value = value[size:]
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count++
		}
	}
	return count
}

// normalizeAnnotation объединяет абзацы аннотации title-info в одну строку
// и урезает её до maxAnnotationLength с многоточием.
func normalizeAnnotation(paragraphs []string) string {
	joined := strings.TrimSpace(strings.Join(paragraphs, "\n"))
	if len(joined) > maxAnnotationLength {
		joined = joined[:maxAnnotationLength] + "…"
	}
	return joined
}
