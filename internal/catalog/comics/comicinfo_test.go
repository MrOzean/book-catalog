package comics

import (
	"strings"
	"testing"
)

func TestParseComicInfo(t *testing.T) {
	xmlData := `<?xml version="1.0" encoding="utf-8"?>
<ComicInfo xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <Series>Punisher</Series>
  <LocalizedSeries>Каратель</LocalizedSeries>
  <SeriesSort>Punisher</SeriesSort>
  <Title>Franken-Castle</Title>
  <Number>17</Number>
  <Count>21</Count>
  <Volume>5</Volume>
  <Summary>Summary text</Summary>
  <Year>2010</Year>
  <Month>5</Month>
  <Writer>Rick Remender,  Rick Remender</Writer>
  <Penciller>Tony Moore; Dan Brereton</Penciller>
  <Publisher>Marvel</Publisher>
  <Imprint>MAX</Imprint>
  <Genre>Action, Crime</Genre>
  <Tags>Marvel;  Marvel, Noir</Tags>
  <PageCount>24</PageCount>
  <LanguageISO>en-US</LanguageISO>
  <Format>Annual</Format>
  <AgeRating>Mature 17+</AgeRating>
  <StoryArc>Franken-Castle</StoryArc>
  <StoryArcNumber>3</StoryArcNumber>
  <Manga>YesAndRightToLeft</Manga>
  <GTIN>1234567890123</GTIN>
</ComicInfo>`

	info, err := ParseComicInfo(strings.NewReader(xmlData))
	if err != nil {
		t.Fatalf("ParseComicInfo() error = %v", err)
	}
	if info.Series != "Punisher" || info.LocalizedSeries != "Каратель" || info.Number != "17" || info.Volume != "5" {
		t.Fatalf("unexpected series/number: %+v", info)
	}
	if info.Count != 21 || info.PageCount != 24 || info.Year != 2010 || info.Month != 5 {
		t.Fatalf("unexpected numbers: %+v", info)
	}
	if info.LanguageISO != "en-us" || info.Format != "Annual" || info.Manga != "YesAndRightToLeft" {
		t.Fatalf("unexpected format/manga: %+v", info)
	}
	writers := SplitCredits(info.Writer)
	if len(writers) != 1 || writers[0] != "Rick Remender" {
		t.Fatalf("SplitCredits(Writer) = %v", writers)
	}
	pencillers := SplitCredits(info.Penciller)
	if len(pencillers) != 2 || pencillers[1] != "Dan Brereton" {
		t.Fatalf("SplitCredits(Penciller) = %v", pencillers)
	}
	tags := SplitTags(info.Tags)
	if len(tags) != 2 || tags[0] != "Marvel" || tags[1] != "Noir" {
		t.Fatalf("SplitTags(Tags) = %v", tags)
	}
}

func TestParseComicInfoWindows1251(t *testing.T) {
	// windows-1251 байты для «Серия» в UTF-8/1251 объявлены в XML.
	prefix := []byte(`<?xml version="1.0" encoding="windows-1251"?><ComicInfo><Series>`)
	cyrillic := []byte{0xd1, 0xe5, 0xf0, 0xe8, 0xff} // "Серия" в CP1251
	suffix := []byte(`</Series><Number>1</Number></ComicInfo>`)
	raw := append(append(append([]byte{}, prefix...), cyrillic...), suffix...)

	info, err := ParseComicInfo(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("ParseComicInfo(cp1251) error = %v", err)
	}
	if info.Series != "Серия" {
		t.Fatalf("Series = %q, want Сеия", info.Series)
	}
}

func TestParseComicInfoMalformedAndOversized(t *testing.T) {
	if _, err := ParseComicInfo(strings.NewReader(`<ComicInfo><Series>broken`)); err == nil {
		t.Fatal("expected error for malformed XML")
	}
	huge := `<ComicInfo><Summary>` + strings.Repeat("a", MaxComicInfoBytes+10) + `</Summary></ComicInfo>`
	if _, err := ParseComicInfo(strings.NewReader(huge)); err != ErrComicInfoTooLarge {
		t.Fatalf("expected ErrComicInfoTooLarge, got %v", err)
	}
}
