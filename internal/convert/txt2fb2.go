// Package convert — серверная конвертация книг между форматами.
// Первая реализация — TXT/Markdown → FB2 для встроенной читалки: у
// foliate-js нет загрузчиков этих форматов, а сгенерированный FB2 даёт
// оглавление, позиции чтения (CFI), темы и сноски без отдельного движка.
//
// Конвертация — чистая детерминированная функция: одинаковый вход даёт
// байт-в-байт тот же FB2, иначе поплывут CFI-позиции чтения, сохранённые
// клиентом. Поэтому никаких дат генерации, случайных идентификаторов и
// зависящих от окружения данных в выходе.
package convert

import (
	"bytes"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxTitleRunes — строка длиннее не считается заголовком главы: заголовки
// короткие, длинная строка капсом — скорее текст (стихи, телеграммы).
const maxTitleRunes = 100

// chapterPrefixes — слова-маркеры начала главы (регистр не важен). Список
// консервативный: сомнительные строки остаются обычными абзацами, ложное
// разбиение на главы ломает оглавление и прогресс.
var chapterPrefixes = []string{"глава", "часть", "пролог", "эпилог", "chapter", "part"}

// BookTitleFromFileName выводит заголовок книги из имени файла: без
// расширения, подчёркивания заменяются пробелами (как titleFromFileName
// сканера). Используется и HTTP-выдачей конвертированного FB2, и индексацией
// дайджестов — иначе заголовок в <book-title> разошёлся бы и дайджесты не
// совпали бы.
func BookTitleFromFileName(name string) string {
	title := strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name)))
	title = strings.ReplaceAll(title, "_", " ")
	if title == "" {
		return name
	}
	return title
}

// TXTToFB2 конвертирует TXT-книгу в FB2. title — заголовок книги (обычно
// из имени файла). У TXT нет разметки, поэтому главы выделяются
// консервативной эвристикой, а каждая непустая строка — абзац.
func TXTToFB2(data []byte, title string) ([]byte, error) {
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	text, err := decodeText(data)
	if err != nil {
		return nil, err
	}
	return writeFB2Document(title, "txt2fb2-", data, splitTXTSections(text)), nil
}

// splitTXTSections разбивает текст на главы и абзацы. Непустая строка —
// абзац, серия пустых строк — один <empty-line/> (между абзацами, не по
// краям секции); строка-заголовок начинает новую секцию.
func splitTXTSections(text string) []section {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	sections := []section{{}}
	pendingEmptyLine := false
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			// Пустые строки в начале секции и в самом начале книги
			// игнорируются: <empty-line/> ставится только между абзацами.
			if len(sections[len(sections)-1].blocks) > 0 {
				pendingEmptyLine = true
			}
			continue
		}
		current := &sections[len(sections)-1]
		if isChapterTitle(line) {
			sections = append(sections, section{title: line})
			pendingEmptyLine = false
			continue
		}
		if pendingEmptyLine {
			current.blocks = append(current.blocks, "<empty-line/>")
			pendingEmptyLine = false
		}
		var paragraph bytes.Buffer
		paragraph.WriteString("<p>")
		escapeXML(&paragraph, line)
		paragraph.WriteString("</p>")
		current.blocks = append(current.blocks, paragraph.String())
	}
	return trimEmptyTailSection(sections)
}

// isChapterTitle — консервативная эвристика заголовка главы: короткая
// строка без точки в конце, начинающаяся со слова-маркера (глава/часть/
// пролог/эпилог/chapter/part) или целиком в верхнем регистре.
func isChapterTitle(line string) bool {
	if utf8.RuneCountInString(line) > maxTitleRunes || strings.HasSuffix(line, ".") {
		return false
	}
	return hasChapterPrefix(line) || isAllCaps(line)
}

// hasChapterPrefix проверяет, что строка начинается со слова-маркера,
// после которого нет буквы («частный» — не «часть»).
func hasChapterPrefix(line string) bool {
	lower := strings.ToLower(line)
	for _, prefix := range chapterPrefixes {
		rest, found := strings.CutPrefix(lower, prefix)
		if !found {
			continue
		}
		if rest == "" {
			return true
		}
		next, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsLetter(next) {
			return true
		}
	}
	return false
}

// isAllCaps — в строке есть буквы и все они в верхнем регистре.
func isAllCaps(line string) bool {
	hasLetter := false
	for _, r := range line {
		if !unicode.IsLetter(r) {
			continue
		}
		if unicode.IsLower(r) {
			return false
		}
		hasLetter = true
	}
	return hasLetter
}
