package syncer

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
)

// AppendJournalTx добавляет запись в журнал изменений внутри транзакции
// изменения данных. Вызывается из readingsqlite и userssqlite, поэтому
// журнал и таблицы личных данных коммитятся атомарно. Возвращает seq записи.
func AppendJournalTx(
	ctx context.Context,
	tx *sql.Tx,
	userID uuid.UUID,
	entityType EntityType,
	entityID uuid.UUID,
	operation Operation,
	payload any,
	now time.Time,
) (int64, error) {
	var payloadJSON []byte
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, fmt.Errorf("marshal sync payload: %w", err)
		}
		payloadJSON = encoded
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO sync_journal (
			user_id, entity_type, entity_id, operation, payload, created_at
		) VALUES (?, ?, ?, ?, ?, ?)
	`,
		sqlite.EncodeUUID(userID),
		string(entityType),
		sqlite.EncodeUUID(entityID),
		string(operation),
		string(payloadJSON),
		now.UTC().UnixNano(),
	)
	if err != nil {
		return 0, fmt.Errorf("append sync journal: %w", err)
	}
	seq, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("sync journal seq: %w", err)
	}
	return seq, nil
}
