package opds

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/i18n"
)

var opds2AcquisitionRels = map[string]bool{
	"acquisition":                          true,
	"borrow":                               true,
	"buy":                                  true,
	"preview":                              true,
	"subscribe":                            true,
	"http://opds-spec.org/acquisition":     true,
	"http://opds-spec.org/acquisition/buy": true,
	"http://opds-spec.org/acquisition/open-access": true,
	"http://opds-spec.org/acquisition/borrow":      true,
	"http://opds-spec.org/acquisition/sample":      true,
	"http://opds-spec.org/acquisition/subscribe":   true,
}

var opds2ImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/webp": true,
	"image/avif": true,
	"image/png":  true,
	"image/jxl":  true,
	"image/gif":  true,
}

// validateOPDS2Links проверяет инварианты link.schema.json и uniqueItems.
func validateOPDS2Links(t *testing.T, raw json.RawMessage, requireTitle bool) {
	t.Helper()
	var links []map[string]any
	if err := json.Unmarshal(raw, &links); err != nil {
		t.Fatalf("links must be an array: %v", err)
	}
	if len(links) == 0 {
		t.Fatal("link collection must have minItems=1")
	}
	seen := make(map[string]bool)
	for i, link := range links {
		if href, ok := link["href"].(string); !ok || href == "" {
			t.Errorf("link[%d].href must be a non-empty string: %v", i, link["href"])
		}
		if requireTitle {
			if title, ok := link["title"].(string); !ok || title == "" {
				t.Errorf("link[%d].title is required in navigation: %v", i, link)
			}
		}
		if rel, exists := link["rel"]; exists {
			switch value := rel.(type) {
			case string:
				if value == "" {
					t.Errorf("link[%d].rel must not be empty", i)
				}
			case []any:
				if len(value) == 0 {
					t.Errorf("link[%d].rel array must not be empty", i)
				}
			default:
				t.Errorf("link[%d].rel has invalid type %T", i, rel)
			}
		}
		if size, exists := link["size"]; exists {
			if _, ok := size.(float64); !ok {
				t.Errorf("link[%d].size must be a number, got %T", i, size)
			}
		}
		canonical, err := json.Marshal(link)
		if err != nil {
			t.Fatalf("marshal link: %v", err)
		}
		if seen[string(canonical)] {
			t.Errorf("duplicate link violates uniqueItems: %s", canonical)
		}
		seen[string(canonical)] = true
	}
}

func validateOPDS2Metadata(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var metadata map[string]any
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatalf("metadata must be an object: %v", err)
	}
	if title, ok := metadata["title"].(string); !ok || title == "" {
		t.Errorf("metadata.title is required: %v", metadata["title"])
	}
	for key, value := range metadata {
		switch typed := value.(type) {
		case nil:
			t.Errorf("metadata.%s must not be null (blank value)", key)
		case string:
			if typed == "" {
				t.Errorf("metadata.%s must not be empty string (blank value)", key)
			}
			if key == "modified" {
				if _, err := time.Parse(time.RFC3339, typed); err != nil {
					t.Errorf("metadata.modified is not RFC3339 date-time: %q", typed)
				}
			}
		case []any:
			if len(typed) == 0 {
				t.Errorf("metadata.%s must not be empty array (blank value)", key)
			}
		case map[string]any:
			if len(typed) == 0 {
				t.Errorf("metadata.%s must not be empty object (blank value)", key)
			}
		}
	}
}

func validateOPDS2PublicationJSON(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var publication map[string]json.RawMessage
	if err := json.Unmarshal(raw, &publication); err != nil {
		t.Fatalf("publication must be an object: %v", err)
	}
	validateOPDS2Metadata(t, publication["metadata"])
	validateOPDS2Links(t, publication["links"], false)

	var links []map[string]any
	_ = json.Unmarshal(publication["links"], &links)
	hasAcquisition := false
	for _, link := range links {
		switch rel := link["rel"].(type) {
		case string:
			hasAcquisition = hasAcquisition || opds2AcquisitionRels[rel]
		case []any:
			for _, item := range rel {
				if value, ok := item.(string); ok && opds2AcquisitionRels[value] {
					hasAcquisition = true
				}
			}
		}
	}
	if !hasAcquisition {
		t.Error("publication must contain at least one acquisition link")
	}

	if rawImages, ok := publication["images"]; ok {
		var images []map[string]any
		if err := json.Unmarshal(rawImages, &images); err != nil || len(images) == 0 {
			t.Fatalf("images must be a non-empty array: %s", rawImages)
		}
		hasValidImage := false
		for _, image := range images {
			if mime, ok := image["type"].(string); ok && opds2ImageTypes[mime] {
				hasValidImage = true
			}
		}
		if !hasValidImage {
			t.Errorf("images must include a supported image MIME type: %s", rawImages)
		}
	}
}

func validateOPDS2FeedJSON(t *testing.T, data []byte) {
	t.Helper()
	var feed map[string]json.RawMessage
	if err := json.Unmarshal(data, &feed); err != nil {
		t.Fatalf("feed must be valid JSON: %v", err)
	}
	validateOPDS2Metadata(t, feed["metadata"])

	var links []map[string]json.RawMessage
	if err := json.Unmarshal(feed["links"], &links); err != nil {
		t.Fatalf("feed.links must be an array: %v", err)
	}
	validateOPDS2Links(t, feed["links"], false)
	hasSelf := false
	for _, link := range links {
		var rel string
		if err := json.Unmarshal(link["rel"], &rel); err == nil && rel == RelSelf {
			hasSelf = true
		}
	}
	if !hasSelf {
		t.Error("feed.links must contain a self link")
	}

	hasCollection := false
	if rawNav, ok := feed["navigation"]; ok {
		hasCollection = true
		validateOPDS2Links(t, rawNav, true)
	}
	if rawPubs, ok := feed["publications"]; ok {
		var publications []json.RawMessage
		if err := json.Unmarshal(rawPubs, &publications); err != nil || len(publications) == 0 {
			t.Fatalf("publications must be a non-empty array: %s", rawPubs)
		}
		hasCollection = true
		for _, publication := range publications {
			validateOPDS2PublicationJSON(t, publication)
		}
	}
	if rawFacets, ok := feed["facets"]; ok {
		var facets []map[string]json.RawMessage
		if err := json.Unmarshal(rawFacets, &facets); err != nil || len(facets) == 0 {
			t.Fatalf("facets must be a non-empty array: %s", rawFacets)
		}
		for _, facet := range facets {
			validateOPDS2Metadata(t, facet["metadata"])
			validateOPDS2Links(t, facet["links"], false)
		}
	}
	if !hasCollection {
		t.Error("feed must contain at least one of navigation, publications or groups")
	}
}

func TestRenderJSONNavigationFeed(t *testing.T) {
	t.Parallel()

	service := &Service{defaultLang: i18n.RU}
	feed, err := service.Root(t.Context(), Request{
		BaseURL:  "http://example.test",
		Language: i18n.RU,
		V2:       true,
	})
	if err != nil {
		t.Fatalf("Root() error = %v", err)
	}
	data, err := RenderJSONFeed(feed)
	if err != nil {
		t.Fatalf("RenderJSONFeed() error = %v", err)
	}
	validateOPDS2FeedJSON(t, data)
	if bytes.Contains(data, []byte(`\u003c`)) || bytes.Contains(data, []byte(`\u0026`)) {
		t.Errorf("JSON contains unnecessary HTML escaping: %s", data)
	}
	body := string(data)
	for _, want := range []string{
		`"title":"Каталог книг"`,
		`"href":"http://example.test/opds/v2/new"`,
		`"href":"http://example.test/opds/v2/search{?query,title,author,contributor,isbn}"`,
		`"templated":true`,
		`"type":"application/opds+json"`,
		`"href":"http://example.test/opds","rel":"alternate"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("navigation JSON has no %s:\n%s", want, body)
		}
	}
}

func TestRenderJSONAcquisitionFeedFacetsAndPagination(t *testing.T) {
	t.Parallel()

	total := 120
	feed := Feed{
		ID:           "urn:uuid:feed",
		Title:        "Новинки",
		Kind:         FeedKindAcquisition,
		TotalResults: &total,
		ItemsPerPage: 50,
		CurrentPage:  2,
		Links: []Link{
			{Rel: RelSelf, Href: "http://example.test/opds/v2/new?page=2&pageSize=50", Type: MediaTypeOPDS2Feed},
			{Rel: RelFacet, Href: "http://example.test/opds/v2/new?format=fb2&sort=new", Type: MediaTypeOPDS2Feed, Title: "FB2", FacetGroup: "Формат"},
			{Rel: RelFacet, Href: "http://example.test/opds/v2/new?format=epub&sort=new", Type: MediaTypeOPDS2Feed, Title: "EPUB", FacetGroup: "Формат", ActiveFacet: true},
			{Rel: RelFacet, Href: "http://example.test/opds/v2/new?format=epub&sort=title", Type: MediaTypeOPDS2Feed, Title: "По названию", FacetGroup: "Сортировка"},
		},
		Entries: []Entry{{
			ID:         "urn:uuid:pub",
			Title:      "Книга & <том>",
			Updated:    time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
			Summary:    "Описание",
			SeriesName: "Серия",
			SeriesNum:  "1.5",
			Authors:    []Author{{Name: "Автор", URI: "http://example.test/opds/v2/authors/" + uuid.Nil.String()}},
			Categories: []Category{{Scheme: "urn:bookcatalog:genre", Term: "sf", Label: "Фантастика"}},
			Links: []Link{
				{Rel: RelSelf, Href: "http://example.test/opds/v2/publications/1", Type: MediaTypeOPDS2Publication},
				{Rel: RelImage, Href: "http://example.test/opds/publications/1/cover", Type: "image/jpeg"},
				{Rel: RelAcquisitionOpenAccess, Href: "http://example.test/opds/files/1/book.epub", Type: "application/epub+zip", Size: 1024},
			},
		}},
	}
	data, err := RenderJSONFeed(feed)
	if err != nil {
		t.Fatalf("RenderJSONFeed() error = %v", err)
	}
	validateOPDS2FeedJSON(t, data)
	body := string(data)
	for _, want := range []string{
		`"numberOfItems":120`,
		`"itemsPerPage":50`,
		`"currentPage":2`,
		`"metadata":{"title":"Формат"}`,
		`"metadata":{"title":"Сортировка"}`,
		`"href":"http://example.test/opds/v2/new?format=epub&sort=new","rel":"self"`,
		`"@type":"http://schema.org/Book"`,
		`"position":1.5`,
		`"size":1024`,
		`"availability":{"state":"available"}`,
		`"images":[{"href":"http://example.test/opds/publications/1/cover","type":"image/jpeg"}]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("acquisition JSON has no %s:\n%s", want, body)
		}
	}
}

func TestRenderJSONPublicationMetadata(t *testing.T) {
	t.Parallel()

	service := &Service{}
	fileID := uuid.Must(uuid.NewV7())
	authorID := uuid.Must(uuid.NewV7())
	publication := catalog.Publication{
		ID:           uuid.Must(uuid.NewV7()),
		Title:        "Война и мир",
		Authors:      []catalog.Contributor{{ID: authorID, Name: "Толстой, Лев", Role: "author"}},
		Language:     "ru",
		Genres:       []string{"sf"},
		Annotation:   "Роман-эпопея",
		SeriesName:   "Военная проза",
		SeriesNumber: "не число",
		File: &catalog.MediaFile{
			ID:           fileID,
			Format:       "txt",
			Size:         2048,
			RelativePath: "tolstoy/war.txt",
			Availability: "available",
		},
	}
	entry := service.buildEntry(i18n.RU, "http://example.test", publication, genreNamesCache{
		byID: map[string]map[string]string{"sf": {"ru": "Фантастика"}},
	}, Request{BaseURL: "http://example.test", V2: true})
	data, err := RenderJSONPublication(entry)
	if err != nil {
		t.Fatalf("RenderJSONPublication() error = %v", err)
	}
	validateOPDS2PublicationJSON(t, data)
	body := string(data)
	for _, want := range []string{
		`"name":"Толстой, Лев"`,
		`"href":"http://example.test/opds/v2/authors/` + authorID.String() + `"`,
		`"subject":[{"name":"Фантастика"}]`,
		`"belongsTo":{"series":{"name":"Военная проза"}}`,
		`"href":"http://example.test/opds/files/` + fileID.String() + `/war.fb2?convert=fb2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("publication JSON has no %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, `"position"`) {
		t.Errorf("non-numeric series number must omit position:\n%s", body)
	}
}
