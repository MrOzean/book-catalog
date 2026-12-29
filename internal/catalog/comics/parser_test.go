package comics

import (
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"bookcatalog/internal/catalog"
)

func TestParseFileRealWorldCases(t *testing.T) {
	cases := []struct {
		name     string
		profile  catalog.ParserProfile
		path     string
		series   string
		volume   string
		number   string
		kind     catalog.ComicIssueKind
		special  bool
		title    string
		dir      catalog.ComicReadingDirection
		unparsed bool
	}{
		{
			name:    "punisher v2 regular",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/(1987-1995) Punisher v2/Punisher 001.cbr",
			series:  "Punisher", volume: "2", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "punisher v4 011a double shot",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/(2001-2004) Punisher v4/Punisher 011a (MK Double Shot 01).cbr",
			series:  "Punisher", volume: "4", number: "11a",
			kind: catalog.ComicIssueSpecial, special: true, title: "MK Double Shot 01",
			dir: catalog.ComicReadingLTR,
		},
		{
			name:    "punisher v5 annual 2009",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/(2009-2010) Punisher v5 + Franken-Castle/Punisher 009a (Annual 2009).cbr",
			series:  "Punisher", volume: "5", number: "9a",
			kind: catalog.ComicIssueAnnual, special: true,
			dir: catalog.ComicReadingLTR,
		},
		{
			name:    "punisher v8 legacy",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/(2017-2018) Punisher v8 Legacy/Punisher 218.cbr",
			series:  "Punisher", volume: "8", number: "218",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "punisher red band",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/(2025) Punisher Red Band/Punisher Red Band 001.cbr",
			series:  "Punisher Red Band", volume: "", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "injustice year 1",
			profile: catalog.ParserProfileComic,
			path:    "DC/Injustice/Injustice Year 1.cbr",
			series:  "Injustice", volume: "1", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "berserk chapter A0",
			profile: catalog.ParserProfileManga,
			path:    "Miura Kentarou - Berserk/Vol.01/Berserk Chapter A0.zip",
			series:  "Miura Kentarou - Berserk", volume: "1", number: "A0",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingRTL,
		},
		{
			name:    "berserk chapter O0 parens",
			profile: catalog.ParserProfileManga,
			path:    "Miura Kentarou - Berserk/Vol.05/Berserk Chapter (O0).zip",
			series:  "Miura Kentarou - Berserk", volume: "5", number: "O0",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingRTL,
		},
		{
			name:    "berserk chapter 001",
			profile: catalog.ParserProfileManga,
			path:    "Miura Kentarou - Berserk/Vol.05/Berserk Chapter 001.zip",
			series:  "Miura Kentarou - Berserk", volume: "5", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingRTL,
		},
		{
			name:    "onepunchman ch24.1 extra",
			profile: catalog.ParserProfileManga,
			path:    "Onepunchman/Onepunchman_Vol04/Onepunchman_Vol04_Ch24.1 [Extra] [Уроборос].zip",
			series:  "Onepunchman", volume: "4", number: "24.1",
			kind: catalog.ComicIssueExtra, special: true,
			dir: catalog.ComicReadingRTL,
		},
		{
			name:    "comic vine priority",
			profile: catalog.ParserProfileComicVine,
			path:    "Comics/Some Folder/Some Book 12.cbz",
			series:  "Real Series",
			kind:    catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "onepunchman XX volume original",
			profile: catalog.ParserProfileManga,
			path:    "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch200 (245) [Japit Comics].zip",
			series:  "Onepunchman", number: "200", title: "245",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingRTL,
		},
		{
			name:    "onepunchman XX volume v1 revision",
			profile: catalog.ParserProfileManga,
			path:    "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch200 (245) (v1) [Japit Comics].zip",
			series:  "Onepunchman", number: "200", title: "245",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingRTL,
		},
		{
			name:    "western trailing revision after number",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/Punisher/Punisher 001 v2.cbr",
			series:  "Punisher", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "standalone graphic novel without number",
			profile: catalog.ParserProfileComic,
			path:    "Image Comics (rus)/Afar/Afar.cbr",
			series:  "Afar", number: "", title: "Afar",
			kind: catalog.ComicIssueOneShot, special: true, dir: catalog.ComicReadingLTR,
		},
		{
			name:    "numbered volume folder inside special container",
			profile: catalog.ParserProfileComic,
			path:    "Marvel Universe/!!! Spider-Man (core titles)/!LS & OS/(1995-1996) Amazing Fantasy v1/Amazing Fantasy 001.cbr",
			series:  "!!! Spider-Man (core titles)", volume: "1", number: "1",
			kind: catalog.ComicIssueRegular, dir: catalog.ComicReadingLTR,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var info *ComicInfo
			if tc.profile == catalog.ParserProfileComicVine {
				info = &ComicInfo{Series: tc.series, Volume: "1"}
			}
			got := ParseFile(tc.profile, tc.path, info)
			if got.SeriesName != tc.series {
				t.Errorf("SeriesName = %q, want %q", got.SeriesName, tc.series)
			}
			if tc.volume != "" && got.Volume != tc.volume {
				t.Errorf("Volume = %q, want %q", got.Volume, tc.volume)
			}
			if tc.number != "" && got.Number != tc.number {
				t.Errorf("Number = %q, want %q", got.Number, tc.number)
			}
			if got.IssueKind != tc.kind {
				t.Errorf("IssueKind = %q, want %q", got.IssueKind, tc.kind)
			}
			if got.IsSpecial != tc.special {
				t.Errorf("IsSpecial = %v, want %v", got.IsSpecial, tc.special)
			}
			if tc.title != "" && got.Title != tc.title {
				t.Errorf("Title = %q, want %q", got.Title, tc.title)
			}
			if got.ReadingDir != tc.dir {
				t.Errorf("ReadingDir = %q, want %q", got.ReadingDir, tc.dir)
			}
			if got.Unparsed != tc.unparsed {
				t.Errorf("Unparsed = %v, want %v", got.Unparsed, tc.unparsed)
			}
			if strings.Contains(tc.name, "v1 revision") && got.Version != 1 {
				t.Errorf("Version = %d, want 1", got.Version)
			}
			if strings.Contains(tc.name, "trailing revision") && (got.Version != 2 || got.Volume != "") {
				t.Errorf("Version = %d, Volume = %q, want version 2 without volume", got.Version, got.Volume)
			}
		})
	}
}

func TestBuildSortKeyOrdering(t *testing.T) {
	paths := []string{
		"S/S 10.cbz",
		"S/S 2.cbz",
		"S/S 011a (MK Double Shot 01).cbz",
		"S/S 11.cbz",
		"S/S 1.cbz",
	}
	matches := make([]FileMatch, len(paths))
	for i, p := range paths {
		matches[i] = ParseFile(catalog.ParserProfileComic, p, nil)
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return BuildSortKey(matches[i]) < BuildSortKey(matches[j])
	})
	got := []string{matches[0].Number, matches[1].Number, matches[2].Number, matches[3].Number, matches[4].Number}
	want := []string{"1", "2", "10", "11", "11a"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reading order = %v, want %v", got, want)
	}
}

func TestBuildSortKeyOrdersRevisionsAfterOriginal(t *testing.T) {
	original := ParseFile(catalog.ParserProfileManga, "S/S_Ch200 (245) [Team].zip", nil)
	v1 := ParseFile(catalog.ParserProfileManga, "S/S_Ch200 (245) (v1) [Team].zip", nil)
	v2 := ParseFile(catalog.ParserProfileManga, "S/S_Ch200 (245) (v2) [Team].zip", nil)
	if original.Version != 0 || v1.Version != 1 || v2.Version != 2 {
		t.Fatalf("versions = %d, %d, %d", original.Version, v1.Version, v2.Version)
	}
	if !(BuildSortKey(original) < BuildSortKey(v1) && BuildSortKey(v1) < BuildSortKey(v2)) {
		t.Fatalf("unexpected sort order: %q, %q, %q", BuildSortKey(original), BuildSortKey(v1), BuildSortKey(v2))
	}
}

func TestParseFileSubtitleVariants(t *testing.T) {
	cases := []struct {
		path     string
		subtitle string
		version  int
	}{
		// Скобочное уточнение — вариант выпуска (tie-in-арка, ресан, издание).
		{"Marvel Universe/Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Devil's Reign).cbr", "Devil's Reign", 0},
		// Год в скобках — не уточнение, а год выпуска.
		{"Marvel Universe/Punisher/(2009-2010) Punisher v5/Punisher 009a (2009).cbr", "", 0},
		// Маркер ревизии — версия, а не уточнение.
		{"Marvel Universe/Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (v2).cbr", "", 2},
		// Первое негодовое скобочное содержимое — уточнение, второе — ревизия.
		{"Marvel Universe/Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Devil's Reign) (v2).cbr", "Devil's Reign", 2},
		// Без скобок уточнения нет.
		{"Marvel Universe/Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008.cbr", "", 0},
	}
	for _, tc := range cases {
		got := ParseFile(catalog.ParserProfileComic, tc.path, nil)
		if got.Subtitle != tc.subtitle {
			t.Errorf("Subtitle for %q = %q, want %q", tc.path, got.Subtitle, tc.subtitle)
		}
		if got.Version != tc.version {
			t.Errorf("Version for %q = %d, want %d", tc.path, got.Version, tc.version)
		}
	}
}

func TestBuildSortKeyOrdersVolumelessChaptersAfterVolumes(t *testing.T) {
	paths := []string{
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch168 (213) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol01/Onepunchman_Vol01_Ch01 (1) [Уроборос].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch167 (212) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol33/Onepunchman_Vol33_Ch166 (211) [Japit Comics].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch167 (212) (v1) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol01/Onepunchman_Vol01_Ch01.5 (Extra) [Extra] [Уроборос].zip",
	}
	matches := make([]FileMatch, len(paths))
	for i, p := range paths {
		matches[i] = ParseFile(catalog.ParserProfileManga, p, nil)
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return BuildSortKey(matches[i]) < BuildSortKey(matches[j])
	})
	got := make([]string, len(matches))
	for i, m := range matches {
		got[i] = m.Number + "v" + strconv.Itoa(m.Version)
	}
	want := []string{"1v0", "166v0", "167v0", "167v1", "168v0", "1.5v0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reading order = %v, want %v", got, want)
	}
	if matches[len(matches)-1].IsSpecial == false {
		t.Fatalf("expected [Extra] to be special and last, got %+v", matches[len(matches)-1])
	}
}

func TestBuildSortKeyOrdersVariantsAfterOriginal(t *testing.T) {
	original := ParseFile(catalog.ParserProfileComic, "S/S 008.cbz", nil)
	variant := ParseFile(catalog.ParserProfileComic, "S/S 008 (Devil's Reign).cbz", nil)
	if variant.Subtitle != "Devil's Reign" {
		t.Fatalf("Subtitle = %q, want %q", variant.Subtitle, "Devil's Reign")
	}
	// Вариант без уточнения читается первым, уточнённые идут следом.
	if !(BuildSortKey(original) < BuildSortKey(variant)) {
		t.Fatalf("unexpected sort order: %q, %q", BuildSortKey(original), BuildSortKey(variant))
	}
}

func TestNormalizeVariantQualifier(t *testing.T) {
	cases := map[string]string{
		"  Devil's   ReIGN ": "devil's reign",
		" recolor ":          "recolor",
		"":                   "",
	}
	for input, want := range cases {
		if got := normalizeVariantQualifier(input); got != want {
			t.Errorf("normalizeVariantQualifier(%q) = %q, want %q", input, got, want)
		}
	}
}
