package catalog

import "testing"

func TestResolveComicMedium(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		profile   ParserProfile
		mangaTag  string
		direction ComicReadingDirection
		want      ComicMedium
	}{
		{name: "ComicInfo Yes в комиксной библиотеке", profile: ParserProfileComic, mangaTag: "Yes", direction: ComicReadingLTR, want: ComicMediumManga},
		{name: "ComicInfo YesAndRightToLeft", profile: ParserProfileComic, mangaTag: "YesAndRightToLeft", direction: ComicReadingRTL, want: ComicMediumManga},
		{name: "ComicInfo No переопределяет профиль манги", profile: ParserProfileManga, mangaTag: "No", direction: ComicReadingRTL, want: ComicMediumComic},
		{name: "Профиль манги без ComicInfo", profile: ParserProfileManga, want: ComicMediumManga},
		{name: "RTL без ComicInfo", profile: ParserProfileComicVine, direction: ComicReadingRTL, want: ComicMediumManga},
		{name: "Комикс по умолчанию", profile: ParserProfileComic, direction: ComicReadingLTR, want: ComicMediumComic},
		{name: "Comic Vine LTR", profile: ParserProfileComicVine, mangaTag: "No", want: ComicMediumComic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveComicMedium(tc.profile, tc.mangaTag, tc.direction); got != tc.want {
				t.Fatalf("ResolveComicMedium() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizeComicFolderPath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: "", want: ""},
		{raw: ".", want: ""},
		{raw: "/", want: ""},
		{raw: "DC", want: "DC"},
		{raw: "/DC/Batman/", wantErr: true},
		{raw: "DC\\Batman\\Vol.1", want: "DC/Batman/Vol.1"},
		{raw: "DC//Batman", want: "DC/Batman"},
		{raw: "DC/./Batman", want: "DC/Batman"},
		{raw: "../etc", wantErr: true},
		{raw: "DC/../../etc", wantErr: true},
		{raw: "C:/comics", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeComicFolderPath(tc.raw)
			if (err != nil) != tc.wantErr {
				t.Fatalf("NormalizeComicFolderPath(%q) err = %v, wantErr = %v", tc.raw, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("NormalizeComicFolderPath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
