// Package genres — серверный справочник жанров: канонический каталог
// (встроенный JSON), отдельная БД genres.sqlite с названиями и алиасами,
// сопоставление сырых значений жанров с каноническими ID и фоновый пересчёт
// связей публикаций после правок алиасов.
package genres

import (
	"embed"
	"encoding/json"
	"fmt"
	"sync"
)

//go:embed catalog/genres.json
var catalogFiles embed.FS

// Catalog — канонический справочник жанров из JSON.
type Catalog struct {
	Version   int      `json:"version"`
	Languages []string `json:"languages"`
	Groups    []Group  `json:"groups"`
}

// Group — группа жанров. Только навигация: публикациям группы не назначаются.
type Group struct {
	ID     string            `json:"id"`
	Code   string            `json:"code"`
	Order  int               `json:"order"`
	Names  map[string]string `json:"names"`
	Genres []Genre           `json:"genres"`
}

// Genre — листовой жанр справочника.
type Genre struct {
	ID      string            `json:"id"`
	Code    string            `json:"code"`
	Order   int               `json:"order"`
	Names   map[string]string `json:"names"`
	Aliases []string          `json:"aliases,omitempty"`
}

var (
	catalogOnce    sync.Once
	catalogValue   Catalog
	catalogLoadErr error
)

// BuiltinCatalog возвращает разобранный встроенный справочник жанров.
func BuiltinCatalog() (Catalog, error) {
	catalogOnce.Do(func() {
		encoded, err := catalogFiles.ReadFile("catalog/genres.json")
		if err != nil {
			catalogLoadErr = fmt.Errorf("read embedded genre catalog: %w", err)
			return
		}
		if err := json.Unmarshal(encoded, &catalogValue); err != nil {
			catalogLoadErr = fmt.Errorf("parse embedded genre catalog: %w", err)
		}
	})
	return catalogValue, catalogLoadErr
}
