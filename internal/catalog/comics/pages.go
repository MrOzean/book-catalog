package comics

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"sort"
	"strings"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// Лимиты индексации комикс-архивов (защита от decompression bombs,
// чрезмерного числа записей и гигантских растров).
const (
	DefaultMaxEntries        = 10000
	DefaultMaxPages          = 5000
	DefaultMaxPageBytes      = 128 << 20 // 128 МБ на распакованную страницу
	DefaultMaxTotalPageBytes = 4 << 30   // 4 ГБ суммарного распакованного объёма
	DefaultMaxImagePixels    = 100000000 // 100 мегапикселей на страницу
	// maxImageHeaderBytes — быстрый заголовок: PNG/WebP/BMP/AVIF и типичный
	// JPEG (SOF до EXIF-миниатюр) читаются за один сетевой запрос.
	maxImageHeaderBytes = 16 << 10
	// maxImageHeaderExtendedBytes — запасной лимит для JPEG с крупным
	// EXIF/ICC-профилем, из-за которого маркер SOF лежит дальше 16 КБ.
	maxImageHeaderExtendedBytes = 256 << 10
)

// ErrArchiveLimitExceeded — архив превысил один из лимитов безопасности.
var ErrArchiveLimitExceeded = errors.New("comic archive limit exceeded")

// Limits — ограничения на структуру архива и размеры изображений.
type Limits struct {
	MaxEntries        int
	MaxPages          int
	MaxPageBytes      int64
	MaxTotalPageBytes int64
	MaxImagePixels    int64
}

// DefaultLimits возвращает лимиты по умолчанию.
func DefaultLimits() Limits {
	return Limits{
		MaxEntries:        DefaultMaxEntries,
		MaxPages:          DefaultMaxPages,
		MaxPageBytes:      DefaultMaxPageBytes,
		MaxTotalPageBytes: DefaultMaxTotalPageBytes,
		MaxImagePixels:    DefaultMaxImagePixels,
	}
}

func (l Limits) withDefaults() Limits {
	defaults := DefaultLimits()
	if l.MaxEntries <= 0 {
		l.MaxEntries = defaults.MaxEntries
	}
	if l.MaxPages <= 0 {
		l.MaxPages = defaults.MaxPages
	}
	if l.MaxPageBytes <= 0 {
		l.MaxPageBytes = defaults.MaxPageBytes
	}
	if l.MaxTotalPageBytes <= 0 {
		l.MaxTotalPageBytes = defaults.MaxTotalPageBytes
	}
	if l.MaxImagePixels <= 0 {
		l.MaxImagePixels = defaults.MaxImagePixels
	}
	return l
}

// PageIndex — результат однопроходной индексации архива: упорядоченные
// страницы, найденный ComicInfo.xml и некритичные предупреждения.
type PageIndex struct {
	Pages           []catalog.ComicPage
	ComicInfo       *ComicInfo
	ComicInfoEntry  string
	TotalImageCount int
	Warnings        []string
	// NonImageEntries — имена записей, которые не распознаны как страницы
	// (PDF, видео, неизвестные форматы изображений). Нужны диагностике
	// no_pages: без них непонятно, пуст архив или в нём лежит, например,
	// документ вместо сканов. Ограничен первыми few записями.
	NonImageEntries []string
}

// maxNonImageEntries — сколько не-страничных записей запоминаем для
// диагностики no_pages, чтобы сообщение не разрасталось на архивах-мусорках.
const maxNonImageEntries = 5

// IndexArchive однопроходно обходит записи архива (через WalkEntries, что
// важно для потоковых RAR и solid 7z), отбирает изображения по сигнатурам,
// читает их размеры и сортирует естественным образом.
func IndexArchive(archive archives.Archive, limits Limits) (*PageIndex, error) {
	limits = limits.withDefaults()
	result := &PageIndex{
		Pages: make([]catalog.ComicPage, 0, 64),
	}

	var totalBytes int64
	entries := archive.Entries()
	if len(entries) > limits.MaxEntries {
		return nil, fmt.Errorf("%w: entries %d > %d", ErrArchiveLimitExceeded, len(entries), limits.MaxEntries)
	}

	err := archive.WalkEntries(func(entry archives.Entry, reader io.Reader) error {
		if entry.IsDir {
			return nil
		}
		name := path.Clean(strings.ReplaceAll(entry.Name, "\\", "/"))
		if isSystemEntry(name) {
			return nil
		}
		if strings.EqualFold(name, "ComicInfo.xml") {
			data, err := io.ReadAll(io.LimitReader(reader, MaxComicInfoBytes+1))
			if err != nil {
				result.Warnings = append(result.Warnings, "read ComicInfo.xml: "+err.Error())
				return nil
			}
			if len(data) > MaxComicInfoBytes {
				result.Warnings = append(result.Warnings, ErrComicInfoTooLarge.Error())
				return nil
			}
			info, err := ParseComicInfo(bytes.NewReader(data))
			if err != nil {
				result.Warnings = append(result.Warnings, "parse ComicInfo.xml: "+err.Error())
				return nil
			}
			result.ComicInfo = info
			result.ComicInfoEntry = name
			return nil
		}

		if entry.Size > limits.MaxPageBytes {
			return fmt.Errorf("%w: page %q size %d > %d", ErrArchiveLimitExceeded, name, entry.Size, limits.MaxPageBytes)
		}
		if isNonImageExtension(name) {
			// Не открываем поток текстовых/служебных записей: на сетевых
			// библиотеках каждое чтение — лишний round-trip, а страницами
			// .txt/.nfo/.xml всё равно не являются.
			return nil
		}
		header, err := io.ReadAll(io.LimitReader(reader, maxImageHeaderBytes))
		if err != nil {
			return fmt.Errorf("read page header %q: %w", name, err)
		}
		width, height, format, ok, truncatedJPEG := sniffImage(header)
		if truncatedJPEG && int64(len(header)) >= maxImageHeaderBytes {
			// Маркер SOF JPEG за крупным EXIF/ICC: дочитываем хвост
			// заголовка только для этого редкого случая, а не для всех страниц.
			extra, err := io.ReadAll(io.LimitReader(reader, maxImageHeaderExtendedBytes-int64(len(header))))
			if err != nil {
				return fmt.Errorf("read extended page header %q: %w", name, err)
			}
			header = append(header, extra...)
			width, height, format, ok, _ = sniffImage(header)
		}
		if !ok {
			// Служебные/текстовые файлы (.txt, .nfo, .xml, посторонние
			// файлы) не считаются страницами. Запоминаем имя записи,
			// дошедшей до проверки сигнатурой, — по ним диагностика no_pages
			// объяснит, что нашлось в архиве вместо сканов (PDF, HEIC и т.п.).
			if len(result.NonImageEntries) < maxNonImageEntries {
				result.NonImageEntries = append(result.NonImageEntries, name)
			}
			return nil
		}
		if limits.MaxImagePixels > 0 && width > 0 && height > 0 && int64(width)*int64(height) > limits.MaxImagePixels {
			return fmt.Errorf("%w: page %q pixels %dx%d > %d", ErrArchiveLimitExceeded, name, width, height, limits.MaxImagePixels)
		}
		totalBytes += entry.Size
		if totalBytes > limits.MaxTotalPageBytes {
			return fmt.Errorf("%w: total uncompressed bytes > %d", ErrArchiveLimitExceeded, limits.MaxTotalPageBytes)
		}
		if len(result.Pages) >= limits.MaxPages {
			return fmt.Errorf("%w: pages > %d", ErrArchiveLimitExceeded, limits.MaxPages)
		}
		result.TotalImageCount++
		result.Pages = append(result.Pages, catalog.ComicPage{
			Name:   name,
			Width:  width,
			Height: height,
			Size:   entry.Size,
			Format: format,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.SliceStable(result.Pages, func(i, j int) bool {
		return NaturalLess(result.Pages[i].Name, result.Pages[j].Name)
	})
	for i := range result.Pages {
		result.Pages[i].Index = i
	}
	return result, nil
}

// IsComicArchiveFormat сообщает, относится ли расширение к поддерживаемым
// контейнерам комиксов (включая обычные zip/rar/7z со сканами).
func IsComicArchiveFormat(format string) bool {
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "cbz", "cbr", "cb7", "zip", "rar", "7z":
		return true
	default:
		return false
	}
}

// IsSystemEntry сообщает, является ли запись служебной (macOS resource
// forks, Thumbs.db, desktop.ini, скрытые dot-файлы).
func IsSystemEntry(name string) bool {
	return isSystemEntry(name)
}

// isNonImageExtension отсекает записи, которые заведомо не могут быть
// растровой страницей. Неизвестные и безрасширительные имена всё равно
// проверяются по сигнатуре (в коллекциях встречаются страницы без .jpg).
func isNonImageExtension(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".nfo", ".xml", ".json", ".ini", ".url", ".html", ".htm", ".md":
		return true
	default:
		return false
	}
}

func isSystemEntry(name string) bool {
	parts := strings.Split(name, "/")
	for _, part := range parts {
		if part == "__MACOSX" {
			return true
		}
	}
	base := parts[len(parts)-1]
	if strings.HasPrefix(base, ".") || strings.HasPrefix(base, "._") {
		return true
	}
	switch strings.ToLower(base) {
	case "thumbs.db", "desktop.ini", "ehthumbs.db", "folder.jpg", "folder.png":
		// folder.jpg иногда бывает полезной обложкой, но не страницей
		// последовательности чтения.
		return true
	default:
		return false
	}
}

// sniffImage определяет формат и размеры изображения по заголовку без
// декодирования полного растра. Возвращает ok=false для не-изображений и
// truncatedJPEG=true, если это JPEG, но SOF-маркер не поместился в буфер
// (нужно дочитать заголовок до maxImageHeaderExtendedBytes).
func sniffImage(header []byte) (width, height int, format string, ok, truncatedJPEG bool) {
	if len(header) < 10 {
		return 0, 0, "", false, false
	}
	switch {
	case header[0] == 0xff && header[1] == 0xd8 && header[2] == 0xff:
		cfg, _, err := image.DecodeConfig(bytes.NewReader(header))
		if err != nil {
			// Обрезанный заголовок (большой EXIF): формат всё равно JPEG.
			return 0, 0, "jpg", true, true
		}
		return cfg.Width, cfg.Height, "jpg", true, false
	case bytes.HasPrefix(header, []byte("\x89PNG\r\n\x1a\n")):
		cfg, _, err := image.DecodeConfig(bytes.NewReader(header))
		if err != nil {
			return 0, 0, "png", true, false
		}
		return cfg.Width, cfg.Height, "png", true, false
	case bytes.HasPrefix(header, []byte("GIF87a")) || bytes.HasPrefix(header, []byte("GIF89a")):
		cfg, _, err := image.DecodeConfig(bytes.NewReader(header))
		if err != nil {
			return 0, 0, "gif", true, false
		}
		return cfg.Width, cfg.Height, "gif", true, false
	case len(header) >= 30 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP":
		w, h := parseWebPSize(header)
		return w, h, "webp", true, false
	case len(header) >= 24 && string(header[4:8]) == "ftyp":
		brand := string(header[8:12])
		if brand == "avif" || brand == "avis" || brand == "mif1" {
			w, h := parseBMFFImageSize(header)
			return w, h, "avif", true, false
		}
	case len(header) >= 26 && string(header[:2]) == "BM":
		w := int(int32(binary.LittleEndian.Uint32(header[18:22])))
		h := int(int32(binary.LittleEndian.Uint32(header[22:26])))
		if h < 0 {
			h = -h
		}
		return w, h, "bmp", true, false
	}
	return 0, 0, "", false, false
}

// parseWebPSize извлекает размеры из контейнеров VP8 , VP8L и VP8X.
func parseWebPSize(data []byte) (int, int) {
	chunk := string(data[12:16])
	payload := data[20:]
	switch chunk {
	case "VP8 ":
		if len(payload) >= 10 {
			w := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3fff)
			h := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3fff)
			return w, h
		}
	case "VP8L":
		if len(payload) >= 5 && payload[0] == 0x2f {
			bits := binary.LittleEndian.Uint32(payload[1:5])
			w := int(bits&0x3fff) + 1
			h := int((bits>>14)&0x3fff) + 1
			return w, h
		}
	case "VP8X":
		if len(payload) >= 10 {
			w := int(payload[4]) | int(payload[5])<<8 | int(payload[6])<<16
			h := int(payload[7]) | int(payload[8])<<8 | int(payload[9])<<16
			return w + 1, h + 1
		}
	}
	return 0, 0
}

// parseBMFFImageSize ищет box ispe (image spatial extents) в AVIF.
func parseBMFFImageSize(data []byte) (int, int) {
	for offset := 0; offset+20 <= len(data); {
		boxSize := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		boxType := string(data[offset+4 : offset+8])
		if boxSize < 8 || offset+boxSize > len(data) {
			break
		}
		if boxType == "ispe" && boxSize >= 20 {
			w := int(binary.BigEndian.Uint32(data[offset+12 : offset+16]))
			h := int(binary.BigEndian.Uint32(data[offset+16 : offset+20]))
			return w, h
		}
		offset += boxSize
	}
	return 0, 0
}
