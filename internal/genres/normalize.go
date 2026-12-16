package genres

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Normalize приводит значение жанра/алиаса к ключу сопоставления: Unicode
// NFKC, нижний регистр, ё→е, схлопывание пробелов (включая неразрывные).
// Одинаково используется при импорте, засеве справочника, фильтрах и
// админском API, чтобы ключи всегда совпадали.
func Normalize(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = norm.NFKC.String(value)
	value = strings.ToLower(value)
	value = strings.ReplaceAll(value, "ё", "е")
	value = strings.ReplaceAll(value, "\u00a0", " ")
	return strings.Join(strings.Fields(value), " ")
}

// BuiltinResolver — резолвер по встроенному справочнику без БД (алиасы из
// JSON). Используется как значение по умолчанию в хранилищах и тестах,
// где genres.sqlite не подключена; рабочий сервер подменяет его сервисом
// на genres.sqlite.
type BuiltinResolver struct {
	ids   map[string]string
	alias map[string]string
}

// NewBuiltinResolver строит резолвер из встроенного каталога.
func NewBuiltinResolver() *BuiltinResolver {
	resolver := &BuiltinResolver{
		ids:   make(map[string]string),
		alias: make(map[string]string),
	}
	catalog, err := BuiltinCatalog()
	if err != nil {
		return resolver
	}
	populateCatalogResolver(resolver.ids, resolver.alias, catalog)
	return resolver
}

func populateCatalogResolver(ids, aliases map[string]string, catalog Catalog) {
	for _, group := range catalog.Groups {
		for _, genre := range group.Genres {
			ids[Normalize(genre.ID)] = genre.ID
			if genre.Code != "" {
				ids[Normalize(genre.Code)] = genre.ID
			}
		}
	}
	for _, group := range catalog.Groups {
		for _, genre := range group.Genres {
			for _, alias := range genre.Aliases {
				key := Normalize(alias)
				if key == "" {
					continue
				}
				if _, exists := aliases[key]; !exists {
					aliases[key] = genre.ID
				}
			}
		}
	}
}

// Resolve возвращает канонический ID жанра для значения (ID, код или алиас).
func (resolver *BuiltinResolver) Resolve(value string) (string, bool) {
	key := Normalize(value)
	if key == "" {
		return "", false
	}
	if id, ok := resolver.ids[key]; ok {
		return id, true
	}
	id, ok := resolver.alias[key]
	return id, ok
}
