package opds

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// opds2BookType — schema.org-тип книги в метаданных публикации OPDS 2.0.
const opds2BookType = "http://schema.org/Book"

type opds2Metadata struct {
	Title         string `json:"title"`
	Identifier    string `json:"identifier,omitempty"`
	Modified      string `json:"modified,omitempty"`
	Description   string `json:"description,omitempty"`
	NumberOfItems *int   `json:"numberOfItems,omitempty"`
	ItemsPerPage  int    `json:"itemsPerPage,omitempty"`
	CurrentPage   int    `json:"currentPage,omitempty"`
}

type opds2Availability struct {
	State string `json:"state"`
}

type opds2LinkProperties struct {
	Availability *opds2Availability `json:"availability,omitempty"`
}

type opds2Link struct {
	Href       string               `json:"href"`
	Rel        string               `json:"rel,omitempty"`
	Type       string               `json:"type,omitempty"`
	Title      string               `json:"title,omitempty"`
	Templated  bool                 `json:"templated,omitempty"`
	Size       int64                `json:"size,omitempty"`
	Properties *opds2LinkProperties `json:"properties,omitempty"`
}

type opds2Facet struct {
	Metadata opds2Metadata `json:"metadata"`
	Links    []opds2Link   `json:"links"`
}

type opds2Feed struct {
	Metadata     opds2Metadata       `json:"metadata"`
	Links        []opds2Link         `json:"links"`
	Navigation   *[]opds2Link        `json:"navigation,omitempty"`
	Publications *[]opds2Publication `json:"publications,omitempty"`
	Facets       []opds2Facet        `json:"facets,omitempty"`
}

type opds2Contributor struct {
	Name  string      `json:"name"`
	Links []opds2Link `json:"links,omitempty"`
}

type opds2Subject struct {
	Name string `json:"name"`
}

type opds2Series struct {
	Name     string  `json:"name"`
	Position float64 `json:"position,omitempty"`
}

type opds2BelongsTo struct {
	Series *opds2Series `json:"series,omitempty"`
}

type opds2PublicationMetadata struct {
	Type        string             `json:"@type,omitempty"`
	Title       string             `json:"title"`
	Identifier  string             `json:"identifier,omitempty"`
	Author      []opds2Contributor `json:"author,omitempty"`
	Language    string             `json:"language,omitempty"`
	Modified    string             `json:"modified,omitempty"`
	Description string             `json:"description,omitempty"`
	Subject     []opds2Subject     `json:"subject,omitempty"`
	BelongsTo   *opds2BelongsTo    `json:"belongsTo,omitempty"`
}

type opds2Publication struct {
	Metadata opds2PublicationMetadata `json:"metadata"`
	Links    []opds2Link              `json:"links"`
	Images   []opds2Link              `json:"images,omitempty"`
}

// formatOPDS2Time форматирует метку изменения для JSON-метаданных. Статическая
// эпоха (Unix 0) опускается, чтобы не выдавать искусственную дату 1970 года.
func formatOPDS2Time(value time.Time) string {
	if value.IsZero() || !value.After(time.Unix(0, 0)) {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func convertOPDS2Link(link Link) opds2Link {
	result := opds2Link{
		Href:      link.Href,
		Rel:       link.Rel,
		Type:      link.Type,
		Title:     link.Title,
		Templated: link.Templated,
	}
	if link.Size > 0 {
		result.Size = link.Size
	}
	if strings.HasPrefix(link.Rel, RelAcquisition) {
		result.Properties = &opds2LinkProperties{
			Availability: &opds2Availability{State: "available"},
		}
	}
	return result
}

// RenderJSONFeed рендерит ленту в OPDS 2.0 JSON (application/opds+json).
func RenderJSONFeed(feed Feed) ([]byte, error) {
	links := make([]opds2Link, 0, len(feed.Links))
	facetsByGroup := make(map[string]*opds2Facet)
	var facets []opds2Facet
	for _, link := range feed.Links {
		if link.Rel == RelFacet {
			group, ok := facetsByGroup[link.FacetGroup]
			if !ok {
				facets = append(facets, opds2Facet{Metadata: opds2Metadata{Title: link.FacetGroup}})
				group = &facets[len(facets)-1]
				facetsByGroup[link.FacetGroup] = group
			}
			item := convertOPDS2Link(link)
			// В OPDS 2.0 §2.4 активный фасет помечается rel="self",
			// а у остальных ссылок группы rel отсутствует.
			item.Rel = ""
			if link.ActiveFacet {
				item.Rel = RelSelf
			}
			group.Links = append(group.Links, item)
			continue
		}
		links = append(links, convertOPDS2Link(link))
	}

	result := opds2Feed{
		Metadata: opds2Metadata{
			Title:         feed.Title,
			Identifier:    feed.ID,
			Modified:      formatOPDS2Time(feed.Updated),
			NumberOfItems: feed.TotalResults,
			ItemsPerPage:  feed.ItemsPerPage,
			CurrentPage:   feed.CurrentPage,
		},
		Links:  links,
		Facets: facets,
	}

	if feed.Kind == FeedKindNavigation {
		navigation := make([]opds2Link, 0, len(feed.Entries))
		for _, entry := range feed.Entries {
			for _, link := range entry.Links {
				item := convertOPDS2Link(link)
				if item.Title == "" {
					item.Title = entry.Title
				}
				navigation = append(navigation, item)
				break
			}
		}
		result.Navigation = &navigation
	} else {
		publications := make([]opds2Publication, 0, len(feed.Entries))
		for _, entry := range feed.Entries {
			publications = append(publications, convertOPDS2Publication(entry))
		}
		result.Publications = &publications
	}

	return marshalOPDS2JSON(result)
}

// RenderJSONPublication рендерит полную запись публикации OPDS 2.0
// (application/opds-publication+json).
func RenderJSONPublication(entry Entry) ([]byte, error) {
	return marshalOPDS2JSON(convertOPDS2Publication(entry))
}

// marshalOPDS2JSON кодирует JSON без HTML-экранирования &, < и >: в URI
// фасетов и метаданных они встречаются часто и хуже читаются в виде \u00XX.
func marshalOPDS2JSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func convertOPDS2Publication(entry Entry) opds2Publication {
	metadata := opds2PublicationMetadata{
		Type:        opds2BookType,
		Title:       entry.Title,
		Identifier:  entry.ID,
		Language:    entry.Language,
		Modified:    formatOPDS2Time(entry.Updated),
		Description: entry.Summary,
	}
	for _, author := range entry.Authors {
		if strings.TrimSpace(author.Name) == "" {
			continue
		}
		contributor := opds2Contributor{Name: author.Name}
		if author.URI != "" {
			contributor.Links = []opds2Link{{Href: author.URI, Type: MediaTypeOPDS2Feed}}
		}
		metadata.Author = append(metadata.Author, contributor)
	}
	for _, category := range entry.Categories {
		if category.Scheme != "urn:bookcatalog:genre" {
			continue
		}
		label := category.Label
		if label == "" {
			label = category.Term
		}
		if label != "" {
			metadata.Subject = append(metadata.Subject, opds2Subject{Name: label})
		}
	}
	if entry.SeriesName != "" {
		series := &opds2Series{Name: entry.SeriesName}
		if position, err := strconv.ParseFloat(strings.TrimSpace(entry.SeriesNum), 64); err == nil && position > 0 {
			series.Position = position
		}
		metadata.BelongsTo = &opds2BelongsTo{Series: series}
	}

	links := make([]opds2Link, 0, len(entry.Links))
	var images []opds2Link
	seenImages := make(map[string]struct{})
	for _, link := range entry.Links {
		switch link.Rel {
		case RelImage, RelImageThumbnail:
			if _, seen := seenImages[link.Href]; seen {
				continue
			}
			seenImages[link.Href] = struct{}{}
			images = append(images, opds2Link{Href: link.Href, Type: "image/jpeg"})
		case RelLegacyCover, RelLegacyThumbnail:
			// Устаревшие ссылки CoolReader нужны только в OPDS 1.2.
			continue
		default:
			links = append(links, convertOPDS2Link(link))
		}
	}
	return opds2Publication{
		Metadata: metadata,
		Links:    links,
		Images:   images,
	}
}
