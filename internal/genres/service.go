package genres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
)

// Ошибки доменного слоя справочника; HTTP-слой мапит их в статусы.
var (
	ErrNotFound   = errors.New("genre resource not found")
	ErrConflict   = errors.New("genre resource conflict")
	ErrValidation = errors.New("genre validation error")
)

// Service — справочник жанров поверх genres.sqlite + доступ к каталогу
// (catalog.sqlite) для сырых значений, бэкфилла и пересчёта связей.
type Service struct {
	db        *sqlite.DB
	catalogDB *sqlite.DB
	logger    *slog.Logger

	mu        sync.RWMutex
	ids       map[string]string // Normalize(id) -> id
	aliases   map[string]string // Normalize(alias) -> genre id
	languages []string

	indexUpdater func(ctx context.Context, publicationIDs []uuid.UUID) error
}

// NewService создаёт сервис и загружает кэш резолвера из genres.sqlite.
// catalogDB может быть nil — тогда недоступны сырые значения, бэкфилл и
// пересчёт (полезно в юнит-тестах одного справочника).
func NewService(db *sqlite.DB, catalogDB *sqlite.DB) (*Service, error) {
	if db == nil {
		return nil, errors.New("genres database is required")
	}
	service := &Service{
		db:        db,
		catalogDB: catalogDB,
		logger:    slog.Default().With("component", "genres"),
	}
	if err := service.ReloadCache(context.Background()); err != nil {
		return nil, err
	}
	return service, nil
}

// SetIndexUpdater задаёт колбэк обновления поисковых документов после
// пересчёта жанров публикаций (индекс обновляется батчами по ID).
func (service *Service) SetIndexUpdater(updater func(ctx context.Context, publicationIDs []uuid.UUID) error) {
	service.indexUpdater = updater
}

// ReloadCache перечитывает канонические ID и включённые алиасы в память.
func (service *Service) ReloadCache(ctx context.Context) error {
	ids := make(map[string]string)
	aliases := make(map[string]string)
	languages := make([]string, 0)

	rows, err := service.db.Reader().QueryContext(ctx, `SELECT id FROM genres`)
	if err != nil {
		return fmt.Errorf("load genre ids: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan genre id: %w", err)
		}
		ids[Normalize(id)] = id
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate genre ids: %w", err)
	}
	_ = rows.Close()

	rows, err = service.db.Reader().QueryContext(ctx, `
		SELECT alias_norm, genre_id FROM genre_aliases WHERE enabled = 1
	`)
	if err != nil {
		return fmt.Errorf("load genre aliases: %w", err)
	}
	for rows.Next() {
		var aliasNorm, genreID string
		if err := rows.Scan(&aliasNorm, &genreID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan genre alias: %w", err)
		}
		if _, known := ids[Normalize(genreID)]; known {
			aliases[aliasNorm] = genreID
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate genre aliases: %w", err)
	}
	_ = rows.Close()

	seenLang := make(map[string]struct{})
	rows, err = service.db.Reader().QueryContext(ctx, `SELECT DISTINCT lang FROM genre_names ORDER BY lang`)
	if err != nil {
		return fmt.Errorf("load genre languages: %w", err)
	}
	for rows.Next() {
		var lang string
		if err := rows.Scan(&lang); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan genre language: %w", err)
		}
		if _, ok := seenLang[lang]; !ok {
			seenLang[lang] = struct{}{}
			languages = append(languages, lang)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate genre languages: %w", err)
	}
	_ = rows.Close()

	service.mu.Lock()
	service.ids = ids
	service.aliases = aliases
	service.languages = languages
	service.mu.Unlock()
	return nil
}

// Resolve возвращает канонический ID жанра для значения (ID, код или
// включённый алиас). Реализует интерфейс резолвера хранилища публикаций.
func (service *Service) Resolve(value string) (string, bool) {
	key := Normalize(value)
	if key == "" {
		return "", false
	}
	service.mu.RLock()
	defer service.mu.RUnlock()
	if id, ok := service.ids[key]; ok {
		return id, true
	}
	id, ok := service.aliases[key]
	return id, ok
}

// Dictionary — публичный справочник для API/UI и будущего OPDS.
type Dictionary struct {
	Languages []string          `json:"languages"`
	Groups    []DictionaryGroup `json:"groups"`
}

// DictionaryGroup — группа справочника с локализованными названиями.
type DictionaryGroup struct {
	ID     string            `json:"id"`
	Names  map[string]string `json:"names"`
	Genres []DictionaryGenre `json:"genres"`
}

// DictionaryGenre — листовой жанр с локализованными названиями.
type DictionaryGenre struct {
	ID    string            `json:"id"`
	Names map[string]string `json:"names"`
}

// GetDictionary возвращает дерево групп и жанров со всеми языковыми
// названиями из БД.
func (service *Service) GetDictionary(ctx context.Context) (Dictionary, error) {
	names := make(map[string]map[string]string) // entity_type + "\x00" + id -> lang -> name
	rows, err := service.db.Reader().QueryContext(ctx, `SELECT entity_type, entity_id, lang, name FROM genre_names`)
	if err != nil {
		return Dictionary{}, fmt.Errorf("query genre names: %w", err)
	}
	for rows.Next() {
		var entityType, entityID, lang, name string
		if err := rows.Scan(&entityType, &entityID, &lang, &name); err != nil {
			_ = rows.Close()
			return Dictionary{}, fmt.Errorf("scan genre name: %w", err)
		}
		key := entityType + "\x00" + entityID
		if names[key] == nil {
			names[key] = make(map[string]string)
		}
		names[key][lang] = name
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return Dictionary{}, fmt.Errorf("iterate genre names: %w", err)
	}
	_ = rows.Close()

	groupRows, err := service.db.Reader().QueryContext(ctx, `
		SELECT id FROM genre_groups ORDER BY sort_order, id
	`)
	if err != nil {
		return Dictionary{}, fmt.Errorf("query genre groups: %w", err)
	}
	groups := make([]DictionaryGroup, 0)
	groupIndex := make(map[string]int)
	for groupRows.Next() {
		var id string
		if err := groupRows.Scan(&id); err != nil {
			_ = groupRows.Close()
			return Dictionary{}, fmt.Errorf("scan genre group: %w", err)
		}
		groupIndex[id] = len(groups)
		groups = append(groups, DictionaryGroup{
			ID:     id,
			Names:  names["group\x00"+id],
			Genres: make([]DictionaryGenre, 0),
		})
	}
	if err := groupRows.Err(); err != nil {
		_ = groupRows.Close()
		return Dictionary{}, fmt.Errorf("iterate genre groups: %w", err)
	}
	_ = groupRows.Close()

	genreRows, err := service.db.Reader().QueryContext(ctx, `
		SELECT id, group_id FROM genres ORDER BY group_id, sort_order, id
	`)
	if err != nil {
		return Dictionary{}, fmt.Errorf("query genres: %w", err)
	}
	for genreRows.Next() {
		var id, groupID string
		if err := genreRows.Scan(&id, &groupID); err != nil {
			_ = genreRows.Close()
			return Dictionary{}, fmt.Errorf("scan genre: %w", err)
		}
		index, ok := groupIndex[groupID]
		if !ok {
			continue
		}
		groups[index].Genres = append(groups[index].Genres, DictionaryGenre{
			ID:    id,
			Names: names["genre\x00"+id],
		})
	}
	if err := genreRows.Err(); err != nil {
		_ = genreRows.Close()
		return Dictionary{}, fmt.Errorf("iterate genres: %w", err)
	}
	_ = genreRows.Close()

	return Dictionary{Languages: service.orderedLanguages(), Groups: groups}, nil
}

// orderedLanguages возвращает языки справочника: сначала языки встроенного
// каталога, затем остальные (например, добавленные администратором).
func (service *Service) orderedLanguages() []string {
	service.mu.RLock()
	languages := append([]string(nil), service.languages...)
	service.mu.RUnlock()
	if catalog, err := BuiltinCatalog(); err == nil {
		ordered := make([]string, 0, len(languages))
		for _, lang := range catalog.Languages {
			if slices.Contains(languages, lang) {
				ordered = append(ordered, lang)
				languages = slices.DeleteFunc(languages, func(item string) bool { return item == lang })
			}
		}
		languages = append(ordered, languages...)
	}
	return languages
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}

func trimSpace(value string) string { return strings.TrimSpace(value) }

func validateName(lang, name string) error {
	lang = strings.TrimSpace(lang)
	name = strings.TrimSpace(name)
	if lang == "" {
		return fmt.Errorf("%w: language is required", ErrValidation)
	}
	if name == "" {
		return fmt.Errorf("%w: name is required", ErrValidation)
	}
	if len(lang) > 35 {
		return fmt.Errorf("%w: language code is too long", ErrValidation)
	}
	if len(name) > 300 {
		return fmt.Errorf("%w: name is too long", ErrValidation)
	}
	return nil
}
