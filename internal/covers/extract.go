package covers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"

	"bookcatalog/internal/catalog/metadata"
	"bookcatalog/internal/imgconvert"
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
				// Обложка обязана быть изображением: некоторые коллекции
				// кладут в coverpage ссылки на XHTML-страницы, declared
				// content-type при этом врёт (image/jpeg).
				data, contentType, ok := normalizeCoverData(data)
				if !ok {
					return nil, "", ErrNotFound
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

// epubManifestItem — один элемент манифеста OPF (href относительно
// директории OPF, как и положено по спецификации).
type epubManifestItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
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

	opfPath := metadata.UnescapeEPUBPath(strings.TrimPrefix(container.Rootfiles[0].FullPath, "/"))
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
		Manifest []epubManifestItem `xml:"manifest>item"`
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

	var candidates []epubManifestItem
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
		if isCoverImage {
			candidates = append(candidates, item)
		}
	}
	// Документы без декларации обложки: внешние обложки коллекций
	//  добавляются в манифест записями «~cov0001.jpg».
	candidates = append(candidates, traumCoverCandidates(packageDocument.Manifest)...)

	var lastErr error
	for _, candidate := range candidates {
		cover, contentType, err := extractEPUBCoverCandidate(archive, opfPath, candidate, maxBytes)
		if err != nil {
			lastErr = err
			continue
		}
		return cover, contentType, nil
	}
	// Ни один кандидат не дал изображения (записи нет, содержимое — не
	// картинка): для вызывающего кода это «обложки нет» → 204, а не ошибка.
	// Диагностика последнего промаха — на Debug.
	if lastErr != nil {
		logger().Debug("no valid EPUB cover candidate", "error", lastErr)
	}
	return nil, "", ErrNotFound
}

// extractEPUBCoverCandidate извлекает одного кандидата в обложку. Запись,
// не являющаяся изображением (неокторые коллекции объявляют обложками XHTML-страницы
// ~cov*.htm), отбрасывается, и вызывающий код пробует следующего кандидата.
func extractEPUBCoverCandidate(
	archive *zip.Reader,
	opfPath string,
	candidate epubManifestItem,
	maxBytes int64,
) ([]byte, string, error) {
	resolved := metadata.ResolveEPUBPath(opfPath, candidate.Href)
	if resolved == "" {
		return nil, "", fmt.Errorf("unsafe cover path %q", candidate.Href)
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
	data, contentType, ok := normalizeCoverData(data)
	if !ok {
		return nil, "", fmt.Errorf("cover %q is not an image", resolved)
	}
	return data, contentType, nil
}

// traumCoverCandidates собирает кандидатов в обложку по конвенции FBTools:
// коллекции (Traum) добавляют внешние обложки в манифест записями вида
// «~cov0001.jpg» без всякой декларации cover. Лицевая обложка — изображение
// с наименьшим номером суффикса, поэтому кандидаты отсортированы по номеру;
// записи ~cov*.htm (обложечные страницы) тоже включены — вызывающий код
// отбросит их по magic bytes, если до них дойдёт очередь.
func traumCoverCandidates(manifest []epubManifestItem) []epubManifestItem {
	type numbered struct {
		item   epubManifestItem
		number int
	}
	var found []numbered
	for _, item := range manifest {
		name := path.Base(item.Href)
		if !strings.HasPrefix(name, "~cov") {
			continue
		}
		digits := strings.TrimSuffix(strings.TrimPrefix(name, "~cov"), path.Ext(name))
		number, err := strconv.Atoi(digits)
		if err != nil {
			continue
		}
		found = append(found, numbered{item: item, number: number})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].number < found[j].number })
	candidates := make([]epubManifestItem, 0, len(found))
	for _, entry := range found {
		candidates = append(candidates, entry.item)
	}
	return candidates
}

// coverMimeByMagic определяет MIME-тип обложки по magic bytes. Реальные
// коллекции подкидывают сюда сюрпризы: зеркала пережимают jpeg в JPEG XL
// (с сохранением расширения .jpg), Traum объявляет обложкой XHTML-страницы
// (~cov*.htm), поэтому declared content-type и расширению доверять нельзя.
// ok=false — содержимое не является изображением (XHTML, текст, битые данные).
func coverMimeByMagic(data []byte) (mime string, ok bool) {
	trimmed := bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	switch {
	case len(trimmed) >= 3 && trimmed[0] == 0xff && trimmed[1] == 0xd8 && trimmed[2] == 0xff:
		return "image/jpeg", true
	case len(trimmed) >= 4 && trimmed[0] == 0x89 && trimmed[1] == 0x50 && trimmed[2] == 0x4e && trimmed[3] == 0x47:
		return "image/png", true
	case len(trimmed) >= 4 && string(trimmed[:4]) == "GIF8":
		return "image/gif", true
	case len(trimmed) >= 12 && string(trimmed[:4]) == "RIFF" && string(trimmed[8:12]) == "WEBP":
		return "image/webp", true
	case len(trimmed) >= 2 && trimmed[0] == 0xff && trimmed[1] == 0x0a:
		// JPEG XL (ISO/IEC 18181): зеркала коллекций пережимают в него
		// иллюстрации. Декодируется не всеми браузерами (Chrome/FF — нет),
		// поэтому транскодируется в JPEG (см. normalizeCoverData).
		return "image/jxl", true
	case hasSVGRoot(trimmed):
		return "image/svg+xml", true
	default:
		// AVIF/HEIC — ISO-BMFF-контейнеры: байты 4–7 «ftyp», бренд 8–11.
		// Транскодинга не требуют: AVIF жуют все свежие браузеры,
		// HEIC — Safari; отдаём с честным MIME.
		if mime, ok := bmffImageType(trimmed); ok {
			return mime, true
		}
	}
	if detected := http.DetectContentType(data); strings.HasPrefix(detected, "image/") {
		return detected, true
	}
	return "", false
}

// hasSVGRoot проверяет, что документ — SVG (корневой <svg>): XHTML-страницы
// обложек (Traum) тега <svg> в корне не имеют, даже с объявленным
// xmlns:svg в разметке.
func hasSVGRoot(data []byte) bool {
	prefix := data
	if len(prefix) > 512 {
		prefix = prefix[:512]
	}
	lower := bytes.ToLower(prefix)
	return bytes.Contains(lower, []byte("<svg")) && !bytes.Contains(lower, []byte("<html"))
}

// bmffImageType определяет тип изображения в ISO-BMFF-контейнере (AVIF,
// HEIC) по бренду ftyp. ok=false — не AVIF/HEIC (видео, MP4 и т.п.).
func bmffImageType(data []byte) (mime string, ok bool) {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return "", false
	}
	switch string(data[8:12]) {
	case "avif", "avis":
		return "image/avif", true
	case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		return "image/heic", true
	}
	return "", false
}

// normalizeCoverData sniff'ит содержимое обложки, определяет честный
// MIME-тип и транскодирует JPEG XL в JPEG. ok=false — содержимое не
// изображение или JXL не декодировался.
func normalizeCoverData(data []byte) ([]byte, string, bool) {
	contentType, ok := coverMimeByMagic(data)
	if !ok {
		return nil, "", false
	}
	// JPEG XL и HEIC декодируют не все браузеры (HEIC — в основном Safari):
	// транскодируем в JPEG, остальные форматы проходят как есть.
	if contentType == "image/jxl" || contentType == "image/heic" {
		converted, err := imgconvert.TranscodeToJPEG(data)
		if err != nil {
			return nil, "", false
		}
		return converted, "image/jpeg", true
	}
	return data, contentType, true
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
