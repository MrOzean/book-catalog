package convert

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	xunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// MaxInputBytes — лимит входного файла (64 МБ). Конвертация идёт целиком
// в памяти, чтобы ответ получил честный Content-Length (урок потокового
// бага), поэтому размер ограничен сверху.
const MaxInputBytes = 64 << 20

// ErrTooLarge — входной файл превышает MaxInputBytes.
var ErrTooLarge = errors.New("file is too large to convert")

// section — фрагмент книги: необязательный заголовок главы и готовые
// XML-блоки (<p>…</p> либо <empty-line/>).
type section struct {
	title  string
	blocks []string
}

// writeFB2Document собирает FB2-документ из секций. Выход детерминирован:
// идентификатор документа — хеш исходного содержимого с префиксом
// конвертера, дат генерации нет (иначе поплывут CFI-позиции чтения).
func writeFB2Document(title, idPrefix string, source []byte, sections []section) []byte {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Untitled"
	}

	var output bytes.Buffer
	output.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	output.WriteString("<FictionBook xmlns=\"http://www.gribuser.ru/xml/fictionbook/2.0\" xmlns:l=\"http://www.gribuser.ru/xml/fictionbook/2.0/links\">\n")
	output.WriteString("<description>\n<title-info>\n<genre>prose</genre>\n<book-title>")
	escapeXML(&output, title)
	output.WriteString("</book-title>\n</title-info>\n<document-info>\n")
	output.WriteString("<author><nickname>book-catalog</nickname></author>\n")
	output.WriteString("<program-used>book-catalog ")
	output.WriteString(idPrefix)
	output.WriteString("</program-used>\n<id>")
	output.WriteString(idPrefix)
	// Идентификатор от содержимого: детерминирован и уникален для книги.
	digest := sha1.Sum(source)
	output.WriteString(hex.EncodeToString(digest[:8]))
	output.WriteString("</id>\n</document-info>\n</description>\n<body>\n")
	// Титульный лист с названием книги: foliate-js делает его первой секцией.
	output.WriteString("<title><p>")
	escapeXML(&output, title)
	output.WriteString("</p></title>\n")
	writeSections(&output, sections)
	output.WriteString("</body>\n</FictionBook>\n")
	return output.Bytes()
}

// writeSections пишет секции в <body>: каждая — <section> с необязательным
// <title>, foliate-js строит из них оглавление и страницы прогресса.
func writeSections(output *bytes.Buffer, sections []section) {
	for _, section := range sections {
		output.WriteString("<section>")
		if section.title != "" {
			output.WriteString("<title><p>")
			escapeXML(output, section.title)
			output.WriteString("</p></title>")
		}
		for _, block := range section.blocks {
			output.WriteString(block)
		}
		output.WriteString("</section>\n")
	}
}

// trimEmptyTailSection отбрасывает хвостовую секцию без заголовка и
// абзацев (книга кончилась главой) и гарантирует хотя бы одну секцию.
func trimEmptyTailSection(sections []section) []section {
	if last := sections[len(sections)-1]; last.title == "" && len(last.blocks) == 0 && len(sections) > 1 {
		sections = sections[:len(sections)-1]
	}
	return sections
}

// escapeXML экранирует текст для XML (bytes.Buffer не возвращает ошибок).
func escapeXML(output *bytes.Buffer, text string) {
	_ = xml.EscapeText(output, []byte(text))
}

// decodeText приводит текстовый файл к UTF-8: BOM (UTF-8/16) → валидный
// UTF-8 → фолбэк CP1251 (старые русские тексты, как в INPX).
func decodeText(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		data = data[3:]
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return decodeUTF16(data[2:], xunicode.LittleEndian)
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return decodeUTF16(data[2:], xunicode.BigEndian)
	}
	if utf8.Valid(data) {
		return string(data), nil
	}
	decoded, err := charmap.Windows1251.NewDecoder().Bytes(data)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

// decodeUTF16 декодирует UTF-16 без BOM (BOM уже срезан вызывающим кодом).
func decodeUTF16(data []byte, endianness xunicode.Endianness) (string, error) {
	decoded, _, err := transform.Bytes(xunicode.UTF16(endianness, xunicode.IgnoreBOM).NewDecoder(), data)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}
