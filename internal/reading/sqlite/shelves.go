package readingsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

// Личные полки и умные списки (миграция 00008). Все изменения пишутся в
// sync_journal в той же транзакции; удаления — физические с tombstone.

func (store *Store) GetShelf(ctx context.Context, userID, shelfID uuid.UUID) (reading.Shelf, error) {
	shelf, err := scanShelf(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, name, description, version, created_at, updated_at, device_id, hlc
		FROM shelves WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.Shelf{}, fmt.Errorf("%w: %s", reading.ErrShelfNotFound, shelfID)
	}
	if err != nil {
		return reading.Shelf{}, fmt.Errorf("get shelf: %w", err)
	}
	return shelf, nil
}

func (store *Store) ListShelves(ctx context.Context, userID uuid.UUID) ([]reading.Shelf, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, name, description, version, created_at, updated_at, device_id, hlc
		FROM shelves WHERE user_id = ? ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("list shelves: %w", err)
	}
	defer rows.Close()
	items := make([]reading.Shelf, 0)
	for rows.Next() {
		shelf, err := scanShelf(rows)
		if err != nil {
			return nil, fmt.Errorf("scan shelf: %w", err)
		}
		items = append(items, shelf)
	}
	return items, rows.Err()
}

func (store *Store) SaveShelf(ctx context.Context, userID uuid.UUID, shelf reading.Shelf, now time.Time) (reading.Shelf, bool, error) {
	if shelf.HLC == "" {
		shelf.HLC = hlc.FromTime(shelf.UpdatedAt, shelf.DeviceID).String()
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.Shelf{}, false, fmt.Errorf("begin save shelf: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var version int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO shelves (id, user_id, name, description, version, created_at, updated_at, device_id, hlc)
		VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			version = shelves.version + 1,
			updated_at = excluded.updated_at,
			device_id = excluded.device_id,
			hlc = excluded.hlc
		WHERE shelves.user_id = excluded.user_id AND excluded.hlc > shelves.hlc
		RETURNING version
	`, sqlite.EncodeUUID(shelf.ID), sqlite.EncodeUUID(userID), shelf.Name, shelf.Description,
		shelf.CreatedAt.UnixNano(), shelf.UpdatedAt.UnixNano(), shelf.DeviceID, shelf.HLC).Scan(&version)
	applied := true
	if errors.Is(err, sql.ErrNoRows) {
		applied = false
	} else if err != nil {
		return reading.Shelf{}, false, fmt.Errorf("upsert shelf: %w", err)
	}
	if applied {
		shelf.Version = version
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityShelf, shelf.ID, syncer.OpUpsert, shelf, now); err != nil {
			return reading.Shelf{}, false, err
		}
	}
	stored, getErr := getShelfTx(ctx, tx, userID, shelf.ID)
	if getErr != nil && !applied {
		// Удалённая полка: отдаём входящую как отклонённую, конфликт обработает syncer.
		return shelf, false, nil
	}
	if getErr != nil {
		return reading.Shelf{}, false, getErr
	}
	if err := tx.Commit(); err != nil {
		return reading.Shelf{}, false, fmt.Errorf("commit save shelf: %w", err)
	}
	if applied {
		store.changed(userID)
	}
	return stored, applied, nil
}

func (store *Store) DeleteShelf(ctx context.Context, userID, shelfID uuid.UUID, deleteHLC, deviceID string, now time.Time) (int, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin delete shelf: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM shelf_items WHERE user_id = ? AND shelf_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID))
	if err != nil {
		return 0, fmt.Errorf("list shelf items for delete: %w", err)
	}
	itemIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan shelf item id: %w", err)
		}
		id, err := sqlite.DecodeUUID(raw)
		if err != nil {
			rows.Close()
			return 0, fmt.Errorf("decode shelf item id: %w", err)
		}
		itemIDs = append(itemIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	deletedAt := now
	if parsed, parseErr := hlc.Parse(deleteHLC); parseErr == nil {
		deletedAt = time.Unix(0, parsed.Physical).UTC()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM shelf_items WHERE user_id = ? AND shelf_id = ?`,
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID)); err != nil {
		return 0, fmt.Errorf("delete shelf items: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM shelves WHERE user_id = ? AND id = ?`,
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID)); err != nil {
		return 0, fmt.Errorf("delete shelf: %w", err)
	}
	for _, itemID := range itemIDs {
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityShelfItem, itemID, syncer.OpDelete, map[string]any{
			"id":        itemID,
			"shelfId":   shelfID,
			"deletedAt": deletedAt,
			"deviceId":  deviceID,
			"hlc":       deleteHLC,
		}, now); err != nil {
			return 0, err
		}
	}
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityShelf, shelfID, syncer.OpDelete, map[string]any{
		"id":        shelfID,
		"deletedAt": deletedAt,
		"deviceId":  deviceID,
		"hlc":       deleteHLC,
	}, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit delete shelf: %w", err)
	}
	store.changed(userID)
	return len(itemIDs), nil
}

func (store *Store) GetShelfItem(ctx context.Context, userID, itemID uuid.UUID) (reading.ShelfItem, error) {
	item, err := scanShelfItem(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, shelf_id, publication_id, series_id, position, added_at, version, updated_at, device_id, hlc
		FROM shelf_items WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(itemID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.ShelfItem{}, fmt.Errorf("%w: %s", reading.ErrShelfItemNotFound, itemID)
	}
	if err != nil {
		return reading.ShelfItem{}, fmt.Errorf("get shelf item: %w", err)
	}
	return item, nil
}

func (store *Store) ListShelfItems(ctx context.Context, userID, shelfID uuid.UUID) ([]reading.ShelfItem, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, shelf_id, publication_id, series_id, position, added_at, version, updated_at, device_id, hlc
		FROM shelf_items WHERE user_id = ? AND shelf_id = ?
		ORDER BY position, added_at, id
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID))
	if err != nil {
		return nil, fmt.Errorf("list shelf items: %w", err)
	}
	defer rows.Close()
	items := make([]reading.ShelfItem, 0)
	for rows.Next() {
		item, err := scanShelfItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan shelf item: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) SaveShelfItem(ctx context.Context, userID uuid.UUID, item reading.ShelfItem, now time.Time) (reading.ShelfItem, bool, error) {
	if item.HLC == "" {
		item.HLC = hlc.FromTime(item.UpdatedAt, item.DeviceID).String()
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.ShelfItem{}, false, fmt.Errorf("begin save shelf item: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var version int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO shelf_items (
			id, user_id, shelf_id, publication_id, series_id, position, added_at, version, updated_at, device_id, hlc
		) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			position = excluded.position,
			version = shelf_items.version + 1,
			updated_at = excluded.updated_at,
			device_id = excluded.device_id,
			hlc = excluded.hlc
		WHERE shelf_items.user_id = excluded.user_id AND excluded.hlc > shelf_items.hlc
		RETURNING version
	`, sqlite.EncodeUUID(item.ID), sqlite.EncodeUUID(userID), sqlite.EncodeUUID(item.ShelfID),
		optionalUUIDBytes(item.PublicationID), optionalUUIDBytes(item.SeriesID),
		item.Position, item.AddedAt.UnixNano(),
		item.UpdatedAt.UnixNano(), item.DeviceID, item.HLC).Scan(&version)
	applied := true
	if errors.Is(err, sql.ErrNoRows) {
		applied = false
	} else if err != nil {
		return reading.ShelfItem{}, false, fmt.Errorf("upsert shelf item: %w", err)
	}
	if applied {
		item.Version = version
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityShelfItem, item.ID, syncer.OpUpsert, item, now); err != nil {
			return reading.ShelfItem{}, false, err
		}
	}
	stored, getErr := getShelfItemTx(ctx, tx, userID, item.ID)
	if getErr != nil && !applied {
		return item, false, nil
	}
	if getErr != nil {
		return reading.ShelfItem{}, false, getErr
	}
	if err := tx.Commit(); err != nil {
		return reading.ShelfItem{}, false, fmt.Errorf("commit save shelf item: %w", err)
	}
	if applied {
		store.changed(userID)
	}
	return stored, applied, nil
}

func (store *Store) DeleteShelfItem(ctx context.Context, userID, itemID uuid.UUID, deleteHLC, deviceID string, now time.Time) error {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete shelf item: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var shelfRaw []byte
	err = tx.QueryRowContext(ctx, `SELECT shelf_id FROM shelf_items WHERE user_id = ? AND id = ?`,
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(itemID)).Scan(&shelfRaw)
	shelfID := uuid.Nil
	if err == nil {
		if decoded, decodeErr := sqlite.DecodeUUID(shelfRaw); decodeErr == nil {
			shelfID = decoded
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM shelf_items WHERE user_id = ? AND id = ?`,
			sqlite.EncodeUUID(userID), sqlite.EncodeUUID(itemID)); err != nil {
			return fmt.Errorf("delete shelf item: %w", err)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("find shelf item for delete: %w", err)
	}
	deletedAt := now
	if parsed, parseErr := hlc.Parse(deleteHLC); parseErr == nil {
		deletedAt = time.Unix(0, parsed.Physical).UTC()
	}
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityShelfItem, itemID, syncer.OpDelete, map[string]any{
		"id":        itemID,
		"shelfId":   shelfID,
		"deletedAt": deletedAt,
		"deviceId":  deviceID,
		"hlc":       deleteHLC,
	}, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete shelf item: %w", err)
	}
	store.changed(userID)
	return nil
}

func (store *Store) GetSmartList(ctx context.Context, userID, listID uuid.UUID) (reading.SmartList, error) {
	list, err := scanSmartList(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, name, rule, version, created_at, updated_at, device_id, hlc
		FROM smart_lists WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(listID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.SmartList{}, fmt.Errorf("%w: %s", reading.ErrSmartListNotFound, listID)
	}
	if err != nil {
		return reading.SmartList{}, fmt.Errorf("get smart list: %w", err)
	}
	return list, nil
}

func (store *Store) ListSmartLists(ctx context.Context, userID uuid.UUID) ([]reading.SmartList, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, name, rule, version, created_at, updated_at, device_id, hlc
		FROM smart_lists WHERE user_id = ? ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("list smart lists: %w", err)
	}
	defer rows.Close()
	items := make([]reading.SmartList, 0)
	for rows.Next() {
		list, err := scanSmartList(rows)
		if err != nil {
			return nil, fmt.Errorf("scan smart list: %w", err)
		}
		items = append(items, list)
	}
	return items, rows.Err()
}

func (store *Store) SaveSmartList(ctx context.Context, userID uuid.UUID, list reading.SmartList, now time.Time) (reading.SmartList, bool, error) {
	if list.HLC == "" {
		list.HLC = hlc.FromTime(list.UpdatedAt, list.DeviceID).String()
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.SmartList{}, false, fmt.Errorf("begin save smart list: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var version int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO smart_lists (id, user_id, name, rule, version, created_at, updated_at, device_id, hlc)
		VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			rule = excluded.rule,
			version = smart_lists.version + 1,
			updated_at = excluded.updated_at,
			device_id = excluded.device_id,
			hlc = excluded.hlc
		WHERE smart_lists.user_id = excluded.user_id AND excluded.hlc > smart_lists.hlc
		RETURNING version
	`, sqlite.EncodeUUID(list.ID), sqlite.EncodeUUID(userID), list.Name, string(list.Rule),
		list.CreatedAt.UnixNano(), list.UpdatedAt.UnixNano(), list.DeviceID, list.HLC).Scan(&version)
	applied := true
	if errors.Is(err, sql.ErrNoRows) {
		applied = false
	} else if err != nil {
		return reading.SmartList{}, false, fmt.Errorf("upsert smart list: %w", err)
	}
	if applied {
		list.Version = version
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntitySmartList, list.ID, syncer.OpUpsert, list, now); err != nil {
			return reading.SmartList{}, false, err
		}
	}
	stored, getErr := getSmartListTx(ctx, tx, userID, list.ID)
	if getErr != nil && !applied {
		return list, false, nil
	}
	if getErr != nil {
		return reading.SmartList{}, false, getErr
	}
	if err := tx.Commit(); err != nil {
		return reading.SmartList{}, false, fmt.Errorf("commit save smart list: %w", err)
	}
	if applied {
		store.changed(userID)
	}
	return stored, applied, nil
}

func (store *Store) DeleteSmartList(ctx context.Context, userID, listID uuid.UUID, deleteHLC, deviceID string, now time.Time) error {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete smart list: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM smart_lists WHERE user_id = ? AND id = ?`,
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(listID)); err != nil {
		return fmt.Errorf("delete smart list: %w", err)
	}
	deletedAt := now
	if parsed, parseErr := hlc.Parse(deleteHLC); parseErr == nil {
		deletedAt = time.Unix(0, parsed.Physical).UTC()
	}
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntitySmartList, listID, syncer.OpDelete, map[string]any{
		"id":        listID,
		"deletedAt": deletedAt,
		"deviceId":  deviceID,
		"hlc":       deleteHLC,
	}, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete smart list: %w", err)
	}
	store.changed(userID)
	return nil
}

func getShelfTx(ctx context.Context, tx *sql.Tx, userID, shelfID uuid.UUID) (reading.Shelf, error) {
	shelf, err := scanShelf(tx.QueryRowContext(ctx, `
		SELECT id, name, description, version, created_at, updated_at, device_id, hlc
		FROM shelves WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(shelfID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.Shelf{}, fmt.Errorf("%w: %s", reading.ErrShelfNotFound, shelfID)
	}
	if err != nil {
		return reading.Shelf{}, fmt.Errorf("get shelf: %w", err)
	}
	return shelf, nil
}

func getShelfItemTx(ctx context.Context, tx *sql.Tx, userID, itemID uuid.UUID) (reading.ShelfItem, error) {
	item, err := scanShelfItem(tx.QueryRowContext(ctx, `
		SELECT id, shelf_id, publication_id, series_id, position, added_at, version, updated_at, device_id, hlc
		FROM shelf_items WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(itemID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.ShelfItem{}, fmt.Errorf("%w: %s", reading.ErrShelfItemNotFound, itemID)
	}
	if err != nil {
		return reading.ShelfItem{}, fmt.Errorf("get shelf item: %w", err)
	}
	return item, nil
}

func getSmartListTx(ctx context.Context, tx *sql.Tx, userID, listID uuid.UUID) (reading.SmartList, error) {
	list, err := scanSmartList(tx.QueryRowContext(ctx, `
		SELECT id, name, rule, version, created_at, updated_at, device_id, hlc
		FROM smart_lists WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(listID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.SmartList{}, fmt.Errorf("%w: %s", reading.ErrSmartListNotFound, listID)
	}
	if err != nil {
		return reading.SmartList{}, fmt.Errorf("get smart list: %w", err)
	}
	return list, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanShelf(scanner rowScanner) (reading.Shelf, error) {
	var (
		shelf                  reading.Shelf
		idRaw                  []byte
		createdNanos, updNanos int64
	)
	if err := scanner.Scan(&idRaw, &shelf.Name, &shelf.Description, &shelf.Version, &createdNanos, &updNanos, &shelf.DeviceID, &shelf.HLC); err != nil {
		return reading.Shelf{}, err
	}
	id, err := sqlite.DecodeUUID(idRaw)
	if err != nil {
		return reading.Shelf{}, fmt.Errorf("decode shelf id: %w", err)
	}
	shelf.ID = id
	shelf.CreatedAt = time.Unix(0, createdNanos).UTC()
	shelf.UpdatedAt = time.Unix(0, updNanos).UTC()
	return shelf, nil
}

func scanShelfItem(scanner rowScanner) (reading.ShelfItem, error) {
	var (
		item                     reading.ShelfItem
		idRaw, shelfRaw, pubRaw  []byte
		seriesRaw                []byte
		addedNanos, updatedNanos int64
	)
	if err := scanner.Scan(&idRaw, &shelfRaw, &pubRaw, &seriesRaw, &item.Position, &addedNanos, &item.Version, &updatedNanos, &item.DeviceID, &item.HLC); err != nil {
		return reading.ShelfItem{}, err
	}
	var err error
	if item.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
		return reading.ShelfItem{}, fmt.Errorf("decode shelf item id: %w", err)
	}
	if item.ShelfID, err = sqlite.DecodeUUID(shelfRaw); err != nil {
		return reading.ShelfItem{}, fmt.Errorf("decode shelf item shelf id: %w", err)
	}
	if len(pubRaw) > 0 {
		pubID, err := sqlite.DecodeUUID(pubRaw)
		if err != nil {
			return reading.ShelfItem{}, fmt.Errorf("decode shelf item publication id: %w", err)
		}
		item.PublicationID = &pubID
	}
	if len(seriesRaw) > 0 {
		seriesID, err := sqlite.DecodeUUID(seriesRaw)
		if err != nil {
			return reading.ShelfItem{}, fmt.Errorf("decode shelf item series id: %w", err)
		}
		item.SeriesID = &seriesID
	}
	item.AddedAt = time.Unix(0, addedNanos).UTC()
	item.UpdatedAt = time.Unix(0, updatedNanos).UTC()
	return item, nil
}

// optionalUUIDBytes кодирует необязательный UUID для колонки BLOB NULL.
func optionalUUIDBytes(id *uuid.UUID) any {
	if id == nil || *id == uuid.Nil {
		return nil
	}
	return sqlite.EncodeUUID(*id)
}

func scanSmartList(scanner rowScanner) (reading.SmartList, error) {
	var (
		list                   reading.SmartList
		idRaw                  []byte
		rule                   string
		createdNanos, updNanos int64
	)
	if err := scanner.Scan(&idRaw, &list.Name, &rule, &list.Version, &createdNanos, &updNanos, &list.DeviceID, &list.HLC); err != nil {
		return reading.SmartList{}, err
	}
	id, err := sqlite.DecodeUUID(idRaw)
	if err != nil {
		return reading.SmartList{}, fmt.Errorf("decode smart list id: %w", err)
	}
	list.ID = id
	list.Rule = []byte(rule)
	list.CreatedAt = time.Unix(0, createdNanos).UTC()
	list.UpdatedAt = time.Unix(0, updNanos).UTC()
	return list, nil
}
