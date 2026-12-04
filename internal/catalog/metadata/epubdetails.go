package metadata

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html/charset"
)

// EPUBDetails — сведения о документе EPUB для origin-информации: полные
// метаданные OPF (включая описание и издателя) и статистика контейнера.
type EPUBDetails struct {
	Title        string   `json:"title,omitempty"`
	Creators     []string `json:"creators,omitempty"`
	Publisher    string   `json:"publisher,omitempty"`
	Date         string   `json:"date,omitempty"`
	Language     string   `json:"language,omitempty"`
	Identifiers  []string `json:"identifiers,omitempty"`
	Subjects     []string `json:"subjects,omitempty"`
	Description  string   `json:"description,omitempty"`
	Cover        string   `json:"cover,omitempty"`
	SpineItems   int      `json:"spineItems"`
	ManifestSize int      `json:"manifestSize"`
	Files        int      `json:"files"`
	TotalSize    int64    `json:"totalSize"`
}

// maxDescriptionLength — предел аннотации/описания в символах: описания
// OPF бывают огромными (целые главы), для origin-информации достаточно
// первых 4000 символов.
const maxDescriptionLength = 4000

// ParseEPUBDetails разбирает EPUB-контейнер (zip) и собирает сведения
// документа: метаданные OPF, обложку (manifest/EPUB3), статистику файлов.
func ParseEPUBDetails(readerAt io.ReaderAt, size int64) (EPUBDetails, error) {
	archive, err := zip.NewReader(readerAt, size)
	if err != nil {
		return EPUBDetails{}, fmt.Errorf("open EPUB archive: %w", err)
	}

	details := EPUBDetails{Files: len(archive.File)}
	for _, file := range archive.File {
		details.TotalSize += int64(file.UncompressedSize64)
	}

	containerFile, err := openZIPFile(archive, "META-INF/container.xml")
	if err != nil {
		return EPUBDetails{}, err
	}
	var container epubContainer
	containerDecoder := xml.NewDecoder(containerFile)
	containerDecoder.CharsetReader = charset.NewReaderLabel
	if err := containerDecoder.Decode(&container); err != nil {
		_ = containerFile.Close()
		return EPUBDetails{}, fmt.Errorf("parse EPUB container: %w", err)
	}
	_ = containerFile.Close()
	if len(container.Rootfiles) == 0 || strings.TrimSpace(container.Rootfiles[0].FullPath) == "" {
		return EPUBDetails{}, fmt.Errorf("EPUB container has no rootfile")
	}

	opfPath := UnescapeEPUBPath(strings.TrimPrefix(container.Rootfiles[0].FullPath, "/"))
	opfFile, err := openZIPFile(archive, opfPath)
	if err != nil {
		return EPUBDetails{}, err
	}
	var packageDocument struct {
		Metadata struct {
			opfMetadata
			Publisher []string `xml:"publisher"`
			Dates     []string `xml:"date"`
		} `xml:"metadata"`
		Manifest []struct {
			ID         string `xml:"id,attr"`
			Href       string `xml:"href,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"manifest>item"`
		Spine []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	opfDecoder := xml.NewDecoder(opfFile)
	opfDecoder.CharsetReader = charset.NewReaderLabel
	if err := opfDecoder.Decode(&packageDocument); err != nil {
		_ = opfFile.Close()
		return EPUBDetails{}, fmt.Errorf("parse EPUB package: %w", err)
	}
	_ = opfFile.Close()

	metadata := packageDocument.Metadata
	details.Title = firstNonEmpty(metadata.Titles...)
	details.Language = firstNonEmpty(metadata.Languages...)
	details.Creators = append([]string(nil), metadata.Creators...)
	details.Subjects = append([]string(nil), metadata.Subjects...)
	details.Description = normalizeDescription(metadata.Description)
	details.Publisher = firstNonEmpty(metadata.Publisher...)
	details.Date = firstNonEmpty(metadata.Dates...)
	for _, identifier := range metadata.Identifiers {
		if value := strings.TrimSpace(identifier.Value); value != "" {
			details.Identifiers = append(details.Identifiers, value)
		}
	}
	details.SpineItems = len(packageDocument.Spine)
	details.ManifestSize = len(packageDocument.Manifest)

	coverMetaID := ""
	for _, meta := range metadata.Meta {
		if strings.EqualFold(strings.TrimSpace(meta.Name), "cover") {
			coverMetaID = strings.TrimSpace(meta.Content)
		}
	}
	coverResolved := false
	for _, item := range packageDocument.Manifest {
		for _, property := range strings.Fields(item.Properties) {
			if property == "cover-image" && details.Cover == "" {
				details.Cover = ResolveEPUBPath(opfPath, item.Href)
				coverResolved = true
			}
		}
		if item.ID == coverMetaID && details.Cover == "" {
			details.Cover = ResolveEPUBPath(opfPath, item.Href)
			coverResolved = true
		}
	}
	if coverMetaID != "" && !coverResolved {
		// EPUB2-ссылка name="cover" указывает на id, которого нет
		// в манифесте — обложка теряется, документ остаётся читаемым.
		logger().Warn("EPUB cover reference not found in manifest", "cover_id", coverMetaID)
	}
	return details, nil
}

// normalizeDescription переводит сырой dc:description OPF в простой текст
// (разметка вычищается htmlToText) и урезает его до разумного объёма.
func normalizeDescription(values []opfDescription) string {
	joined := htmlToText(joinDescriptions(values))
	if len(joined) > maxDescriptionLength {
		joined = joined[:maxDescriptionLength] + "…"
	}
	return joined
}

// UnescapeEPUBPath декодирует URL-encoded путь записи EPUB: href'ы
// манифеста и full-path container.xml — URI, где пробелы и не-ASCII
// экранированы (%20, %5B, кириллица в UTF-8-%XX), а имена записей в zip
// хранятся уже декодированными. Невалидный escape оставляем как есть.
func UnescapeEPUBPath(value string) string {
	unescaped, err := url.PathUnescape(value)
	if err != nil {
		return value
	}
	return unescaped
}

// ResolveEPUBPath приводит href манифеста EPUB к пути записи в архиве.
// Href с ведущим "/" отсчитывается от корня контейнера (по спецификации
// EPUB), остальные — от директории OPF-файла; выход за пределы контейнера
// отклоняется пустой строкой. URL-encoding href'а снимается до нормализации.
func ResolveEPUBPath(opfPath, href string) string {
	href = UnescapeEPUBPath(strings.TrimSpace(href))
	if href == "" {
		return ""
	}
	const separator = "/"
	var resolved string
	if strings.HasPrefix(href, "/") {
		resolved = cleanEPUBPath(strings.TrimPrefix(href, "/"))
	} else {
		resolved = cleanEPUBPath(dirName(opfPath) + separator + href)
	}
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, ".."+separator) {
		return ""
	}
	return resolved
}

// dirName возвращает директорию пути внутри контейнера EPUB (по "/");
// для файла в корне — пустую строку.
func dirName(path string) string {
	if index := strings.LastIndex(path, "/"); index >= 0 {
		return path[:index]
	}
	return ""
}

// cleanEPUBPath нормализует путь внутри контейнера EPUB: убирает пустые
// и "." компоненты, разворачивает "..". Выход за пределы контейнера
// сигнализируется возвратом ".." — вызывающий код отклоняет такой путь.
func cleanEPUBPath(path string) string {
	parts := strings.Split(path, "/")
	stack := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "", ".":
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			} else {
				return ".."
			}
		default:
			stack = append(stack, part)
		}
	}
	return strings.Join(stack, "/")
}
