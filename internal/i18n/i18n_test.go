package i18n

import "testing"

func TestParseAndResolve(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		lang Lang
		ok   bool
	}{
		"ru":      {RU, true},
		" RU ":    {RU, true},
		"ru-RU":   {RU, true},
		"en_US":   {EN, true},
		"en-GB":   {EN, true},
		"de":      {"", false},
		"":        {"", false},
		"russian": {"", false},
	}
	for input, want := range cases {
		got, ok := Parse(input)
		if got != want.lang || ok != want.ok {
			t.Errorf("Parse(%q) = (%q, %v), want (%q, %v)", input, got, ok, want.lang, want.ok)
		}
	}
	if Resolve("", "") != RU {
		t.Errorf("Resolve empty = %q, want ru", Resolve("", ""))
	}
	if Resolve("de", EN) != EN {
		t.Errorf("Resolve(de, en) = %q, want en", Resolve("de", EN))
	}
	if Resolve(EN, RU) != EN {
		t.Errorf("Resolve(en, ru) = %q, want en", Resolve(EN, RU))
	}
}

func TestNegotiateRespectsQualityAndZero(t *testing.T) {
	t.Parallel()

	cases := []struct {
		header string
		want   Lang
		ok     bool
	}{
		{"", "", false},
		{"ru", RU, true},
		{"en-US,en;q=0.9,ru;q=0.8", EN, true},
		{"de-DE, de;q=0.9, en;q=0.5", EN, true},
		{"ru;q=0.4, en;q=0.9", EN, true},
		{"ru;q=0, en;q=0.3", EN, true},
		{"ru;q=0", "", false},
		{"fr, de", "", false},
		{"en;q=invalid, ru;q=0.2", RU, true},
	}
	for _, tc := range cases {
		got, ok := Negotiate(tc.header)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Negotiate(%q) = (%q, %v), want (%q, %v)", tc.header, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNameFallbackChain(t *testing.T) {
	t.Parallel()

	names := map[string]string{
		"de": "Fantasy",
		"ru": "Фантастика",
		"en": "Science fiction",
	}
	if got := Name(names, "en", "ru"); got != "Science fiction" {
		t.Errorf("Name(en) = %q", got)
	}
	if got := Name(names, "fr", "de", "ru"); got != "Fantasy" {
		t.Errorf("Name(fr, de) = %q", got)
	}
	if got := Name(names, "fr"); got != "Fantasy" {
		t.Errorf("Name(fr) deterministic fallback = %q", got)
	}
	if got := Name(map[string]string{}, "en"); got != "" {
		t.Errorf("Name(empty) = %q, want empty", got)
	}
}

func TestCatalogsAreComplete(t *testing.T) {
	t.Parallel()

	if len(catalogs[RU]) != len(catalogs[EN]) {
		t.Fatalf("catalog sizes ru=%d en=%d", len(catalogs[RU]), len(catalogs[EN]))
	}
	for _, lang := range Supported() {
		for message := range catalogs[RU] {
			if catalogs[lang][message] == "" {
				t.Errorf("missing %s translation for %q", lang, message)
			}
		}
	}
	if got := Text("de", MsgCatalogTitle); got != "Каталог книг" {
		t.Errorf("Text(unknown) = %q", got)
	}
	if got := Text(EN, MsgBooksCount, 3); got != "Books: 3" {
		t.Errorf("Text(en, count) = %q", got)
	}
	if got := Text(RU, MsgProgress, 42); got != "Прочитано: 42%" {
		t.Errorf("Text(ru, progress) = %q", got)
	}
}
