package metadata

import (
	"strings"

	"golang.org/x/net/html"
)

// htmlToText превращает HTML-фрагмент в простой текст: dc:description
// EPUB нередко содержит разметку (<p>, <b>, <br>), а аннотация в каталоге
// хранится и показывается как plain text. Теги отбрасываются, блочные
// элементы заменяются переводами строк, HTML-сущности раскрываются
// токенизатором (на входе — innerxml, поэтому сущности экранированы даже
// в тексте без тегов, и быстрого пути «без разметки» здесь нет).
func htmlToText(value string) string {
	tokenizer := html.NewTokenizer(strings.NewReader(value))
	var builder strings.Builder
	for {
		tokenType := tokenizer.Next()
		if tokenType == html.ErrorToken {
			// io.EOF и битая разметка завершают разбор одинаково: собранный
			// текст остаётся валидным, ошибку здесь не обрабатываем.
			break
		}
		switch tokenType {
		case html.TextToken:
			builder.Write(tokenizer.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if isBlockTag(string(name)) {
				builder.WriteString("\n")
			}
		}
	}

	// Пустые строки (от блочных тегов) выкидываем: абзацы соединяются
	// одиночным переводом строки, как в normalizeAnnotation для FB2.
	lines := strings.Split(builder.String(), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// isBlockTag — теги, после которых в тексте нужен перевод строки.
func isBlockTag(name string) bool {
	switch name {
	case "p", "br", "div", "li", "tr", "blockquote",
		"h1", "h2", "h3", "h4", "h5", "h6":
		return true
	}
	return false
}
