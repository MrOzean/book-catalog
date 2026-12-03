package convert

import (
	"bytes"
	"strings"
	"testing"

	"bookcatalog/internal/catalog/metadata"
)

func TestMDToFB2HeadingsAndParagraphs(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		"Текст до первого заголовка.",
		"",
		"# Часть первая",
		"",
		"Первый абзац,",
		"перенесённый мягко.",
		"",
		"Второй абзац.",
		"",
		"## Глава 1 ##",
		"",
		"Текст главы.",
		"",
		"#Не заголовок без пробела",
		"",
		"# C#",
		"",
		"Про язык.",
	}, "\n")

	fb2, err := MDToFB2([]byte(text), "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	body := string(fb2)

	for _, title := range []string{"Часть первая", "Глава 1", "C#"} {
		if !strings.Contains(body, "<title><p>"+title+"</p></title>") {
			t.Errorf("no chapter %q in %s", title, body)
		}
	}
	// Мягкий перенос склеивается в один абзац.
	if !strings.Contains(body, "<p>Первый абзац, перенесённый мягко.</p><p>Второй абзац.</p>") {
		t.Errorf("paragraphs not joined: %s", body)
	}
	// Строка без пробела после # — обычный абзац.
	if !strings.Contains(body, "<p>#Не заголовок без пробела</p>") {
		t.Errorf("false heading parsed: %s", body)
	}
	// Текст до первого заголовка — в безымянной первой секции.
	if !strings.Contains(body, "<section><p>Текст до первого заголовка.</p></section>") {
		t.Errorf("no preamble section in %s", body)
	}
}

func TestMDToFB2InlineMarkup(t *testing.T) {
	t.Parallel()

	text := "Абзац с **жирным**, *курсивом*, `кодом` и [ссылкой](https://example.com/?a=1&b=2)."
	fb2, err := MDToFB2([]byte(text), "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	body := string(fb2)
	want := "<p>Абзац с <strong>жирным</strong>, <emphasis>курсивом</emphasis>, " +
		"<code>кодом</code> и <a l:href=\"https://example.com/?a=1&amp;b=2\">ссылкой</a>.</p>"
	if !strings.Contains(body, want) {
		t.Errorf("inline markup = %s, want %s", body, want)
	}
}

func TestMDToFB2Blocks(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		"# Глава",
		"",
		"- пункт первый",
		"- пункт второй",
		"1. нумерованный",
		"",
		"---",
		"",
		"```",
		"код с **звёздами** & <скобками>",
		"```",
		"",
		"> цитата",
		"> продолжение",
	}, "\n")

	fb2, err := MDToFB2([]byte(text), "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	body := string(fb2)

	// Пункты списков — отдельные абзацы с сохранённым маркером.
	for _, item := range []string{"<p>- пункт первый</p>", "<p>- пункт второй</p>", "<p>1. нумерованный</p>"} {
		if !strings.Contains(body, item) {
			t.Errorf("no list item %q in %s", item, body)
		}
	}
	// Горизонтальная черта — <empty-line/>.
	if !strings.Contains(body, "<p>1. нумерованный</p><empty-line/>") {
		t.Errorf("no empty-line after rule in %s", body)
	}
	// Код экранируется и не разбирается как инлайн-разметка.
	if !strings.Contains(body, "<p><code>код с **звёздами** &amp; &lt;скобками&gt;</code></p>") {
		t.Errorf("code fence = %s", body)
	}
	// Цитата — абзац без маркера.
	if !strings.Contains(body, "<p>цитата продолжение</p>") {
		t.Errorf("blockquote = %s", body)
	}
}

func TestMDToFB2EscapesXML(t *testing.T) {
	t.Parallel()

	fb2, err := MDToFB2([]byte("Текст с <тегом> & символами."), "Книга & <Автор>")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	body := string(fb2)
	if strings.Contains(body, "<тегом>") {
		t.Errorf("unescaped XML in body: %s", body)
	}
	if !strings.Contains(body, "<book-title>Книга &amp; &lt;Автор&gt;</book-title>") {
		t.Errorf("title not escaped: %s", body)
	}
}

func TestMDToFB2Deterministic(t *testing.T) {
	t.Parallel()

	data := []byte("# Глава\nТекст **книги**.\n")
	first, err := MDToFB2(data, "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	second, err := MDToFB2(data, "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Error("conversion is not deterministic")
	}
}

func TestMDToFB2Encodings(t *testing.T) {
	t.Parallel()

	fb2, err := MDToFB2(cp1251Bytes(t, "# Глава\nПривет, мир!"), "Книга")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	if !strings.Contains(string(fb2), "<p>Привет, мир!</p>") {
		t.Errorf("body = %s", fb2)
	}
}

func TestMDToFB2ParsedAsFB2(t *testing.T) {
	t.Parallel()

	fb2, err := MDToFB2([]byte("# Глава\nТекст."), "Война и мир")
	if err != nil {
		t.Fatalf("MDToFB2() error = %v", err)
	}
	// Сгенерированный документ обязан разбираться нашим же FB2-парсером.
	parsed, err := metadata.ParseFB2(bytes.NewReader(fb2))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}
	if parsed.Title != "Война и мир" {
		t.Errorf("Title = %q, want %q", parsed.Title, "Война и мир")
	}
}

func TestMDToFB2TooLarge(t *testing.T) {
	t.Parallel()

	if _, err := MDToFB2(make([]byte, MaxInputBytes+1), "Книга"); err != ErrTooLarge {
		t.Errorf("error = %v, want ErrTooLarge", err)
	}
}
