package userssqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
)

// ListKOSyncCredentials возвращает метаданные паролей устройств KOSync
// пользователя в порядке создания.
func (store *Store) ListKOSyncCredentials(ctx context.Context, userID uuid.UUID) ([]users.KOSyncCredential, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, name, created_at, last_used_at
		FROM kosync_credentials
		WHERE user_id = ?
		ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("query KOSync credentials: %w", err)
	}
	defer rows.Close()

	result := make([]users.KOSyncCredential, 0)
	for rows.Next() {
		var (
			idRaw      []byte
			credential users.KOSyncCredential
			createdAt  string
			lastUsed   string
		)
		if err := rows.Scan(&idRaw, &credential.Name, &createdAt, &lastUsed); err != nil {
			return nil, fmt.Errorf("scan KOSync credential: %w", err)
		}
		if credential.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
			return nil, fmt.Errorf("decode KOSync credential ID: %w", err)
		}
		if credential.CreatedAt, err = sqlite.ParseTime(createdAt); err != nil {
			return nil, fmt.Errorf("parse KOSync credential created_at: %w", err)
		}
		if lastUsed != "" {
			parsed, err := sqlite.ParseTime(lastUsed)
			if err != nil {
				return nil, fmt.Errorf("parse KOSync credential last_used_at: %w", err)
			}
			credential.LastUsedAt = &parsed
		}
		result = append(result, credential)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate KOSync credentials: %w", err)
	}
	return result, nil
}

// ListKOSyncCredentialSecrets возвращает ID и Argon2id-хэши от MD5-ключей
// активных паролей устройств KOSync пользователя для проверки x-auth-key.
func (store *Store) ListKOSyncCredentialSecrets(ctx context.Context, userID uuid.UUID) ([]users.KOSyncCredentialSecret, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, password_hash
		FROM kosync_credentials
		WHERE user_id = ?
		ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("query KOSync credential secrets: %w", err)
	}
	defer rows.Close()

	result := make([]users.KOSyncCredentialSecret, 0)
	for rows.Next() {
		var (
			idRaw   []byte
			secret  users.KOSyncCredentialSecret
			hashRaw string
		)
		if err := rows.Scan(&idRaw, &hashRaw); err != nil {
			return nil, fmt.Errorf("scan KOSync credential secret: %w", err)
		}
		if secret.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
			return nil, fmt.Errorf("decode KOSync credential ID: %w", err)
		}
		secret.PasswordHash = hashRaw
		result = append(result, secret)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate KOSync credential secrets: %w", err)
	}
	return result, nil
}

// CountKOSyncCredentials возвращает число паролей устройств KOSync пользователя.
func (store *Store) CountKOSyncCredentials(ctx context.Context, userID uuid.UUID) (int64, error) {
	var count int64
	if err := store.db.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM kosync_credentials WHERE user_id = ?
	`, sqlite.EncodeUUID(userID)).Scan(&count); err != nil {
		return 0, fmt.Errorf("count KOSync credentials: %w", err)
	}
	return count, nil
}

// CreateKOSyncCredential сохраняет пароль устройства KOSync. Коллизия имени
// у пользователя мапится в users.ErrKOSyncCredentialNameTaken.
func (store *Store) CreateKOSyncCredential(ctx context.Context, userID uuid.UUID, credential users.KOSyncCredential, keyHash string) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO kosync_credentials (id, user_id, name, password_hash, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, '')
	`, sqlite.EncodeUUID(credential.ID), sqlite.EncodeUUID(userID), credential.Name,
		keyHash, sqlite.FormatTime(credential.CreatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return users.ErrKOSyncCredentialNameTaken
		}
		return fmt.Errorf("insert KOSync credential: %w", err)
	}
	return nil
}

// DeleteKOSyncCredential отзывает пароль устройства KOSync пользователя.
func (store *Store) DeleteKOSyncCredential(ctx context.Context, userID, credentialID uuid.UUID) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		DELETE FROM kosync_credentials WHERE id = ? AND user_id = ?
	`, sqlite.EncodeUUID(credentialID), sqlite.EncodeUUID(userID))
	if err != nil {
		return fmt.Errorf("delete KOSync credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if affected == 0 {
		return users.ErrKOSyncCredentialNotFound
	}
	return nil
}

// TouchKOSyncCredential обновляет last_used_at пароля устройства KOSync.
func (store *Store) TouchKOSyncCredential(ctx context.Context, userID, credentialID uuid.UUID, now time.Time) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE kosync_credentials SET last_used_at = ? WHERE id = ? AND user_id = ?
	`, sqlite.FormatTime(now), sqlite.EncodeUUID(credentialID), sqlite.EncodeUUID(userID))
	if err != nil {
		return fmt.Errorf("touch KOSync credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if affected == 0 {
		return users.ErrKOSyncCredentialNotFound
	}
	return nil
}
