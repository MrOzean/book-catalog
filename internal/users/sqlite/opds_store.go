package userssqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
)

// ListOPDSCredentials возвращает метаданные именованных OPDS-паролей
// пользователя в порядке создания.
func (store *Store) ListOPDSCredentials(ctx context.Context, userID uuid.UUID) ([]users.OPDSCredential, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, name, created_at, last_used_at
		FROM opds_credentials
		WHERE user_id = ?
		ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("query OPDS credentials: %w", err)
	}
	defer rows.Close()

	result := make([]users.OPDSCredential, 0)
	for rows.Next() {
		var (
			idRaw      []byte
			credential users.OPDSCredential
			createdAt  string
			lastUsed   string
		)
		if err := rows.Scan(&idRaw, &credential.Name, &createdAt, &lastUsed); err != nil {
			return nil, fmt.Errorf("scan OPDS credential: %w", err)
		}
		if credential.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
			return nil, fmt.Errorf("decode OPDS credential ID: %w", err)
		}
		if credential.CreatedAt, err = sqlite.ParseTime(createdAt); err != nil {
			return nil, fmt.Errorf("parse OPDS credential created_at: %w", err)
		}
		if lastUsed != "" {
			parsed, err := sqlite.ParseTime(lastUsed)
			if err != nil {
				return nil, fmt.Errorf("parse OPDS credential last_used_at: %w", err)
			}
			credential.LastUsedAt = &parsed
		}
		result = append(result, credential)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate OPDS credentials: %w", err)
	}
	return result, nil
}

// ListOPDSCredentialSecrets возвращает ID и Argon2id-хэши активных
// OPDS-паролей пользователя для проверки Basic Auth.
func (store *Store) ListOPDSCredentialSecrets(ctx context.Context, userID uuid.UUID) ([]users.OPDSCredentialSecret, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, password_hash
		FROM opds_credentials
		WHERE user_id = ?
		ORDER BY created_at, id
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("query OPDS credential secrets: %w", err)
	}
	defer rows.Close()

	result := make([]users.OPDSCredentialSecret, 0)
	for rows.Next() {
		var (
			idRaw   []byte
			secret  users.OPDSCredentialSecret
			hashRaw string
		)
		if err := rows.Scan(&idRaw, &hashRaw); err != nil {
			return nil, fmt.Errorf("scan OPDS credential secret: %w", err)
		}
		if secret.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
			return nil, fmt.Errorf("decode OPDS credential ID: %w", err)
		}
		secret.PasswordHash = hashRaw
		result = append(result, secret)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate OPDS credential secrets: %w", err)
	}
	return result, nil
}

// CountOPDSCredentials возвращает число именованных OPDS-паролей пользователя.
func (store *Store) CountOPDSCredentials(ctx context.Context, userID uuid.UUID) (int64, error) {
	var count int64
	if err := store.db.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM opds_credentials WHERE user_id = ?
	`, sqlite.EncodeUUID(userID)).Scan(&count); err != nil {
		return 0, fmt.Errorf("count OPDS credentials: %w", err)
	}
	return count, nil
}

// CreateOPDSCredential сохраняет именованный OPDS-пароль. Коллизия имени
// у пользователя мапится в users.ErrOPDSCredentialNameTaken.
func (store *Store) CreateOPDSCredential(ctx context.Context, userID uuid.UUID, credential users.OPDSCredential, passwordHash string) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO opds_credentials (id, user_id, name, password_hash, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, '')
	`, sqlite.EncodeUUID(credential.ID), sqlite.EncodeUUID(userID), credential.Name,
		passwordHash, sqlite.FormatTime(credential.CreatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return users.ErrOPDSCredentialNameTaken
		}
		return fmt.Errorf("insert OPDS credential: %w", err)
	}
	return nil
}

// DeleteOPDSCredential отзывает именованный OPDS-пароль пользователя.
func (store *Store) DeleteOPDSCredential(ctx context.Context, userID, credentialID uuid.UUID) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		DELETE FROM opds_credentials WHERE id = ? AND user_id = ?
	`, sqlite.EncodeUUID(credentialID), sqlite.EncodeUUID(userID))
	if err != nil {
		return fmt.Errorf("delete OPDS credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if affected == 0 {
		return users.ErrOPDSCredentialNotFound
	}
	return nil
}

// TouchOPDSCredential обновляет last_used_at именованного OPDS-пароля.
func (store *Store) TouchOPDSCredential(ctx context.Context, userID, credentialID uuid.UUID, now time.Time) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE opds_credentials SET last_used_at = ? WHERE id = ? AND user_id = ?
	`, sqlite.FormatTime(now), sqlite.EncodeUUID(credentialID), sqlite.EncodeUUID(userID))
	if err != nil {
		return fmt.Errorf("touch OPDS credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if affected == 0 {
		return users.ErrOPDSCredentialNotFound
	}
	return nil
}
