package metadata

import (
	"log/slog"
	"strings"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "metadata") }

// Metadata — нормализованные метаданные книги, извлечённые из файла (FB2/EPUB)
// и используемые при импорте для заполнения карточки публикации.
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
	// Annotation — аннотация книги простым текстом (без разметки),
	// урезанная до maxAnnotationLength.
	Annotation string
}

// normalize приводит метаданные к каноническому виду: обрезает пробелы
// по краям скалярных полей и убирает пустые значения и дубликаты
// (без учёта регистра) из списков.
func (metadata *Metadata) normalize() {
	metadata.Title = strings.TrimSpace(metadata.Title)
	// Код языка хранится в нижнем регистре: в файлах встречается "RU"/"En",
	// а фильтры каталога регистрозависимы.
	metadata.Language = strings.ToLower(strings.TrimSpace(metadata.Language))
	metadata.ISBN = strings.TrimSpace(metadata.ISBN)
	metadata.SeriesName = strings.TrimSpace(metadata.SeriesName)
	metadata.SeriesNumber = strings.TrimSpace(metadata.SeriesNumber)
	metadata.Annotation = strings.TrimSpace(metadata.Annotation)
	metadata.Authors = uniqueNonEmpty(metadata.Authors)
	metadata.Genres = uniqueNonEmpty(metadata.Genres)
	metadata.Keywords = uniqueNonEmpty(metadata.Keywords)
}

// uniqueNonEmpty возвращает непустые уникальные (без учёта регистра)
// значения, сохраняя порядок первого появления.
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

// firstNonEmpty возвращает первое непустое (после обрезки пробелов) значение.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
