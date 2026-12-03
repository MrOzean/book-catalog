package convert

import (
	"bytes"
	"regexp"
	"strings"
)

// MDToFB2 конвертирует Markdown-книгу в FB2. В отличие от TXT разметка
// есть, поэтому эвристики не нужны: заголовки (# … ######) становятся
// главами, мягкие переносы склеиваются в абзацы, инлайн-разметка
// (**жирный**, *курсив*, `код`, [ссылки](url)) превращается в элементы FB2.
// Поддержан консервативный поднабор CommonMark; непонятная разметка
// остаётся видимым текстом — это лучше, чем потеря содержимого.
func MDToFB2(data []byte, title string) ([]byte, error) {
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	text, err := decodeText(data)
	if err != nil {
		return nil, err
	}
	return writeFB2Document(title, "md2fb2-", data, splitMarkdownSections(text)), nil
}

// Инлайн-разметка применяется к уже экранированному тексту: служебные
// символы Markdown (&, <, >) экранированием не затрагиваются, поэтому
// шаблоны работают, а URL со &-параметрами остаётся корректным XML.
var (
	mdCodeRe   = regexp.MustCompile("`([^`]+)`")
	mdBoldRe   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdItalicRe = regexp.MustCompile(`\*([^*]+)\*`)
	mdLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
)

// renderInline превращает инлайн-разметку абзаца в элементы FB2.
// Порядок важен: код раньше выделений (маркеры внутри `кода` не
// разбираются — почти), ** раньше *.
func renderInline(text string) string {
	var escaped bytes.Buffer
	escapeXML(&escaped, text)
	result := escaped.String()
	result = mdCodeRe.ReplaceAllString(result, "<code>$1</code>")
	result = mdBoldRe.ReplaceAllString(result, "<strong>$1</strong>")
	result = mdItalicRe.ReplaceAllString(result, "<emphasis>$1</emphasis>")
	result = mdLinkRe.ReplaceAllString(result, `<a l:href="$2">$1</a>`)
	return result
}

// splitMarkdownSections разбивает Markdown на главы и блоки. Каждый
// ATX-заголовок начинает новую секцию; подряд идущие текстовые строки
// (мягкий перенос CommonMark) склеиваются в один абзац; пункты списков,
// строки кода и цитаты — отдельные абзацы; горизонтальная черта —
// <empty-line/>.
func splitMarkdownSections(text string) []section {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	sections := []section{{}}
	var paragraph []string
	inCodeFence := false

	flushParagraph := func() {
		if len(paragraph) == 0 {
			return
		}
		current := &sections[len(sections)-1]
		current.blocks = append(current.blocks,
			"<p>"+renderInline(strings.Join(paragraph, " "))+"</p>")
		paragraph = paragraph[:0]
	}
	appendBlock := func(block string) {
		current := &sections[len(sections)-1]
		current.blocks = append(current.blocks, block)
	}

	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if isCodeFence(line) {
			flushParagraph()
			inCodeFence = !inCodeFence
			continue
		}
		if inCodeFence {
			// Код — без инлайн-разметки, каждая строка — отдельный абзац.
			var block bytes.Buffer
			block.WriteString("<p><code>")
			escapeXML(&block, rawLine)
			block.WriteString("</code></p>")
			appendBlock(block.String())
			continue
		}
		if line == "" {
			flushParagraph()
			continue
		}
		if heading, ok := markdownHeading(line); ok {
			flushParagraph()
			sections = append(sections, section{title: heading})
			continue
		}
		if isHorizontalRule(line) {
			flushParagraph()
			if len(sections[len(sections)-1].blocks) > 0 {
				appendBlock("<empty-line/>")
			}
			continue
		}
		if isListItem(line) {
			// Пункт списка — отдельный абзац, маркер остаётся в тексте.
			flushParagraph()
			appendBlock("<p>" + renderInline(line) + "</p>")
			continue
		}
		// Цитата: маркер срезается, текст идёт в обычный абзац.
		if quote, ok := strings.CutPrefix(line, ">"); ok {
			line = strings.TrimSpace(quote)
			if line == "" {
				flushParagraph()
				continue
			}
		}
		paragraph = append(paragraph, line)
	}
	flushParagraph()
	return trimEmptyTailSection(sections)
}

// markdownHeading разбирает ATX-заголовок (# … ######): CommonMark требует
// пробел после решёток, закрывающая последовательность ### срезается.
func markdownHeading(line string) (string, bool) {
	hashes := 0
	for hashes < len(line) && line[hashes] == '#' {
		hashes++
	}
	if hashes == 0 || hashes > 6 || hashes == len(line) || line[hashes] != ' ' {
		return "", false
	}
	title := strings.TrimSpace(line[hashes:])
	// Закрывающие ### срезаются, только если перед ними пробел:
	// «# C#» — заголовок «C#», а не «C».
	if trimmed := strings.TrimRight(title, "#"); trimmed != title {
		if cut := strings.TrimSpace(trimmed); cut != "" && strings.HasSuffix(trimmed, " ") {
			title = cut
		}
	}
	if title == "" {
		return "", false
	}
	return title, true
}

// isCodeFence — ограждающая строка блока кода (``` или ~~~).
func isCodeFence(line string) bool {
	return strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~")
}

// isHorizontalRule — горизонтальная черта: *** / --- / ___ (от трёх
// символов, без другого текста).
func isHorizontalRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	marker := line[0]
	if marker != '*' && marker != '-' && marker != '_' {
		return false
	}
	return strings.Count(line, string(marker)) == len(line)
}

// isListItem — пункт маркированного (-, *, +) или нумерованного (1.)
// списка.
func isListItem(line string) bool {
	if len(line) > 2 && (line[0] == '-' || line[0] == '*' || line[0] == '+') && line[1] == ' ' {
		return true
	}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	return digits > 0 && digits+1 < len(line) && line[digits] == '.' && line[digits+1] == ' '
}
