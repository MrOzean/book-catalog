package genres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Alias — сопоставление нормализованного значения жанра с каноническим ID.
type Alias struct {
	ID        string    `json:"id"`
	GenreID   string    `json:"genreId"`
	Alias     string    `json:"alias"`
	AliasNorm string    `json:"aliasNorm"`
	Origin    string    `json:"origin"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AliasQuery — параметры списка алиасов (админский API).
type AliasQuery struct {
	GenreID  string
	Search   string
	Origin   string
	Enabled  *bool
	Page     int
	PageSize int
}

// AliasPage — страница алиасов.
type AliasPage struct {
	Items    []Alias `json:"items"`
	Page     int     `json:"page"`
	PageSize int     `json:"pageSize"`
	HasMore  bool    `json:"hasMore"`
	Total    int     `json:"total"`
}

// UpdateAliasInput — частичное обновление алиаса.
type UpdateAliasInput struct {
	ID      string
	Alias   *string
	GenreID *string
	Enabled *bool
}

// RawGenre — нераспознанное сырое значение жанра и число публикаций.
type RawGenre struct {
	ID           int64  `json:"id"`
	Norm         string `json:"norm"`
	Display      string `json:"display"`
	Publications int64  `json:"publications"`
}

// RawGenreQuery — параметры списка сырых жанров.
type RawGenreQuery struct {
	Search    string
	LibraryID uuid.UUID
	Page      int
	PageSize  int
}

// RawGenrePage — страница сырых жанров.
type RawGenrePage struct {
	Items    []RawGenre `json:"items"`
	Page     int        `json:"page"`
	PageSize int        `json:"pageSize"`
	HasMore  bool       `json:"hasMore"`
	Total    int        `json:"total"`
}

// CreateGenreInput — создание пользовательского жанра.
type CreateGenreInput struct {
	ID      string            `json:"id"`
	GroupID string            `json:"groupId"`
	Order   int               `json:"order"`
	Names   map[string]string `json:"names"`
}

// UpdateGenreInput — обновление жанра/названий.
type UpdateGenreInput struct {
	ID          string            `json:"id"`
	GroupID     *string           `json:"groupId,omitempty"`
	Order       *int              `json:"order,omitempty"`
	Names       map[string]string `json:"names,omitempty"`
	RemoveNames []string          `json:"removeNames,omitempty"`
}

// GenreRecord — запись жанра для админского API.
type GenreRecord struct {
	ID      string            `json:"id"`
	GroupID string            `json:"groupId"`
	Order   int               `json:"order"`
	Origin  string            `json:"origin"`
	Names   map[string]string `json:"names"`
}

// AdminGroup — группа справочника для админского каталога.
type AdminGroup struct {
	ID     string            `json:"id"`
	Order  int               `json:"order"`
	Origin string            `json:"origin"`
	Names  map[string]string `json:"names"`
	Genres []GenreRecord     `json:"genres"`
}

// AdminCatalog — админский справочник жанров: группы и жанры с порядком,
// происхождением и всеми локализованными названиями.
type AdminCatalog struct {
	Languages []string     `json:"languages"`
	Groups    []AdminGroup `json:"groups"`
}

// GetAdminCatalog возвращает полный справочник для админского UI.
func (service *Service) GetAdminCatalog(ctx context.Context) (AdminCatalog, error) {
	names := make(map[string]map[string]string) // entity_type + "\x00" + id -> lang -> name
	rows, err := service.db.Reader().QueryContext(ctx, `SELECT entity_type, entity_id, lang, name FROM genre_names`)
	if err != nil {
		return AdminCatalog{}, fmt.Errorf("query genre names: %w", err)
	}
	for rows.Next() {
		var entityType, entityID, lang, name string
		if err := rows.Scan(&entityType, &entityID, &lang, &name); err != nil {
			_ = rows.Close()
			return AdminCatalog{}, fmt.Errorf("scan genre name: %w", err)
		}
		key := entityType + "\x00" + entityID
		if names[key] == nil {
			names[key] = make(map[string]string)
		}
		names[key][lang] = name
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return AdminCatalog{}, fmt.Errorf("iterate genre names: %w", err)
	}
	_ = rows.Close()

	groupRows, err := service.db.Reader().QueryContext(ctx, `
		SELECT id, sort_order, origin FROM genre_groups ORDER BY sort_order, id
	`)
	if err != nil {
		return AdminCatalog{}, fmt.Errorf("query genre groups: %w", err)
	}
	groups := make([]AdminGroup, 0)
	groupIndex := make(map[string]int)
	for groupRows.Next() {
		var group AdminGroup
		if err := groupRows.Scan(&group.ID, &group.Order, &group.Origin); err != nil {
			_ = groupRows.Close()
			return AdminCatalog{}, fmt.Errorf("scan genre group: %w", err)
		}
		if group.Names = names["group\x00"+group.ID]; group.Names == nil {
			group.Names = map[string]string{}
		}
		group.Genres = make([]GenreRecord, 0)
		groupIndex[group.ID] = len(groups)
		groups = append(groups, group)
	}
	if err := groupRows.Err(); err != nil {
		_ = groupRows.Close()
		return AdminCatalog{}, fmt.Errorf("iterate genre groups: %w", err)
	}
	_ = groupRows.Close()

	genreRows, err := service.db.Reader().QueryContext(ctx, `
		SELECT id, group_id, sort_order, origin FROM genres ORDER BY group_id, sort_order, id
	`)
	if err != nil {
		return AdminCatalog{}, fmt.Errorf("query genres: %w", err)
	}
	for genreRows.Next() {
		var genre GenreRecord
		if err := genreRows.Scan(&genre.ID, &genre.GroupID, &genre.Order, &genre.Origin); err != nil {
			_ = genreRows.Close()
			return AdminCatalog{}, fmt.Errorf("scan genre: %w", err)
		}
		index, ok := groupIndex[genre.GroupID]
		if !ok {
			continue
		}
		genre.Names = names["genre\x00"+genre.ID]
		if genre.Names == nil {
			genre.Names = map[string]string{}
		}
		groups[index].Genres = append(groups[index].Genres, genre)
	}
	if err := genreRows.Err(); err != nil {
		_ = genreRows.Close()
		return AdminCatalog{}, fmt.Errorf("iterate genres: %w", err)
	}
	_ = genreRows.Close()
	return AdminCatalog{Languages: service.orderedLanguages(), Groups: groups}, nil
}

// GroupRecord — запись группы жанров для админского API.
type GroupRecord struct {
	ID     string            `json:"id"`
	Order  int               `json:"order"`
	Origin string            `json:"origin"`
	Names  map[string]string `json:"names"`
}

// CreateGroupInput — создание пользовательской группы жанров.
type CreateGroupInput struct {
	ID    string            `json:"id"`
	Order int               `json:"order"`
	Names map[string]string `json:"names"`
}

// UpdateGroupInput — обновление порядка и названий группы.
type UpdateGroupInput struct {
	ID          string            `json:"id"`
	Order       *int              `json:"order,omitempty"`
	Names       map[string]string `json:"names,omitempty"`
	RemoveNames []string          `json:"removeNames,omitempty"`
}

// CreateGroup создаёт пользовательскую группу жанров (навигация).
func (service *Service) CreateGroup(ctx context.Context, input CreateGroupInput) (GroupRecord, error) {
	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		return GroupRecord{}, fmt.Errorf("%w: id is required", ErrValidation)
	}
	if len(input.Names) == 0 {
		return GroupRecord{}, fmt.Errorf("%w: at least one localized name is required", ErrValidation)
	}
	if err := service.ensureGroupIDFree(ctx, input.ID); err != nil {
		return GroupRecord{}, err
	}
	for lang, name := range input.Names {
		if err := validateName(lang, name); err != nil {
			return GroupRecord{}, err
		}
	}
	now := formatTime(time.Now().UTC())
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return GroupRecord{}, fmt.Errorf("begin create genre group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO genre_groups (id, sort_order, origin, created_at, updated_at)
		VALUES (?, ?, 'custom', ?, ?)
	`, input.ID, input.Order, now, now); err != nil {
		return GroupRecord{}, fmt.Errorf("insert genre group: %w", err)
	}
	for lang, name := range input.Names {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genre_names (entity_type, entity_id, lang, name)
			VALUES ('group', ?, ?, ?)
			ON CONFLICT (entity_type, entity_id, lang) DO UPDATE SET name = excluded.name
		`, input.ID, lang, strings.TrimSpace(name)); err != nil {
			return GroupRecord{}, fmt.Errorf("insert genre group name: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return GroupRecord{}, fmt.Errorf("commit create genre group: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return GroupRecord{}, err
	}
	return service.getGroupRecord(ctx, input.ID)
}

func (service *Service) ensureGroupIDFree(ctx context.Context, id string) error {
	var existing string
	err := service.db.Reader().QueryRowContext(ctx,
		`SELECT id FROM genre_groups WHERE id = ?`, id,
	).Scan(&existing)
	if err == nil {
		return fmt.Errorf("%w: genre group %q already exists", ErrConflict, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check genre group uniqueness: %w", err)
	}
	return nil
}

// UpdateGroup обновляет порядок и локализованные названия группы.
func (service *Service) UpdateGroup(ctx context.Context, input UpdateGroupInput) (GroupRecord, error) {
	input.ID = strings.TrimSpace(input.ID)
	current, err := service.getGroupRecord(ctx, input.ID)
	if err != nil {
		return GroupRecord{}, err
	}
	if input.Order != nil {
		current.Order = *input.Order
	}
	for lang, name := range input.Names {
		if err := validateName(lang, name); err != nil {
			return GroupRecord{}, err
		}
	}
	removed := removableLanguages(input.Names, input.RemoveNames)
	if err := ensureNamesRemain(remainingNames(current.Names, input.Names, removed)); err != nil {
		return GroupRecord{}, err
	}
	now := formatTime(time.Now().UTC())
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return GroupRecord{}, fmt.Errorf("begin update genre group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		UPDATE genre_groups SET sort_order = ?, updated_at = ? WHERE id = ?
	`, current.Order, now, input.ID); err != nil {
		return GroupRecord{}, fmt.Errorf("update genre group: %w", err)
	}
	for lang := range removed {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM genre_names WHERE entity_type = 'group' AND entity_id = ? AND lang = ?
		`, input.ID, lang); err != nil {
			return GroupRecord{}, fmt.Errorf("delete genre group name: %w", err)
		}
	}
	for lang, name := range input.Names {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genre_names (entity_type, entity_id, lang, name)
			VALUES ('group', ?, ?, ?)
			ON CONFLICT (entity_type, entity_id, lang) DO UPDATE SET name = excluded.name
		`, input.ID, lang, strings.TrimSpace(name)); err != nil {
			return GroupRecord{}, fmt.Errorf("update genre group name: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return GroupRecord{}, fmt.Errorf("commit update genre group: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return GroupRecord{}, err
	}
	return service.getGroupRecord(ctx, input.ID)
}

// DeleteGroup удаляет пользовательскую группу, только если в ней нет жанров.
func (service *Service) DeleteGroup(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	record, err := service.getGroupRecord(ctx, id)
	if err != nil {
		return err
	}
	if record.Origin != "custom" {
		return fmt.Errorf("%w: builtin genre group cannot be deleted", ErrValidation)
	}
	var count int
	if err := service.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM genres WHERE group_id = ?`, id,
	).Scan(&count); err != nil {
		return fmt.Errorf("count genres in group: %w", err)
	}
	if count > 0 {
		return fmt.Errorf("%w: genre group is not empty (%d genres)", ErrConflict, count)
	}
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete genre group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM genre_names WHERE entity_type = 'group' AND entity_id = ?
	`, id); err != nil {
		return fmt.Errorf("delete genre group names: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM genre_groups WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete genre group: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete genre group: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return err
	}
	return nil
}

func (service *Service) getGroupRecord(ctx context.Context, id string) (GroupRecord, error) {
	var record GroupRecord
	err := service.db.Reader().QueryRowContext(ctx, `
		SELECT id, sort_order, origin FROM genre_groups WHERE id = ?
	`, id).Scan(&record.ID, &record.Order, &record.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		return GroupRecord{}, fmt.Errorf("%w: genre group %q", ErrNotFound, id)
	}
	if err != nil {
		return GroupRecord{}, fmt.Errorf("get genre group: %w", err)
	}
	record.Names = make(map[string]string)
	rows, err := service.db.Reader().QueryContext(ctx, `
		SELECT lang, name FROM genre_names WHERE entity_type = 'group' AND entity_id = ?
	`, id)
	if err != nil {
		return GroupRecord{}, fmt.Errorf("query genre group names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var lang, name string
		if err := rows.Scan(&lang, &name); err != nil {
			return GroupRecord{}, fmt.Errorf("scan genre group name: %w", err)
		}
		record.Names[lang] = name
	}
	if err := rows.Err(); err != nil {
		return GroupRecord{}, fmt.Errorf("iterate genre group names: %w", err)
	}
	return record, nil
}

// ListAliases возвращает страницу алиасов с фильтрами.
func (service *Service) ListAliases(ctx context.Context, query AliasQuery) (AliasPage, error) {
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 50
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	where := strings.Builder{}
	where.WriteString("WHERE 1 = 1")
	args := make([]any, 0, 4)
	if genreID := strings.TrimSpace(query.GenreID); genreID != "" {
		where.WriteString(" AND genre_id = ?")
		args = append(args, genreID)
	}
	if search := Normalize(query.Search); search != "" {
		where.WriteString(` AND alias_norm LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(search)+"%")
	}
	if origin := strings.TrimSpace(query.Origin); origin != "" {
		if origin != "builtin" && origin != "custom" {
			return AliasPage{}, fmt.Errorf("%w: origin must be builtin or custom", ErrValidation)
		}
		where.WriteString(" AND origin = ?")
		args = append(args, origin)
	}
	if query.Enabled != nil {
		where.WriteString(" AND enabled = ?")
		if *query.Enabled {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	var total int
	if err := service.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM genre_aliases `+where.String(), args...,
	).Scan(&total); err != nil {
		return AliasPage{}, fmt.Errorf("count genre aliases: %w", err)
	}
	args = append(args, query.PageSize+1, (query.Page-1)*query.PageSize)
	rows, err := service.db.Reader().QueryContext(ctx, `
		SELECT id, genre_id, alias, alias_norm, origin, enabled, created_at, updated_at
		FROM genre_aliases `+where.String()+`
		ORDER BY alias_norm, id
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return AliasPage{}, fmt.Errorf("query genre aliases: %w", err)
	}
	defer rows.Close()
	aliases := make([]Alias, 0, query.PageSize)
	for rows.Next() {
		alias, err := scanAlias(rows)
		if err != nil {
			return AliasPage{}, err
		}
		aliases = append(aliases, alias)
	}
	if err := rows.Err(); err != nil {
		return AliasPage{}, fmt.Errorf("iterate genre aliases: %w", err)
	}
	hasMore := len(aliases) > query.PageSize
	if hasMore {
		aliases = aliases[:query.PageSize]
	}
	return AliasPage{Items: aliases, Page: query.Page, PageSize: query.PageSize, HasMore: hasMore, Total: total}, nil
}

func scanAlias(scanner interface{ Scan(dest ...any) error }) (Alias, error) {
	var alias Alias
	var id string
	var enabled int
	var createdAt, updatedAt string
	if err := scanner.Scan(&id, &alias.GenreID, &alias.Alias, &alias.AliasNorm, &alias.Origin, &enabled, &createdAt, &updatedAt); err != nil {
		return Alias{}, fmt.Errorf("scan genre alias: %w", err)
	}
	alias.ID = id
	alias.Enabled = enabled != 0
	var err error
	if alias.CreatedAt, err = parseTime(createdAt); err != nil {
		return Alias{}, fmt.Errorf("parse genre alias created_at: %w", err)
	}
	if alias.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return Alias{}, fmt.Errorf("parse genre alias updated_at: %w", err)
	}
	return alias, nil
}

func (service *Service) getAlias(ctx context.Context, id string) (Alias, error) {
	row := service.db.Reader().QueryRowContext(ctx, `
		SELECT id, genre_id, alias, alias_norm, origin, enabled, created_at, updated_at
		FROM genre_aliases WHERE id = ?
	`, id)
	alias, err := scanAlias(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Alias{}, fmt.Errorf("%w: alias", ErrNotFound)
	}
	if err != nil {
		return Alias{}, err
	}
	return alias, nil
}

func (service *Service) ensureGenreExists(ctx context.Context, genreID string) error {
	var exists int
	err := service.db.Reader().QueryRowContext(ctx, `SELECT 1 FROM genres WHERE id = ?`, genreID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: genre %q", ErrValidation, genreID)
	}
	if err != nil {
		return fmt.Errorf("check genre: %w", err)
	}
	return nil
}

// CreateAlias добавляет алиас и возвращает его и нормализованное значение
// для пересчёта публикаций.
func (service *Service) CreateAlias(ctx context.Context, alias, genreID string) (Alias, []string, error) {
	alias = strings.TrimSpace(alias)
	norm := Normalize(alias)
	if alias == "" || norm == "" {
		return Alias{}, nil, fmt.Errorf("%w: alias is required", ErrValidation)
	}
	genreID = strings.TrimSpace(genreID)
	if err := service.ensureGenreExists(ctx, genreID); err != nil {
		return Alias{}, nil, err
	}
	var existingID string
	err := service.db.Reader().QueryRowContext(ctx, `SELECT id FROM genre_aliases WHERE alias_norm = ?`, norm).Scan(&existingID)
	if err == nil {
		return Alias{}, nil, fmt.Errorf("%w: alias %q already exists (id %s)", ErrConflict, alias, existingID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Alias{}, nil, fmt.Errorf("check alias uniqueness: %w", err)
	}
	newID, err := uuid.NewV7()
	if err != nil {
		return Alias{}, nil, fmt.Errorf("generate alias id: %w", err)
	}
	id := newID.String()
	now := formatTime(time.Now().UTC())
	if _, err := service.db.Writer().ExecContext(ctx, `
		INSERT INTO genre_aliases (id, genre_id, alias, alias_norm, origin, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'custom', 1, ?, ?)
	`, id, genreID, alias, norm, now, now); err != nil {
		return Alias{}, nil, fmt.Errorf("insert alias: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return Alias{}, nil, err
	}
	created, err := service.getAlias(ctx, id)
	if err != nil {
		return Alias{}, nil, err
	}
	return created, []string{norm}, nil
}

// UpdateAlias меняет алиас/жанр/включённость. Возвращает обновлённую запись
// и все затронутые нормализованные значения (старое и новое).
func (service *Service) UpdateAlias(ctx context.Context, input UpdateAliasInput) (Alias, []string, error) {
	current, err := service.getAlias(ctx, input.ID)
	if err != nil {
		return Alias{}, nil, err
	}
	next := current
	if input.Alias != nil {
		next.Alias = strings.TrimSpace(*input.Alias)
		next.AliasNorm = Normalize(next.Alias)
		if next.Alias == "" || next.AliasNorm == "" {
			return Alias{}, nil, fmt.Errorf("%w: alias is required", ErrValidation)
		}
	}
	if input.GenreID != nil {
		next.GenreID = strings.TrimSpace(*input.GenreID)
		if err := service.ensureGenreExists(ctx, next.GenreID); err != nil {
			return Alias{}, nil, err
		}
	}
	if input.Enabled != nil {
		next.Enabled = *input.Enabled
	}
	if next.AliasNorm != current.AliasNorm {
		var otherID string
		err := service.db.Reader().QueryRowContext(ctx,
			`SELECT id FROM genre_aliases WHERE alias_norm = ? AND id != ?`,
			next.AliasNorm, input.ID,
		).Scan(&otherID)
		if err == nil {
			return Alias{}, nil, fmt.Errorf("%w: alias %q already exists", ErrConflict, next.Alias)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Alias{}, nil, fmt.Errorf("check alias uniqueness: %w", err)
		}
	}
	enabled := 0
	if next.Enabled {
		enabled = 1
	}
	now := formatTime(time.Now().UTC())
	if _, err := service.db.Writer().ExecContext(ctx, `
		UPDATE genre_aliases
		SET genre_id = ?, alias = ?, alias_norm = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`, next.GenreID, next.Alias, next.AliasNorm, enabled, now, input.ID); err != nil {
		return Alias{}, nil, fmt.Errorf("update alias: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return Alias{}, nil, err
	}
	updated, err := service.getAlias(ctx, input.ID)
	if err != nil {
		return Alias{}, nil, err
	}
	affected := []string{current.AliasNorm}
	if next.AliasNorm != current.AliasNorm {
		affected = append(affected, next.AliasNorm)
	}
	return updated, affected, nil
}

// DeleteAlias удаляет пользовательский алиас или отключает встроенный
// (чтобы повторный засев из JSON не вернул его). Возвращает нормализованное
// значение для пересчёта публикаций.
func (service *Service) DeleteAlias(ctx context.Context, id string) ([]string, error) {
	current, err := service.getAlias(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Origin == "builtin" {
		now := formatTime(time.Now().UTC())
		if _, err := service.db.Writer().ExecContext(ctx, `
			UPDATE genre_aliases SET enabled = 0, updated_at = ? WHERE id = ?
		`, now, id); err != nil {
			return nil, fmt.Errorf("disable builtin alias: %w", err)
		}
	} else {
		if _, err := service.db.Writer().ExecContext(ctx, `DELETE FROM genre_aliases WHERE id = ?`, id); err != nil {
			return nil, fmt.Errorf("delete alias: %w", err)
		}
	}
	if err := service.ReloadCache(ctx); err != nil {
		return nil, err
	}
	return []string{current.AliasNorm}, nil
}

// ListRawGenres возвращает сырые значения с количеством активных публикаций.
func (service *Service) ListRawGenres(ctx context.Context, query RawGenreQuery) (RawGenrePage, error) {
	if service.catalogDB == nil {
		return RawGenrePage{}, fmt.Errorf("%w: catalog database is not configured", ErrValidation)
	}
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 50
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	where := strings.Builder{}
	where.WriteString("WHERE p.deleted = 0")
	args := make([]any, 0, 4)
	if query.LibraryID != uuid.Nil {
		where.WriteString(" AND p.library_id = ?")
		args = append(args, encodeUUIDBytes(query.LibraryID))
	}
	if search := Normalize(query.Search); search != "" {
		where.WriteString(` AND rg.norm LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(search)+"%")
	}
	baseFrom := `
		FROM raw_genres rg
		JOIN publication_raw_genres prg ON prg.raw_id = rg.id
		JOIN publications p ON p.id = prg.publication_id
	`
	var total int
	if err := service.catalogDB.Reader().QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT rg.id) `+baseFrom+where.String(), args...,
	).Scan(&total); err != nil {
		return RawGenrePage{}, fmt.Errorf("count raw genres: %w", err)
	}
	countArgs := append(append([]any(nil), args...), query.PageSize+1, (query.Page-1)*query.PageSize)
	rows, err := service.catalogDB.Reader().QueryContext(ctx, `
		SELECT rg.id, rg.norm, rg.display, COUNT(*)
		`+baseFrom+where.String()+`
		GROUP BY rg.id, rg.norm, rg.display
		ORDER BY COUNT(*) DESC, rg.display ASC, rg.id ASC
		LIMIT ? OFFSET ?
	`, countArgs...)
	if err != nil {
		return RawGenrePage{}, fmt.Errorf("query raw genres: %w", err)
	}
	defer rows.Close()
	items := make([]RawGenre, 0, query.PageSize)
	for rows.Next() {
		var item RawGenre
		if err := rows.Scan(&item.ID, &item.Norm, &item.Display, &item.Publications); err != nil {
			return RawGenrePage{}, fmt.Errorf("scan raw genre: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return RawGenrePage{}, fmt.Errorf("iterate raw genres: %w", err)
	}
	hasMore := len(items) > query.PageSize
	if hasMore {
		items = items[:query.PageSize]
	}
	return RawGenrePage{Items: items, Page: query.Page, PageSize: query.PageSize, HasMore: hasMore, Total: total}, nil
}

// AssignRawGenre назначает сырое значение на канонический жанр: создаёт
// новый алиас либо включает/перенаправляет существующий (например,
// отключённый встроенный). Возвращает алиас и затронутые нормализованные
// значения для пересчёта публикаций.
func (service *Service) AssignRawGenre(ctx context.Context, rawID int64, genreID string) (Alias, []string, error) {
	raw, err := service.GetRawGenre(ctx, rawID)
	if err != nil {
		return Alias{}, nil, err
	}
	genreID = strings.TrimSpace(genreID)
	if err := service.ensureGenreExists(ctx, genreID); err != nil {
		return Alias{}, nil, err
	}
	var existingID string
	err = service.db.Reader().QueryRowContext(ctx,
		`SELECT id FROM genre_aliases WHERE alias_norm = ?`, raw.Norm,
	).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.CreateAlias(ctx, raw.Display, genreID)
	}
	if err != nil {
		return Alias{}, nil, fmt.Errorf("check alias uniqueness: %w", err)
	}
	enabled := true
	display := raw.Display
	updated, affected, err := service.UpdateAlias(ctx, UpdateAliasInput{
		ID:      existingID,
		Alias:   &display,
		GenreID: &genreID,
		Enabled: &enabled,
	})
	if err != nil {
		return Alias{}, nil, err
	}
	return updated, append(affected, raw.Norm), nil
}

// AssignRawGenres назначает несколько сырых значений на один жанр.
// Сначала проверяет жанр и существование всех сырых значений, чтобы не
// применять назначение частично при ошибке валидации.
func (service *Service) AssignRawGenres(ctx context.Context, rawIDs []int64, genreID string) (int, []string, error) {
	if len(rawIDs) == 0 || len(rawIDs) > 100 {
		return 0, nil, fmt.Errorf("%w: rawIds must contain from 1 to 100 items", ErrValidation)
	}
	genreID = strings.TrimSpace(genreID)
	if genreID == "" {
		return 0, nil, fmt.Errorf("%w: genreId is required", ErrValidation)
	}
	if err := service.ensureGenreExists(ctx, genreID); err != nil {
		return 0, nil, err
	}
	for _, rawID := range rawIDs {
		if _, err := service.GetRawGenre(ctx, rawID); err != nil {
			return 0, nil, err
		}
	}
	norms := make([]string, 0, len(rawIDs))
	for _, rawID := range rawIDs {
		_, affected, err := service.AssignRawGenre(ctx, rawID, genreID)
		if err != nil {
			return 0, nil, err
		}
		norms = append(norms, affected...)
	}
	return len(rawIDs), norms, nil
}

// GetRawGenre возвращает сырое значение по ID.
func (service *Service) GetRawGenre(ctx context.Context, id int64) (RawGenre, error) {
	if service.catalogDB == nil {
		return RawGenre{}, fmt.Errorf("%w: catalog database is not configured", ErrValidation)
	}
	var item RawGenre
	err := service.catalogDB.Reader().QueryRowContext(ctx, `
		SELECT rg.id, rg.norm, rg.display,
			(SELECT COUNT(*) FROM publication_raw_genres prg
			 JOIN publications p ON p.id = prg.publication_id AND p.deleted = 0
			 WHERE prg.raw_id = rg.id)
		FROM raw_genres rg WHERE rg.id = ?
	`, id).Scan(&item.ID, &item.Norm, &item.Display, &item.Publications)
	if errors.Is(err, sql.ErrNoRows) {
		return RawGenre{}, fmt.Errorf("%w: raw genre", ErrNotFound)
	}
	if err != nil {
		return RawGenre{}, fmt.Errorf("get raw genre: %w", err)
	}
	return item, nil
}

// CreateGenre создаёт пользовательский листовой жанр.
func (service *Service) CreateGenre(ctx context.Context, input CreateGenreInput) (GenreRecord, error) {
	input.ID = strings.TrimSpace(input.ID)
	input.GroupID = strings.TrimSpace(input.GroupID)
	if input.ID == "" {
		return GenreRecord{}, fmt.Errorf("%w: id is required", ErrValidation)
	}
	if input.GroupID == "" {
		return GenreRecord{}, fmt.Errorf("%w: groupId is required", ErrValidation)
	}
	if len(input.Names) == 0 {
		return GenreRecord{}, fmt.Errorf("%w: at least one localized name is required", ErrValidation)
	}
	var groupExists int
	err := service.db.Reader().QueryRowContext(ctx, `SELECT 1 FROM genre_groups WHERE id = ?`, input.GroupID).Scan(&groupExists)
	if errors.Is(err, sql.ErrNoRows) {
		return GenreRecord{}, fmt.Errorf("%w: group %q", ErrValidation, input.GroupID)
	}
	if err != nil {
		return GenreRecord{}, fmt.Errorf("check genre group: %w", err)
	}
	if err := service.ensureGenreIDFree(ctx, input.ID); err != nil {
		return GenreRecord{}, err
	}
	for lang, name := range input.Names {
		if err := validateName(lang, name); err != nil {
			return GenreRecord{}, err
		}
	}
	now := formatTime(time.Now().UTC())
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return GenreRecord{}, fmt.Errorf("begin create genre: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO genres (id, group_id, sort_order, origin, created_at, updated_at)
		VALUES (?, ?, ?, 'custom', ?, ?)
	`, input.ID, input.GroupID, input.Order, now, now); err != nil {
		return GenreRecord{}, fmt.Errorf("insert genre: %w", err)
	}
	for lang, name := range input.Names {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genre_names (entity_type, entity_id, lang, name)
			VALUES ('genre', ?, ?, ?)
			ON CONFLICT (entity_type, entity_id, lang) DO UPDATE SET name = excluded.name
		`, input.ID, lang, strings.TrimSpace(name)); err != nil {
			return GenreRecord{}, fmt.Errorf("insert genre name: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return GenreRecord{}, fmt.Errorf("commit create genre: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return GenreRecord{}, err
	}
	return service.getGenreRecord(ctx, input.ID)
}

func (service *Service) ensureGenreIDFree(ctx context.Context, id string) error {
	var existing string
	err := service.db.Reader().QueryRowContext(ctx,
		`SELECT id FROM genres WHERE id = ?`, id,
	).Scan(&existing)
	if err == nil {
		return fmt.Errorf("%w: genre %q already exists", ErrConflict, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check genre uniqueness: %w", err)
	}
	return nil
}

// UpdateGenre обновляет группу/порядок и локализованные названия жанра.
func (service *Service) UpdateGenre(ctx context.Context, input UpdateGenreInput) (GenreRecord, error) {
	input.ID = strings.TrimSpace(input.ID)
	current, err := service.getGenreRecord(ctx, input.ID)
	if err != nil {
		return GenreRecord{}, err
	}
	if input.GroupID != nil {
		groupID := strings.TrimSpace(*input.GroupID)
		var exists int
		err := service.db.Reader().QueryRowContext(ctx, `SELECT 1 FROM genre_groups WHERE id = ?`, groupID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return GenreRecord{}, fmt.Errorf("%w: group %q", ErrValidation, groupID)
		}
		if err != nil {
			return GenreRecord{}, fmt.Errorf("check genre group: %w", err)
		}
		current.GroupID = groupID
	}
	if input.Order != nil {
		current.Order = *input.Order
	}
	for lang, name := range input.Names {
		if err := validateName(lang, name); err != nil {
			return GenreRecord{}, err
		}
	}
	removed := removableLanguages(input.Names, input.RemoveNames)
	if err := ensureNamesRemain(remainingNames(current.Names, input.Names, removed)); err != nil {
		return GenreRecord{}, err
	}
	now := formatTime(time.Now().UTC())
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return GenreRecord{}, fmt.Errorf("begin update genre: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		UPDATE genres SET group_id = ?, sort_order = ?, updated_at = ? WHERE id = ?
	`, current.GroupID, current.Order, now, input.ID); err != nil {
		return GenreRecord{}, fmt.Errorf("update genre: %w", err)
	}
	for lang := range removed {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM genre_names WHERE entity_type = 'genre' AND entity_id = ? AND lang = ?
		`, input.ID, lang); err != nil {
			return GenreRecord{}, fmt.Errorf("delete genre name: %w", err)
		}
	}
	for lang, name := range input.Names {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genre_names (entity_type, entity_id, lang, name)
			VALUES ('genre', ?, ?, ?)
			ON CONFLICT (entity_type, entity_id, lang) DO UPDATE SET name = excluded.name
		`, input.ID, lang, strings.TrimSpace(name)); err != nil {
			return GenreRecord{}, fmt.Errorf("update genre name: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return GenreRecord{}, fmt.Errorf("commit update genre: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return GenreRecord{}, err
	}
	return service.getGenreRecord(ctx, input.ID)
}

// DeleteGenre удаляет пользовательский жанр (встроенный удалить нельзя).
// Возвращает нормализованные значения, которые могли на него ссылаться:
// ID жанра и его алиасы — для пересчёта публикаций.
func (service *Service) DeleteGenre(ctx context.Context, id string) ([]string, error) {
	id = strings.TrimSpace(id)
	record, err := service.getGenreRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.Origin != "custom" {
		return nil, fmt.Errorf("%w: builtin genre cannot be deleted", ErrValidation)
	}
	rows, err := service.db.Reader().QueryContext(ctx, `
		SELECT alias_norm FROM genre_aliases WHERE genre_id = ?
	`, id)
	if err != nil {
		return nil, fmt.Errorf("query genre aliases before delete: %w", err)
	}
	norms := []string{Normalize(id)}
	for rows.Next() {
		var norm string
		if err := rows.Scan(&norm); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan genre alias before delete: %w", err)
		}
		norms = append(norms, norm)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate genre aliases before delete: %w", err)
	}
	_ = rows.Close()
	tx, err := service.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete genre: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM genre_names WHERE entity_type = 'genre' AND entity_id = ?
	`, id); err != nil {
		return nil, fmt.Errorf("delete genre names: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM genres WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("delete genre: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete genre: %w", err)
	}
	if err := service.ReloadCache(ctx); err != nil {
		return nil, err
	}
	return norms, nil
}

func (service *Service) getGenreRecord(ctx context.Context, id string) (GenreRecord, error) {
	var record GenreRecord
	err := service.db.Reader().QueryRowContext(ctx, `
		SELECT id, group_id, sort_order, origin FROM genres WHERE id = ?
	`, id).Scan(&record.ID, &record.GroupID, &record.Order, &record.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		return GenreRecord{}, fmt.Errorf("%w: genre %q", ErrNotFound, id)
	}
	if err != nil {
		return GenreRecord{}, fmt.Errorf("get genre: %w", err)
	}
	record.Names = make(map[string]string)
	rows, err := service.db.Reader().QueryContext(ctx, `
		SELECT lang, name FROM genre_names WHERE entity_type = 'genre' AND entity_id = ?
	`, id)
	if err != nil {
		return GenreRecord{}, fmt.Errorf("query genre names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var lang, name string
		if err := rows.Scan(&lang, &name); err != nil {
			return GenreRecord{}, fmt.Errorf("scan genre name: %w", err)
		}
		record.Names[lang] = name
	}
	if err := rows.Err(); err != nil {
		return GenreRecord{}, fmt.Errorf("iterate genre names: %w", err)
	}
	return record, nil
}

// removableLanguages возвращает языки, которые нужно удалить: перечисленные
// в removeNames и не переданные заново в names.
func removableLanguages(names map[string]string, removeNames []string) map[string]struct{} {
	removed := make(map[string]struct{}, len(removeNames))
	for _, lang := range removeNames {
		lang = strings.TrimSpace(lang)
		if lang == "" {
			continue
		}
		if _, overwritten := names[lang]; overwritten {
			continue
		}
		removed[lang] = struct{}{}
	}
	return removed
}

func remainingNames(current, updates map[string]string, removed map[string]struct{}) map[string]string {
	result := make(map[string]string, len(current)+len(updates))
	for lang, name := range current {
		if _, drop := removed[lang]; !drop {
			result[lang] = name
		}
	}
	for lang, name := range updates {
		result[lang] = name
	}
	return result
}

func ensureNamesRemain(names map[string]string) error {
	if len(names) == 0 {
		return fmt.Errorf("%w: at least one localized name is required", ErrValidation)
	}
	return nil
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}
