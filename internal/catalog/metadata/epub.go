package metadata

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html/charset"
)

// containerPath — фиксированное расположение container.xml внутри EPUB
// (zip-архива): по спецификации OCF контейнер всегда лежит по этому пути.
const containerPath = "META-INF/container.xml"

// epubContainer — root-элемент META-INF/container.xml (OCF): список
// rootfile, указывающих на OPF-пакет(ы) публикации.
type epubContainer struct {
	Rootfiles []epubRootfile `xml:"rootfiles>rootfile"`
}

// epubRootfile — элемент rootfile: атрибут full-path задаёт путь к OPF
// внутри архива.
type epubRootfile struct {
	FullPath string `xml:"full-path,attr"`
}

// opfPackage — корень OPF-документа (package); парсеру нужен только
// блок metadata (Dublin Core + meta).
type opfPackage struct {
	Metadata opfMetadata `xml:"metadata"`
}

// opfMetadata — блок metadata OPF. Элементы Dublin Core (title, creator,
// subject, language, date, identifier, description) живут в XML- namespace
// dc:, но encoding/xml сопоставляет их по локальному имени — в тегах
// префикс не нужен.
type opfMetadata struct {
	Titles       []string         `xml:"title"`
	Creators     []string         `xml:"creator"`
	Contributors []string         `xml:"contributor"`
	Subjects     []string         `xml:"subject"`
	Description  []opfDescription `xml:"description"`
	Identifiers  []opfIdentifier  `xml:"identifier"`
	Dates        []string         `xml:"date"`
	Languages    []string         `xml:"language"`
	Meta         []opfMeta        `xml:"meta"`
}

// opfDescription — dc:description. Содержимое нередко размечено XHTML
// (<p>, <b>, <br>), а строковое поле encoding/xml собирает только прямой
// chardata и теряет вложенную разметку — поэтому содержимое захватывается
// сырым XML (innerxml), а простой текст из него извлекает htmlToText.
type opfDescription struct {
	Inner string `xml:",innerxml"`
}

// joinDescriptions склеивает сырые dc:description OPF в одну строку.
func joinDescriptions(values []opfDescription) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, value.Inner)
	}
	return strings.Join(parts, "\n")
}

// opfIdentifier — идентификатор Dublin Core: атрибут scheme (ISBN, UUID и т.п.)
// и значение.
type opfIdentifier struct {
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}

// opfMeta — элемент meta OPF: либо устаревшие атрибуты name/content
// (calibre:series и др.), либо EPUB3 property/content.
type opfMeta struct {
	Name     string `xml:"name,attr"`
	Property string `xml:"property,attr"`
	Content  string `xml:"content,attr"`
}

// ParseEPUB разбирает EPUB-контейнер (zip) и извлекает метаданные импорта:
// заголовок, авторов, язык, жанры, год, ISBN, серию и ключевые слова из OPF.
// Ошибки открытия архива и разбора XML возвращаются вызывающему и здесь не
// логгируются (caller превращает их в scan issue). Нестандартные кодировки
// OPF обрабатываются через CharsetReader.
func ParseEPUB(reader io.ReaderAt, size int64) (Metadata, error) {
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return Metadata{}, fmt.Errorf("open EPUB archive: %w", err)
	}

	containerFile, err := openZIPFile(archive, containerPath)
	if err != nil {
		return Metadata{}, err
	}
	defer containerFile.Close()

	var container epubContainer
	containerDecoder := xml.NewDecoder(containerFile)
	containerDecoder.CharsetReader = charset.NewReaderLabel
	if err := containerDecoder.Decode(&container); err != nil {
		return Metadata{}, fmt.Errorf("parse EPUB container: %w", err)
	}
	if len(container.Rootfiles) == 0 || strings.TrimSpace(container.Rootfiles[0].FullPath) == "" {
		return Metadata{}, fmt.Errorf("EPUB container has no rootfile")
	}

	opfPath := strings.TrimPrefix(container.Rootfiles[0].FullPath, "/")
	opfFile, err := openZIPFile(archive, opfPath)
	if err != nil {
		return Metadata{}, err
	}
	defer opfFile.Close()

	var document opfPackage
	opfDecoder := xml.NewDecoder(opfFile)
	opfDecoder.CharsetReader = charset.NewReaderLabel
	if err := opfDecoder.Decode(&document); err != nil {
		return Metadata{}, fmt.Errorf("parse EPUB package document %q: %w", opfPath, err)
	}
	metadata := document.Metadata

	result := Metadata{
		Title:    firstNonEmpty(metadata.Titles...),
		Language: firstNonEmpty(metadata.Languages...),
		Genres:   append([]string(nil), metadata.Subjects...),
		Authors:  append([]string(nil), metadata.Creators...),
		// Описание OPF бывает с HTML-разметкой — в аннотацию каталога
		// идёт plain text; normalizeAnnotation (общая с FB2) урезает
		// результат до maxAnnotationLength.
		Annotation: normalizeAnnotation([]string{htmlToText(joinDescriptions(metadata.Description))}),
	}
	if result.Title == "" {
		// Документ без обязательного dc:title валиден формально редко,
		// но встречается; caller подставит fallback из имени файла.
		logger().Warn("EPUB has no title")
	}
	for _, date := range metadata.Dates {
		if year := parseYear(date); year != 0 {
			result.Year = year
			break
		}
	}
	for _, identifier := range metadata.Identifiers {
		scheme := strings.ToLower(strings.TrimSpace(identifier.Scheme))
		value := normalizeISBN(identifier.Value)
		if value == "" {
			// Идентификатор без значащих символов (мусорный ISBN) —
			// пропускаем, но фиксируем, т.к. это признак порчи метаданных.
			logger().Warn("EPUB identifier normalized to empty value", "scheme", scheme)
			continue
		}
		// 10 — минимальная длина ISBN-10; идентификаторы короче
		// (UUID, короткие коды) в ISBN не принимаем.
		if scheme == "isbn" || result.ISBN == "" && len(value) >= 10 {
			result.ISBN = value
		}
	}

	for _, meta := range metadata.Meta {
		name := strings.ToLower(strings.TrimSpace(meta.Name))
		property := strings.ToLower(strings.TrimSpace(meta.Property))
		content := strings.TrimSpace(meta.Content)
		switch {
		case name == "calibre:series" || name == "series" || property == "belongs-to-collection":
			if result.SeriesName == "" {
				result.SeriesName = content
			}
		case name == "calibre:series_index" || name == "series_index" || strings.HasSuffix(property, "collection-type"):
			if result.SeriesNumber == "" && !strings.Contains(content, "series") {
				result.SeriesNumber = content
			}
		case name == "calibre:keywords" || name == "keywords":
			result.Keywords = append(result.Keywords, splitKeywordString(content)...)
		case name == "calibre:rating" || name == "rating":
			if rating := parseRating(content); rating != 0 {
				result.Rating = rating
			}
		}
	}

	result.normalize()
	return result, nil
}

// openZIPFile находит запись zip-архива по точному пути и открывает её.
// EPUB-требование к регистру путей строгое, поэтому сравнение без
// нормализации.
func openZIPFile(archive *zip.Reader, path string) (io.ReadCloser, error) {
	for _, file := range archive.File {
		if file.Name == path {
			reader, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("open %q in EPUB: %w", path, err)
			}
			return reader, nil
		}
	}
	return nil, fmt.Errorf("%q not found in EPUB", path)
}
