package opds

import (
	"net/url"
	"path"
	"strings"
	"unicode"
)

// FormatMIME возвращает MIME-тип книжного формата для acquisition-ссылок.
func FormatMIME(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "fb2":
		// Большинство OPDS-клиентов (CoolReader, KOReader, Calibre-Web)
		// распознают FB2 именно по MIME application/fb2+zip, хотя байты
		// отдаются как обычный XML FB2 (не ZIP). application/fb2+xml они
		// не знают и считают запись навигационной ссылкой.
		return "application/fb2+zip"
	case "epub":
		return "application/epub+zip"
	case "txt":
		return "text/plain; charset=utf-8"
	case "md":
		return "text/markdown; charset=utf-8"
	case "pdf":
		return "application/pdf"
	case "cbz":
		return "application/vnd.comicbook+zip"
	case "cbr":
		return "application/vnd.comicbook-rar"
	case "cb7":
		return "application/vnd.comicbook+7z"
	case "zip":
		return "application/zip"
	case "rar":
		return "application/x-rar-compressed"
	case "7z":
		return "application/x-7z-compressed"
	default:
		return "application/octet-stream"
	}
}

// SanitizeFilename убирает путь и управляющие символы из имени файла для
// использования в URL и Content-Disposition.
func SanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == 0 || unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, name)
	name = strings.Trim(strings.TrimSpace(name), ".")
	if name == "" {
		name = "book"
	}
	return name
}

// ContentDisposition формирует заголовок вложения с ASCII-fallback и
// RFC 5987 filename* для Unicode-имён.
func ContentDisposition(filename string) string {
	filename = SanitizeFilename(filename)
	var fallback strings.Builder
	for _, r := range filename {
		switch {
		case r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != '/':
			fallback.WriteRune(r)
		default:
			fallback.WriteByte('_')
		}
	}
	ascii := strings.TrimSpace(fallback.String())
	if ascii == "" {
		ascii = "book"
	}
	encoded := url.PathEscape(filename)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	return `attachment; filename="` + strings.ReplaceAll(ascii, `"`, `_`) + `"; filename*=UTF-8''` + encoded
}

// PublicationFilename выбирает имя файла публикации для выдачи: из
// внутреннего/относительного пути файла, иначе из названия и формата.
func PublicationFilename(title string, filePath, innerPath, format string) string {
	candidate := strings.TrimSpace(innerPath)
	if candidate == "" {
		candidate = strings.TrimSpace(filePath)
	}
	if candidate == "" {
		candidate = strings.TrimSpace(title)
		if candidate != "" && !strings.HasSuffix(strings.ToLower(candidate), "."+strings.ToLower(format)) {
			candidate += "." + format
		}
	}
	return SanitizeFilename(candidate)
}
