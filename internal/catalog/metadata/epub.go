package metadata

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html/charset"
)

const containerPath = "META-INF/container.xml"

type epubContainer struct {
	Rootfiles []epubRootfile `xml:"rootfiles>rootfile"`
}

type epubRootfile struct {
	FullPath string `xml:"full-path,attr"`
}

type opfPackage struct {
	Metadata opfMetadata `xml:"metadata"`
}

type opfMetadata struct {
	Titles       []string        `xml:"title"`
	Creators     []string        `xml:"creator"`
	Contributors []string        `xml:"contributor"`
	Subjects     []string        `xml:"subject"`
	Description  []string        `xml:"description"`
	Identifiers  []opfIdentifier `xml:"identifier"`
	Dates        []string        `xml:"date"`
	Languages    []string        `xml:"language"`
	Meta         []opfMeta       `xml:"meta"`
}

type opfIdentifier struct {
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Property string `xml:"property,attr"`
	Content  string `xml:"content,attr"`
}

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
			continue
		}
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
