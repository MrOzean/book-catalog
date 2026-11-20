package covers

import (
	"archive/zip"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strings"

	"golang.org/x/net/html/charset"

	"bookcatalog/internal/catalog/metadata"
)

// ExtractFB2 извлекает встроенную обложку из FB2: <coverpage><image l:href="#id">
// указывает на <binary id="id"> с base64-данными. Парсинг потоковый, итоговый
// размер ограничен maxBytes.
func ExtractFB2(reader io.Reader, maxBytes int64) ([]byte, string, error) {
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = charset.NewReaderLabel

	var coverID string
	inCoverpage := false
	collecting := false
	contentType := "image/jpeg"
	var encoded strings.Builder

	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", fmt.Errorf("parse FB2: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			switch element.Name.Local {
			case "coverpage":
				inCoverpage = true
			case "image":
				if inCoverpage && coverID == "" {
					coverID = imageReference(element)
				}
			case "binary":
				if coverID != "" && !collecting && attributeValue(element.Attr, "id") == coverID {
					collecting = true
					if declared := attributeValue(element.Attr, "content-type"); declared != "" {
						contentType = declared
					}
				}
			}
		case xml.EndElement:
			switch element.Name.Local {
			case "coverpage":
				inCoverpage = false
			case "binary":
				if !collecting {
					continue
				}
				data, err := decodeBase64Image(encoded.String())
				if err != nil {
					return nil, "", err
				}
				if int64(len(data)) > maxBytes {
					return nil, "", fmt.Errorf("cover exceeds %d bytes", maxBytes)
				}
				return data, contentType, nil
			}
		case xml.CharData:
			if collecting {
				// base64-строка в XML разбита на текстовые узлы и
				// содержит пробельное форматирование — убираем его.
				encoded.WriteString(strings.Join(strings.Fields(string(element)), ""))
				// Проверка на вылет раньше декодирования: в base64 один
				// байт данных занимает ~4/3 символа, поэтому граница в 2
				// раза выше лимита итоговых байт.
				if int64(encoded.Len()) > maxBytes*2 {
					return nil, "", fmt.Errorf("cover exceeds %d bytes", maxBytes)
				}
			}
		}
	}
	return nil, "", ErrNotFound
}

// imageReference возвращает id картинки из <image l:href="#id"> (namespace
// FictionBook l:href или обычный href).
func imageReference(element xml.StartElement) string {
	for _, attr := range element.Attr {
		if attr.Name.Local != "href" {
			continue
		}
		if value := strings.TrimSpace(attr.Value); strings.HasPrefix(value, "#") {
			return strings.TrimPrefix(value, "#")
		}
	}
	return ""
}

// attributeValue возвращает значение XML-атрибута по локальному имени.
func attributeValue(attributes []xml.Attr, name string) string {
	for _, attr := range attributes {
		if attr.Name.Local == name {
			return strings.TrimSpace(attr.Value)
		}
	}
	return ""
}

// decodeBase64Image декодирует base64-данные обложки. Некоторые FB2
// кодируют без паддинга, поэтому при неудаче пробуем RawStdEncoding.
func decodeBase64Image(encoded string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		// Некоторые FB2 кодируют без паддинга.
		data, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("decode cover image: %w", err)
	}
	return data, nil
}

// ExtractEPUB извлекает обложку из EPUB-архива: ищет cover в OPF-манифесте
// (EPUB3 properties="cover-image", EPUB2 meta name="cover").
func ExtractEPUB(archive *zip.Reader, maxBytes int64) ([]byte, string, error) {
	containerFile, err := openEPUBFile(archive, "META-INF/container.xml")
	if err != nil {
		return nil, "", err
	}
	var container struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	containerDecoder := xml.NewDecoder(containerFile)
	containerDecoder.CharsetReader = charset.NewReaderLabel
	if err := containerDecoder.Decode(&container); err != nil {
		_ = containerFile.Close()
		return nil, "", fmt.Errorf("parse EPUB container: %w", err)
	}
	_ = containerFile.Close()
	if len(container.Rootfiles) == 0 || strings.TrimSpace(container.Rootfiles[0].FullPath) == "" {
		return nil, "", fmt.Errorf("EPUB container has no rootfile")
	}

	opfPath := strings.TrimPrefix(container.Rootfiles[0].FullPath, "/")
	opfFile, err := openEPUBFile(archive, opfPath)
	if err != nil {
		return nil, "", err
	}
	var packageDocument struct {
		Metadata struct {
			Meta []struct {
				Name    string `xml:"name,attr"`
				Content string `xml:"content,attr"`
			} `xml:"meta"`
		} `xml:"metadata"`
		Manifest []struct {
			ID         string `xml:"id,attr"`
			Href       string `xml:"href,attr"`
			MediaType  string `xml:"media-type,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"manifest>item"`
	}
	opfDecoder := xml.NewDecoder(opfFile)
	opfDecoder.CharsetReader = charset.NewReaderLabel
	if err := opfDecoder.Decode(&packageDocument); err != nil {
		_ = opfFile.Close()
		return nil, "", fmt.Errorf("parse EPUB package: %w", err)
	}
	_ = opfFile.Close()

	coverMetaID := ""
	for _, meta := range packageDocument.Metadata.Meta {
		if strings.EqualFold(strings.TrimSpace(meta.Name), "cover") {
			coverMetaID = strings.TrimSpace(meta.Content)
			break
		}
	}

	var coverHref, coverMediaType string
	for _, item := range packageDocument.Manifest {
		properties := strings.Fields(item.Properties)
		isCoverImage := false
		for _, property := range properties {
			if property == "cover-image" {
				isCoverImage = true
			}
		}
		if !isCoverImage {
			switch item.ID {
			case coverMetaID, "cover-image", "cover":
				isCoverImage = true
			}
		}
		if isCoverImage && coverHref == "" {
			coverHref = item.Href
			coverMediaType = item.MediaType
		}
	}
	if coverHref == "" {
		return nil, "", ErrNotFound
	}

	resolved := metadata.ResolveEPUBPath(opfPath, coverHref)
	if resolved == "" {
		return nil, "", fmt.Errorf("unsafe cover path %q", coverHref)
	}
	coverFile, err := openEPUBFile(archive, resolved)
	if err != nil {
		return nil, "", err
	}
	defer coverFile.Close()
	// maxBytes+1: читаем на байт больше лимита, чтобы отличить «ровно
	// лимит» от превышения.
	data, err := io.ReadAll(io.LimitReader(coverFile, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read EPUB cover: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("cover exceeds %d bytes", maxBytes)
	}
	contentType := coverMediaType
	if contentType == "" {
		contentType = contentTypeByExtension(path.Ext(resolved))
	}
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return data, contentType, nil
}

// openEPUBFile открывает запись zip-архива EPUB по точному имени.
func openEPUBFile(archive *zip.Reader, name string) (io.ReadCloser, error) {
	for _, file := range archive.File {
		if file.Name == name {
			reader, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("open %q in EPUB: %w", name, err)
			}
			return reader, nil
		}
	}
	return nil, fmt.Errorf("%q not found in EPUB", name)
}

// contentTypesByExtension сопоставляет расширение файла обложки и MIME-тип.
var contentTypesByExtension = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// contentTypeByExtension возвращает MIME-тип по расширению (в нижнем
// регистре) или пустую строку, если расширение неизвестно.
func contentTypeByExtension(extension string) string {
	return contentTypesByExtension[strings.ToLower(extension)]
}
