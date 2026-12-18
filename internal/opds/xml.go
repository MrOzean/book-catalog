package opds

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

const (
	xmlnsAtom       = "http://www.w3.org/2005/Atom"
	xmlnsDC         = "http://purl.org/dc/terms/"
	xmlnsOPDS       = "http://opds-spec.org/2010/catalog"
	xmlnsOpenSearch = "http://a9.com/-/spec/opensearch/1.1/"
)

func writeEscaped(b *bytes.Buffer, value string) {
	_ = xml.EscapeText(b, []byte(value))
}

func writeAttr(b *bytes.Buffer, name, value string) {
	if value == "" {
		return
	}
	b.WriteByte(' ')
	b.WriteString(name)
	b.WriteString(`="`)
	writeEscaped(b, value)
	b.WriteByte('"')
}

func writeLink(b *bytes.Buffer, prefix string, link Link) {
	b.WriteString(prefix)
	b.WriteString("<link")
	writeAttr(b, "rel", link.Rel)
	writeAttr(b, "href", link.Href)
	writeAttr(b, "type", link.Type)
	writeAttr(b, "title", link.Title)
	writeAttr(b, "opds:facetGroup", link.FacetGroup)
	if link.ActiveFacet {
		writeAttr(b, "opds:activeFacet", "true")
	}
	// Acquisition-ссылки в OPDS-лентах всегда доступны (перечисляем только
	// файлы с availability=available). Явный opds:availability заполняет
	// поле доступности в клиентах вроде Thorium.
	if strings.HasPrefix(link.Rel, RelAcquisition) {
		b.WriteString(">\n")
		b.WriteString(prefix)
		b.WriteString(`  <opds:availability state="available"/>` + "\n")
		b.WriteString(prefix)
		b.WriteString("</link>\n")
		return
	}
	b.WriteString("/>\n")
}

func writeEntryBody(b *bytes.Buffer, entry Entry) {
	b.WriteString("  <title>")
	writeEscaped(b, entry.Title)
	b.WriteString("</title>\n")
	b.WriteString("  <id>")
	writeEscaped(b, entry.ID)
	b.WriteString("</id>\n")
	updated := entry.Updated
	if updated.IsZero() {
		updated = time.Unix(0, 0).UTC()
	}
	b.WriteString("  <updated>" + updated.UTC().Format(time.RFC3339) + "</updated>\n")
	for _, author := range entry.Authors {
		b.WriteString("  <author><name>")
		writeEscaped(b, author.Name)
		b.WriteString("</name>")
		if author.URI != "" {
			b.WriteString("<uri>")
			writeEscaped(b, author.URI)
			b.WriteString("</uri>")
		}
		b.WriteString("</author>\n")
	}
	if entry.Language != "" {
		b.WriteString("  <dc:language>")
		writeEscaped(b, entry.Language)
		b.WriteString("</dc:language>\n")
	}
	if entry.Year > 0 {
		b.WriteString(fmt.Sprintf("  <dc:issued>%d</dc:issued>\n", entry.Year))
	}
	for _, category := range entry.Categories {
		b.WriteString("  <category")
		writeAttr(b, "scheme", category.Scheme)
		writeAttr(b, "term", category.Term)
		writeAttr(b, "label", category.Label)
		b.WriteString("/>\n")
	}
	if entry.Summary != "" {
		b.WriteString("  <summary type=\"text\">")
		writeEscaped(b, entry.Summary)
		b.WriteString("</summary>\n")
	}
	for _, link := range entry.Links {
		writeLink(b, "  ", link)
	}
}

// RenderFeed рендерит ленту в Atom/OPDS 1.2 XML.
func RenderFeed(feed Feed) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<feed xmlns="` + xmlnsAtom + `" xmlns:dc="` + xmlnsDC + `" xmlns:opds="` + xmlnsOPDS + `" xmlns:opensearch="` + xmlnsOpenSearch + `" xmlns:thr="http://purl.org/syndication/thread/1.0">` + "\n")
	b.WriteString("  <title>")
	writeEscaped(&b, feed.Title)
	b.WriteString("</title>\n")
	b.WriteString("  <id>")
	writeEscaped(&b, feed.ID)
	b.WriteString("</id>\n")
	updated := feed.Updated
	if updated.IsZero() {
		updated = time.Unix(0, 0).UTC()
	}
	b.WriteString("  <updated>" + updated.UTC().Format(time.RFC3339) + "</updated>\n")
	b.WriteString("  <author><name>Book Catalog</name></author>\n")
	if feed.TotalResults != nil {
		b.WriteString(fmt.Sprintf("  <opensearch:totalResults>%d</opensearch:totalResults>\n", *feed.TotalResults))
	}
	if feed.ItemsPerPage > 0 {
		b.WriteString(fmt.Sprintf("  <opensearch:itemsPerPage>%d</opensearch:itemsPerPage>\n", feed.ItemsPerPage))
	}
	for _, link := range feed.Links {
		writeLink(&b, "  ", link)
	}
	for _, entry := range feed.Entries {
		b.WriteString("  <entry>\n")
		writeEntryBody(&b, entry)
		b.WriteString("  </entry>\n")
	}
	b.WriteString("</feed>\n")
	return b.Bytes(), nil
}

// RenderEntry рендерит отдельную полную запись публикации.
func RenderEntry(entry Entry) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<entry xmlns="` + xmlnsAtom + `" xmlns:dc="` + xmlnsDC + `" xmlns:opds="` + xmlnsOPDS + `" xmlns:thr="http://purl.org/syndication/thread/1.0">` + "\n")
	writeEntryBody(&b, entry)
	b.WriteString("</entry>\n")
	return b.Bytes(), nil
}

// RenderOpenSearch рендерит OpenSearch description для OPDS 1.2.
func RenderOpenSearch(shortName, description, searchTemplate string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">` + "\n")
	b.WriteString("  <ShortName>")
	writeEscaped(&b, shortName)
	b.WriteString("</ShortName>\n")
	b.WriteString("  <Description>")
	writeEscaped(&b, description)
	b.WriteString("</Description>\n")
	b.WriteString("  <InputEncoding>UTF-8</InputEncoding>\n")
	b.WriteString("  <OutputEncoding>UTF-8</OutputEncoding>\n")
	b.WriteString("  <Url")
	writeAttr(&b, "type", strings.TrimSpace(MediaTypeAcquisition))
	writeAttr(&b, "template", searchTemplate)
	b.WriteString(` xmlns:atom="` + xmlnsAtom + `"/>` + "\n")
	b.WriteString("</OpenSearchDescription>\n")
	return b.Bytes()
}
