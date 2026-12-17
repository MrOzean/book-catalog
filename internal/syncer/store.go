package syncer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
)

// Store — персистентность журнала sync_journal и кэша идемпотентности
// sync_operations в users.sqlite.
type Store struct {
	db *sqlite.DB
}

// NewStore создаёт хранилище журнала поверх users.sqlite.
func NewStore(db *sqlite.DB) *Store {
	return &Store{db: db}
}

// Pull возвращает до limit записей журнала пользователя со seq > cursor
// в порядке возрастания seq. Вызывающий передаёт limit+1 для вычисления hasMore.
func (store *Store) Pull(ctx context.Context, userID uuid.UUID, cursor int64, limit int) ([]Entry, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT seq, entity_type, entity_id, operation, payload, created_at
		FROM sync_journal
		WHERE user_id = ? AND seq > ?
		ORDER BY seq
		LIMIT ?
	`, sqlite.EncodeUUID(userID), cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("query sync journal: %w", err)
	}
	defer rows.Close()

	entries := make([]Entry, 0, limit)
	for rows.Next() {
		var (
			entry        Entry
			entityIDRaw  []byte
			payload      string
			entityType   string
			operation    string
			createdNanos int64
		)
		if err := rows.Scan(
			&entry.Seq, &entityType, &entityIDRaw, &operation, &payload, &createdNanos,
		); err != nil {
			return nil, fmt.Errorf("scan sync journal: %w", err)
		}
		entityID, err := sqlite.DecodeUUID(entityIDRaw)
		if err != nil {
			return nil, fmt.Errorf("decode sync entity ID: %w", err)
		}
		entry.EntityType = EntityType(entityType)
		entry.EntityID = entityID
		entry.Operation = Operation(operation)
		if payload != "" {
			entry.Payload = json.RawMessage(payload)
		}
		entry.CreatedAt = time.Unix(0, createdNanos).UTC()
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sync journal: %w", err)
	}
	return entries, nil
}

// LastSeq возвращает текущую позицию журнала пользователя (0, если пусто).
func (store *Store) LastSeq(ctx context.Context, userID uuid.UUID) (int64, error) {
	var seq int64
	if err := store.db.Reader().QueryRowContext(ctx, `
		SELECT COALESCE(MAX(seq), 0) FROM sync_journal WHERE user_id = ?
	`, sqlite.EncodeUUID(userID)).Scan(&seq); err != nil {
		return 0, fmt.Errorf("query sync last seq: %w", err)
	}
	return seq, nil
}

// Tombstone — последнее удаление сущности в журнале.
type Tombstone struct {
	HLC       string
	DeletedAt time.Time
	CreatedAt time.Time
}

// LastTombstone проверяет последнее событие сущности: если это tombstone
// (delete), возвращает его HLC/время. Нужен push, чтобы отложенная правка
// с другого устройства не воскрешала удалённую запись.
func (store *Store) LastTombstone(
	ctx context.Context,
	userID uuid.UUID,
	entityType EntityType,
	entityID uuid.UUID,
) (*Tombstone, error) {
	var (
		operation    string
		payload      string
		createdNanos int64
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT operation, payload, created_at
		FROM sync_journal
		WHERE user_id = ? AND entity_type = ? AND entity_id = ?
		ORDER BY seq DESC
		LIMIT 1
	`, sqlite.EncodeUUID(userID), string(entityType), sqlite.EncodeUUID(entityID)).Scan(&operation, &payload, &createdNanos)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query last sync event: %w", err)
	}
	if Operation(operation) != OpDelete {
		return nil, nil
	}
	tombstone := &Tombstone{CreatedAt: time.Unix(0, createdNanos).UTC()}
	if payload != "" {
		var body map[string]any
		if json.Unmarshal([]byte(payload), &body) == nil {
			if rawHLC, ok := body["hlc"].(string); ok {
				tombstone.HLC = rawHLC
			}
			if rawDeletedAt, ok := body["deletedAt"].(string); ok {
				if parsed, err := time.Parse(time.RFC3339Nano, rawDeletedAt); err == nil {
					tombstone.DeletedAt = parsed.UTC()
				}
			}
		}
	}
	if tombstone.DeletedAt.IsZero() {
		tombstone.DeletedAt = tombstone.CreatedAt
	}
	return tombstone, nil
}

// ProcessedOperation — сохранённый ответ ранее обработанной push-операции.
type ProcessedOperation struct {
	RequestHash string
	Response    OperationResult
}

// GetProcessed возвращает результат операции по (userID, operationID);
// nil, nil — операция ещё не обрабатывалась.
func (store *Store) GetProcessed(ctx context.Context, userID uuid.UUID, operationID string) (*ProcessedOperation, error) {
	var (
		processed ProcessedOperation
		response  string
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT request_hash, response FROM sync_operations
		WHERE user_id = ? AND operation_id = ?
	`, sqlite.EncodeUUID(userID), operationID).Scan(&processed.RequestHash, &response)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query sync operation: %w", err)
	}
	if err := json.Unmarshal([]byte(response), &processed.Response); err != nil {
		return nil, fmt.Errorf("decode sync operation response: %w", err)
	}
	return &processed, nil
}

// SaveProcessed сохраняет итог операции для идемпотентности повторного push.
// Конфликт PK (гонка повторной доставки) игнорируется: первый коммит уже
// зафиксировал эффект, а повторный push прочитает сохранённый ответ.
func (store *Store) SaveProcessed(
	ctx context.Context,
	userID uuid.UUID,
	operationID, requestHash string,
	result OperationResult,
	now time.Time,
) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("marshal sync operation response: %w", err)
	}
	if _, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO sync_operations (user_id, operation_id, request_hash, response, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id, operation_id) DO NOTHING
	`,
		sqlite.EncodeUUID(userID),
		operationID,
		requestHash,
		string(encoded),
		now.UTC().UnixNano(),
	); err != nil {
		return fmt.Errorf("save sync operation: %w", err)
	}
	return nil
}
