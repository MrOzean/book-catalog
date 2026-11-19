package metadata

import (
	"strings"
	"testing"
)

const sampleDetailsFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns:l="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <genre>sf_fantasy</genre>
      <annotation><p>Краткая аннотация.</p><p>Вторая строка.</p></annotation>
      <lang>ru</lang>
      <src-lang>en</src-lang>
    </title-info>
    <document-info>
      <author><nickname>Some Scanner</nickname></author>
      <program-used>FB Editor v2.0</program-used>
      <date value="2009-07-03">03 July 2009</date>
      <id>AF3EFE05-8FC6-4C9B-BEB4-7F1C10F2B5F0</id>
      <version>1.0</version>
    </document-info>
  </description>
  <body>
    <section>
      <title><p>Глава 1</p></title>
      <p>Первый абзац текста из нескольких слов.</p>
      <p>Второй абзац <image l:href="#cover"/> с картинкой.</p>
      <section>
        <title><p>Подраздел 1.1</p></title>
        <p>Вложенный текст подраздела.</p>
      </section>
    </section>
    <section>
      <title><p>Глава 2</p></title>
      <p>Финал.</p>
    </section>
  </body>
</FictionBook>`

func TestParseFB2Details(t *testing.T) {
	t.Parallel()

	details, err := ParseFB2Details(strings.NewReader(sampleDetailsFB2))
	if err != nil {
		t.Fatalf("ParseFB2Details() error = %v", err)
	}

	if details.Language != "ru" || details.SourceLanguage != "en" {
		t.Errorf("languages = %q/%q, want ru/en", details.Language, details.SourceLanguage)
	}
	if len(details.Genres) != 1 || details.Genres[0] != "sf_fantasy" {
		t.Errorf("genres = %v", details.Genres)
	}
	if details.Annotation != "Краткая аннотация.\nВторая строка." {
		t.Errorf("annotation = %q", details.Annotation)
	}
	if len(details.DocAuthors) != 1 || details.DocAuthors[0] != "Some Scanner" {
		t.Errorf("docAuthors = %v", details.DocAuthors)
	}
	if details.Program != "FB Editor v2.0" || details.DocDate != "2009-07-03" {
		t.Errorf("program/date = %q / %q", details.Program, details.DocDate)
	}
	if details.DocID != "AF3EFE05-8FC6-4C9B-BEB4-7F1C10F2B5F0" || details.Version != "1.0" {
		t.Errorf("id/version = %q / %q", details.DocID, details.Version)
	}

	if len(details.Sections) != 2 {
		t.Fatalf("sections = %d, want 2", len(details.Sections))
	}
	if details.Sections[0].Title != "Глава 1" || details.Sections[1].Title != "Глава 2" {
		t.Errorf("section titles = %q / %q", details.Sections[0].Title, details.Sections[1].Title)
	}
	if len(details.Sections[0].Children) != 1 || details.Sections[0].Children[0].Title != "Подраздел 1.1" {
		t.Errorf("nested sections = %+v", details.Sections[0].Children)
	}

	// Слова: "Первый абзац текста из нескольких слов." (6) + "Второй абзац с
	// картинкой." (4) + "Вложенный текст подраздела." (3) + "Финал." (1) = 14
	// → 14/250 = 0.1 страницы. Картинки: 1.
	if details.Stats.Words != 14 {
		t.Errorf("words = %d, want 14", details.Stats.Words)
	}
	if details.Stats.Images != 1 {
		t.Errorf("images = %d, want 1", details.Stats.Images)
	}
	if details.Stats.Letters == 0 {
		t.Error("letters = 0")
	}
	if details.Stats.Pages <= 0 {
		t.Errorf("pages = %v, want positive", details.Stats.Pages)
	}
}
