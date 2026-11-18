package metadata

import (
	"strings"
)

type Metadata struct {
	Title        string
	Authors      []string
	Language     string
	Genres       []string
	Keywords     []string
	Year         int
	Rating       int
	ISBN         string
	SeriesName   string
	SeriesNumber string
}

func (metadata *Metadata) normalize() {
	metadata.Title = strings.TrimSpace(metadata.Title)
	metadata.Language = strings.TrimSpace(metadata.Language)
	metadata.ISBN = strings.TrimSpace(metadata.ISBN)
	metadata.SeriesName = strings.TrimSpace(metadata.SeriesName)
	metadata.SeriesNumber = strings.TrimSpace(metadata.SeriesNumber)
	metadata.Authors = uniqueNonEmpty(metadata.Authors)
	metadata.Genres = uniqueNonEmpty(metadata.Genres)
	metadata.Keywords = uniqueNonEmpty(metadata.Keywords)
}

func uniqueNonEmpty(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
