package opds

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/i18n"
)

func TestFormatMIME(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"fb2":  "application/fb2+zip",
		"epub": "application/epub+zip",
		"txt":  "text/plain; charset=utf-8",
		"md":   "text/markdown; charset=utf-8",
		"pdf":  "application/pdf",
	}
	for format, want := range cases {
		if got := FormatMIME(format); got != want {
			t.Errorf("FormatMIME(%q) = %q, want %q", format, got, want)
		}
	}
}

func TestContentDispositionUnicode(t *testing.T) {
	t.Parallel()
	value := ContentDisposition("Война и мир.fb2")
	if !strings.Contains(value, `filename="`) || !strings.Contains(value, `filename*=UTF-8''`) {
		t.Errorf("ContentDisposition() = %q", value)
	}
	if strings.Contains(value, "Война") {
		t.Errorf("ContentDisposition() contains raw non-ASCII: %q", value)
	}
}

func TestPublicationFilenameSanitizes(t *testing.T) {
	t.Parallel()
	got := PublicationFilename("Книга", "dir/sub/book.fb2", "", "fb2")
	if got != "book.fb2" {
		t.Errorf("PublicationFilename() = %q, want book.fb2", got)
	}
	got = PublicationFilename("Книга", "", "..\\bad/name.epub", "epub")
	if got != "name.epub" {
		t.Errorf("PublicationFilename() = %q, want name.epub", got)
	}
}

func TestRenderFeedEscapesAndIncludesNamespaces(t *testing.T) {
	t.Parallel()
	feed := Feed{
		ID:    "urn:uuid:test",
		Title: "Каталог & книги",
		Kind:  FeedKindNavigation,
		Links: []Link{{Rel: RelSelf, Href: "http://example.test/opds"}},
		Entries: []Entry{{
			ID:    "urn:uuid:entry",
			Title: "A < B",
			Links: []Link{{Rel: RelSubsection, Href: "http://example.test/opds/new?page=1&pageSize=10"}},
		}},
	}
	data, err := RenderFeed(feed)
	if err != nil {
		t.Fatalf("RenderFeed() error = %v", err)
	}
	body := string(data)
	for _, want := range []string{
		`xmlns="http://www.w3.org/2005/Atom"`,
		`xmlns:dc="http://purl.org/dc/terms/"`,
		`xmlns:opds="http://opds-spec.org/2010/catalog"`,
		`xmlns:opensearch="http://a9.com/-/spec/opensearch/1.1/"`,
		`<title>Каталог &amp; книги</title>`,
		`<title>A &lt; B</title>`,
		`href="http://example.test/opds/new?page=1&amp;pageSize=10"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("feed XML has no %q:\n%s", want, body)
		}
	}
}

func TestRenderFeedOpenSearchElements(t *testing.T) {
	t.Parallel()
	total := 7
	feed := Feed{
		ID:           "urn:uuid:test",
		Title:        "Новинки",
		Kind:         FeedKindAcquisition,
		TotalResults: &total,
		ItemsPerPage: 50,
	}
	data, err := RenderFeed(feed)
	if err != nil {
		t.Fatalf("RenderFeed() error = %v", err)
	}
	body := string(data)
	for _, want := range []string{
		`<opensearch:totalResults>7</opensearch:totalResults>`,
		`<opensearch:itemsPerPage>50</opensearch:itemsPerPage>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("feed XML has no %q:\n%s", want, body)
		}
	}
}

func TestRenderOpenSearchUsesSearchTemplate(t *testing.T) {
	t.Parallel()
	template := "http://example.test/opds/search?q={searchTerms}&title={atom:title}"
	data := RenderOpenSearch("Каталог", "Поиск", template)
	body := string(data)
	if !strings.Contains(body, `template="http://example.test/opds/search?q={searchTerms}&amp;title={atom:title}"`) {
		t.Errorf("open search XML:\n%s", body)
	}
	if !strings.Contains(body, `type="application/atom+xml;profile=opds-catalog;kind=acquisition"`) {
		t.Errorf("open search XML type:\n%s", body)
	}
	if !strings.Contains(body, `xmlns:atom="http://www.w3.org/2005/Atom"`) {
		t.Errorf("open search XML has no atom namespace:\n%s", body)
	}
}

func TestBuildEntryOpenAccessWithoutCollection(t *testing.T) {
	t.Parallel()

	service := &Service{}
	base := "http://example.test"
	publication := catalog.Publication{
		ID:      uuid.Must(uuid.NewV7()),
		Title:   "Книга",
		Authors: []catalog.Contributor{{ID: uuid.Must(uuid.NewV7()), Name: "Автор", Role: "author"}},
		Genres:  []string{"sf"},
		File: &catalog.MediaFile{
			ID:           uuid.Must(uuid.NewV7()),
			Format:       "txt",
			RelativePath: "book.txt",
			Availability: "available",
		},
	}
	entry := service.buildEntry(i18n.RU, base, publication, genreNamesCache{}, Request{})
	counts := map[string]int{}
	for _, link := range entry.Links {
		counts[link.Rel+"|"+link.Href]++
		if link.Rel == "collection" {
			t.Errorf("entry must not contain rel=collection link: %+v", link)
		}
	}
	want := []string{
		RelAcquisitionOpenAccess + "|" + base + "/opds/files/" + publication.File.ID.String() + "/book.txt",
		RelAcquisitionOpenAccess + "|" + base + "/opds/files/" + publication.File.ID.String() + "/book.fb2?convert=fb2",
	}
	for _, key := range want {
		if counts[key] == 0 {
			t.Errorf("entry links have no %q:\n%+v", key, entry.Links)
		}
	}
	for key := range counts {
		if strings.HasPrefix(key, RelAcquisition+"|") {
			t.Errorf("entry still has generic acquisition link %q", key)
		}
	}
}

func TestPDFFacetAndAcquisitionLink(t *testing.T) {
	t.Parallel()

	format, _, err := normalizeFacetOptions(Request{Format: ".PDF"})
	if err != nil || format != "pdf" {
		t.Fatalf("normalizeFacetOptions(pdf) = %q, err = %v; want pdf, nil", format, err)
	}
	if _, _, err := normalizeFacetOptions(Request{Format: "djvu"}); err == nil || !strings.Contains(err.Error(), "pdf") {
		t.Errorf("unknown format facet error = %v, want message mentioning pdf", err)
	}

	const mediaType = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	service := &Service{}
	bookFeed := Feed{}
	service.addFacets(&bookFeed, "http://example.test", "/opds/new", nil, "pdf", "", true, i18n.RU, mediaType)
	pdfFacetFound := false
	for _, link := range bookFeed.Links {
		if link.Rel == RelFacet && link.Title == "PDF" {
			pdfFacetFound = true
			if !link.ActiveFacet || !strings.Contains(link.Href, "format=pdf") {
				t.Errorf("PDF facet link = %+v, want active with format=pdf", link)
			}
		}
	}
	if !pdfFacetFound {
		t.Errorf("book feed facets have no PDF link: %+v", bookFeed.Links)
	}

	comicFeed := Feed{}
	service.addFacets(&comicFeed, "http://example.test", "/opds/comics/new", nil, "", "", true, i18n.RU, mediaType, catalog.LibraryKindComics)
	for _, link := range comicFeed.Links {
		if strings.Contains(link.Href, "format=pdf") {
			t.Errorf("comic feed must not advertise PDF facet: %+v", link)
		}
	}

	publication := catalog.Publication{
		ID:    uuid.Must(uuid.NewV7()),
		Title: "PDF-книга",
		File: &catalog.MediaFile{
			ID:           uuid.Must(uuid.NewV7()),
			Format:       "pdf",
			RelativePath: "dir/book.pdf",
			Availability: "available",
		},
	}
	entry := service.buildEntry(i18n.RU, "http://example.test", publication, genreNamesCache{}, Request{})
	pdfLinkFound := false
	for _, link := range entry.Links {
		if link.Rel != RelAcquisitionOpenAccess {
			continue
		}
		if strings.Contains(link.Href, "convert=") {
			t.Errorf("PDF entry must not have convert link: %+v", link)
		}
		if link.Type == "application/pdf" {
			pdfLinkFound = true
		}
	}
	if !pdfLinkFound {
		t.Errorf("PDF entry has no application/pdf acquisition link: %+v", entry.Links)
	}
}

func TestGenreNamesCacheFallback(t *testing.T) {
	t.Parallel()

	cache := genreNamesCache{
		byID: map[string]map[string]string{
			"sf": {"de": "Science Fiction", "ru": "Фантастика", "en": "Science fiction"},
		},
		languages:   []string{"de", "ru", "en"},
		defaultLang: i18n.EN,
	}
	if got := cache.name("sf", i18n.RU); got != "Фантастика" {
		t.Errorf("name(ru) = %q", got)
	}
	if got := cache.name("sf", i18n.EN); got != "Science fiction" {
		t.Errorf("name(en) = %q", got)
	}
	if got := cache.name("missing", i18n.RU); got != "missing" {
		t.Errorf("name(missing) = %q", got)
	}

	onlyGerman := genreNamesCache{
		byID:        map[string]map[string]string{"sf": {"de": "Science Fiction"}},
		languages:   []string{"de"},
		defaultLang: i18n.EN,
	}
	if got := onlyGerman.name("sf", i18n.EN); got != "Science Fiction" {
		t.Errorf("name(fallback any available) = %q", got)
	}
}

// Проверяем, что доменная модель не зависит от каталога при рендере.
var _ = catalog.Publication{}
