package convert

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	xunicode "golang.org/x/text/encoding/unicode"

	"bookcatalog/internal/catalog/metadata"
)

func TestTXTToFB2ParagraphsAndEmptyLines(t *testing.T) {
	t.Parallel()

	fb2, err := TXTToFB2([]byte("Первый абзац.\n\n\n\nВторой абзац.\r\nТретий без пустой строки.\n"), "Книга")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	body := string(fb2)
	// Серия пустых строк схлопывается в один <empty-line/>, одиночный \r\n
	// между абзацами не даёт пустой строки вообще.
	if !strings.Contains(body, "<p>Первый абзац.</p><empty-line/><p>Второй абзац.</p><p>Третий без пустой строки.</p>") {
		t.Errorf("body = %s", body)
	}
}

func TestTXTToFB2EscapesXML(t *testing.T) {
	t.Parallel()

	fb2, err := TXTToFB2([]byte("Текст с <тегом> & \"кавычками\"."), "Книга & <Автор>")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	body := string(fb2)
	if strings.Contains(body, "<тегом>") {
		t.Errorf("unescaped XML in body: %s", body)
	}
	if !strings.Contains(body, "<book-title>Книга &amp; &lt;Автор&gt;</book-title>") {
		t.Errorf("title not escaped: %s", body)
	}
	if !strings.Contains(body, "<p>Текст с &lt;тегом&gt; &amp;") {
		t.Errorf("paragraph not escaped: %s", body)
	}
}

func TestTXTToFB2Chapters(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		"Текст до первой главы.",
		"Глава 1. Начало без точки не бывает — заголовок ниже",
		"Глава 1 Начало",
		"Абзац первой главы.",
		"Часть вторая",
		"Абзац второй части.",
		"Пролог",
		"Абзац пролога.",
		"Chapter Five",
		"Абзац английской главы.",
		"ЭПИЛОГ",
		"Абзац эпилога.",
		"Обычная строка с точкой в конце.",
		"Частный случай не глава",
	}, "\n")

	fb2, err := TXTToFB2([]byte(text), "Книга")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	body := string(fb2)

	for _, title := range []string{"Глава 1 Начало", "Часть вторая", "Пролог", "Chapter Five", "ЭПИЛОГ"} {
		if !strings.Contains(body, "<title><p>"+title+"</p></title>") {
			t.Errorf("no chapter %q in %s", title, body)
		}
	}
	// Строка с точкой в конце и слово, лишь похожее на маркер, — абзацы.
	for _, paragraph := range []string{"<p>Обычная строка с точкой в конце.</p>", "<p>Частный случай не глава</p>"} {
		if !strings.Contains(body, paragraph) {
			t.Errorf("no paragraph %q in %s", paragraph, body)
		}
	}
	// Текст до первой главы попадает в безымянную первую секцию.
	if !strings.Contains(body, "<section><p>Текст до первой главы.</p></section>") {
		t.Errorf("no preamble section in %s", body)
	}
}

func TestTXTToFB2Deterministic(t *testing.T) {
	t.Parallel()

	data := []byte("Глава 1\nТекст книги.\n")
	first, err := TXTToFB2(data, "Книга")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	second, err := TXTToFB2(data, "Книга")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Error("conversion is not deterministic")
	}
}

func TestTXTToFB2Encodings(t *testing.T) {
	t.Parallel()

	utf16LE := append([]byte{0xFF, 0xFE}, utf16Bytes("Привет, мир!")...)
	tests := []struct {
		name string
		data []byte
	}{
		{name: "utf-8", data: []byte("Привет, мир!")},
		{name: "utf-8 bom", data: append([]byte{0xEF, 0xBB, 0xBF}, []byte("Привет, мир!")...)},
		{name: "cp1251", data: cp1251Bytes(t, "Привет, мир!")},
		{name: "utf-16 le bom", data: utf16LE},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fb2, err := TXTToFB2(test.data, "Книга")
			if err != nil {
				t.Fatalf("TXTToFB2() error = %v", err)
			}
			if !strings.Contains(string(fb2), "<p>Привет, мир!</p>") {
				t.Errorf("body = %s", fb2)
			}
		})
	}
}

func TestTXTToFB2ParsedAsFB2(t *testing.T) {
	t.Parallel()

	fb2, err := TXTToFB2([]byte("Глава 1\nТекст."), "Война и мир")
	if err != nil {
		t.Fatalf("TXTToFB2() error = %v", err)
	}
	if !utf8.Valid(fb2) {
		t.Fatal("result is not valid UTF-8")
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

func TestTXTToFB2TooLarge(t *testing.T) {
	t.Parallel()

	if _, err := TXTToFB2(make([]byte, MaxInputBytes+1), "Книга"); err != ErrTooLarge {
		t.Errorf("error = %v, want ErrTooLarge", err)
	}
}

func cp1251Bytes(t *testing.T, text string) []byte {
	t.Helper()
	encoded, err := charmap.Windows1251.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatalf("encode CP1251: %v", err)
	}
	return encoded
}

// utf16Bytes кодирует строку в UTF-16 LE (без BOM) для тестовых фикстур.
func utf16Bytes(text string) []byte {
	encoded, err := xunicode.UTF16(xunicode.LittleEndian, xunicode.IgnoreBOM).NewEncoder().Bytes([]byte(text))
	if err != nil {
		panic(err)
	}
	return encoded
}
