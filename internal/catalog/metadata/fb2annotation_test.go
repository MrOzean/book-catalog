package metadata

import (
	"strings"
	"testing"
)

func TestParseFB2AnnotationExtractsAndStopsBeforeBody(t *testing.T) {
	t.Parallel()

	document := `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <book-title>Книга</book-title>
      <annotation><p>Первый абзац.</p><p>Второй абзац.</p></annotation>
    </title-info>
  </description>
  <body><section><p>Тело книги, которое разбирать не нужно.</p></section></body>
</FictionBook>`

	annotation, err := ParseFB2Annotation(strings.NewReader(document))
	if err != nil {
		t.Fatalf("ParseFB2Annotation() error = %v", err)
	}
	if annotation != "Первый абзац.\nВторой абзац." {
		t.Fatalf("ParseFB2Annotation() = %q, want склеенные абзацы", annotation)
	}
}

func TestParseFB2AnnotationMatchesFullParse(t *testing.T) {
	t.Parallel()

	document := `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <book-title>Книга</book-title>
      <annotation><p>Аннотация с <emphasis>разметкой</emphasis>.</p></annotation>
    </title-info>
    <publish-info><year>2001</year></publish-info>
  </description>
  <body/>
</FictionBook>`

	streamed, err := ParseFB2Annotation(strings.NewReader(document))
	if err != nil {
		t.Fatalf("ParseFB2Annotation() error = %v", err)
	}
	full, err := ParseFB2(strings.NewReader(document))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}
	if streamed != full.Annotation {
		t.Fatalf("ParseFB2Annotation() = %q, ParseFB2().Annotation = %q — должны совпадать", streamed, full.Annotation)
	}
}

func TestParseFB2AnnotationEmptyCases(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"нет annotation": `<?xml version="1.0"?>
<FictionBook><description><title-info><book-title>К</book-title></title-info></description><body/></FictionBook>`,
		"description после body": `<?xml version="1.0"?>
<FictionBook><body><p>текст</p></body></FictionBook>`,
		"пустой документ": ``,
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			annotation, err := ParseFB2Annotation(strings.NewReader(document))
			if err != nil {
				t.Fatalf("ParseFB2Annotation() error = %v", err)
			}
			if annotation != "" {
				t.Fatalf("ParseFB2Annotation() = %q, want пустую строку", annotation)
			}
		})
	}
}

func TestParseFB2AnnotationWindows1251(t *testing.T) {
	t.Parallel()

	// Старые FB2 часто в windows-1251: CharsetReader обязан сработать так
	// же, как в полном ParseFB2.
	header := "<?xml version=\"1.0\" encoding=\"windows-1251\"?>\n" +
		"<FictionBook><description><title-info><annotation><p>"
		tail := "</p></annotation></title-info></description><body/></FictionBook>"
	// «Аннотация» в CP1251.
	cyrillic := []byte{0xC0, 0xED, 0xED, 0xEE, 0xF2, 0xE0, 0xF6, 0xE8, 0xFF}
	document := append([]byte(header), cyrillic...)
	document = append(document, []byte(tail)...)

	annotation, err := ParseFB2Annotation(strings.NewReader(string(document)))
	if err != nil {
		t.Fatalf("ParseFB2Annotation() error = %v", err)
	}
	if annotation != "Аннотация" {
		t.Fatalf("ParseFB2Annotation() = %q, want %q", annotation, "Аннотация")
	}
}

func TestParseFB2AnnotationDoesNotReadBody(t *testing.T) {
	t.Parallel()

	// Битое тело (незакрытые теги) не должно влиять: разбор обрывается
	// на конце description.
	document := `<?xml version="1.0"?>
<FictionBook><description><title-info><annotation><p>Ок.</p></annotation></title-info></description><body><section><p>обрыв`

	annotation, err := ParseFB2Annotation(strings.NewReader(document))
	if err != nil {
		t.Fatalf("ParseFB2Annotation() error = %v", err)
	}
	if annotation != "Ок." {
		t.Fatalf("ParseFB2Annotation() = %q, want %q", annotation, "Ок.")
	}
}
