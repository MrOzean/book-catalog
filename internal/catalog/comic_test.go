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
