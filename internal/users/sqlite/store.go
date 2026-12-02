// Package userssqlite — SQLite-реализация users.Store поверх отдельной
// users.sqlite. Таблицы создаются миграциями internal/storage/migrations/users.
package userssqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "users.sqlite") }

// Store — SQLite-реализация users.Store: запросы идут через reader-пул,
// изменения — через writer-пул.
type Store struct {
	db  *sqlite.DB
	now func() time.Time
}

// NewStore создаёт хранилище поверх открытой users-базы.
func NewStore(db *sqlite.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// Count возвращает число пользователей в базе.
func (store *Store) Count(ctx context.Context) (int64, error) {
	var count int64
	if err := store.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}

// CountAdmins возвращает число пользователей с ролью admin.
func (store *Store) CountAdmins(ctx context.Context) (int64, error) {
	var count int64
	if err := store.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return count, nil
}

func (store *Store) Create(ctx context.Context, user users.User, passwordHash string) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO users (
			id, login, display_name, password_hash, role,
			oidc_issuer, oidc_subject, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, '', '', ?, ?)
	`,
		sqlite.EncodeUUID(user.ID),
		user.Login,
		user.DisplayName,
		passwordHash,
		string(user.Role),
		sqlite.FormatTime(user.CreatedAt),
		sqlite.FormatTime(user.UpdatedAt),
	)
	if err != nil {
		if isUniqueViolation(err) {
			logger().Warn("user login already taken", "login", user.Login)
			return users.ErrLoginTaken
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// List возвращает всех пользователей по логину без учёта регистра.
func (store *Store) List(ctx context.Context) ([]users.User, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, login, display_name, role, oidc_issuer, oidc_subject, created_at, updated_at
		FROM users
		ORDER BY login COLLATE NOCASE, id
	`)
	if err != nil {
		return nil, fmt.Errorf("query users: %w", err)
	}
	defer rows.Close()

	result := make([]users.User, 0)
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return result, nil
}

// GetByID находит пользователя по UUID; ErrUserNotFound при отсутствии.
func (store *Store) GetByID(ctx context.Context, id uuid.UUID) (users.User, error) {
	user, err := scanUser(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, login, display_name, role, oidc_issuer, oidc_subject, created_at, updated_at
		FROM users WHERE id = ?
	`, sqlite.EncodeUUID(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return users.User{}, fmt.Errorf("%w: %s", users.ErrUserNotFound, id)
	}
	if err != nil {
		return users.User{}, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

// FindByLogin находит пользователя по точному логину; ErrUserNotFound при
// отсутствии.
func (store *Store) FindByLogin(ctx context.Context, login string) (users.User, error) {
	user, err := scanUser(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, login, display_name, role, oidc_issuer, oidc_subject, created_at, updated_at
		FROM users WHERE login = ?
	`, login))
	if errors.Is(err, sql.ErrNoRows) {
		return users.User{}, fmt.Errorf("%w: %s", users.ErrUserNotFound, login)
	}
	if err != nil {
		return users.User{}, fmt.Errorf("find user by login: %w", err)
	}
	return user, nil
}

// FindByOIDCIdentity находит пользователя по паре issuer/subject внешней
// идентичности; ErrUserNotFound при отсутствии.
func (store *Store) FindByOIDCIdentity(ctx context.Context, issuer, subject string) (users.User, error) {
	user, err := scanUser(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, login, display_name, role, oidc_issuer, oidc_subject, created_at, updated_at
		FROM users WHERE oidc_issuer = ? AND oidc_subject = ?
	`, issuer, subject))
	if errors.Is(err, sql.ErrNoRows) {
		return users.User{}, fmt.Errorf("%w: %s/%s", users.ErrUserNotFound, issuer, subject)
	}
	if err != nil {
		return users.User{}, fmt.Errorf("find user by OIDC identity: %w", err)
	}
	return user, nil
}

// PasswordHashByID возвращает PHC-хэш пароля пользователя. Пустая строка
// означает пользователя без локального пароля (OIDC-only).
func (store *Store) PasswordHashByID(ctx context.Context, id uuid.UUID) (string, error) {
	var hash string
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT password_hash FROM users WHERE id = ?
	`, sqlite.EncodeUUID(id)).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s", users.ErrUserNotFound, id)
	}
	if err != nil {
		return "", fmt.Errorf("load password hash: %w", err)
	}
	return hash, nil
}

// SetPasswordHash обновляет хэш пароля и updated_at пользователя.
func (store *Store) SetPasswordHash(ctx context.Context, id uuid.UUID, passwordHash string) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?
	`, passwordHash, sqlite.FormatTime(store.now().UTC()), sqlite.EncodeUUID(id))
	if err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}
	return ensureUserAffected(result, id)
}

// SetRole обновляет роль пользователя.
func (store *Store) SetRole(ctx context.Context, id uuid.UUID, role users.Role) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE users SET role = ?, updated_at = ? WHERE id = ?
	`, string(role), sqlite.FormatTime(store.now().UTC()), sqlite.EncodeUUID(id))
	if err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	return ensureUserAffected(result, id)
}

// UpdateDisplayName обновляет отображаемое имя пользователя.
func (store *Store) UpdateDisplayName(ctx context.Context, id uuid.UUID, displayName string) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE users SET display_name = ?, updated_at = ? WHERE id = ?
	`, displayName, sqlite.FormatTime(store.now().UTC()), sqlite.EncodeUUID(id))
	if err != nil {
		return fmt.Errorf("update display name: %w", err)
	}
	return ensureUserAffected(result, id)
}

// Delete удаляет пользователя; сессии и настройки удаляются каскадом FK.
func (store *Store) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := store.db.Writer().ExecContext(ctx, `DELETE FROM users WHERE id = ?`, sqlite.EncodeUUID(id))
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return ensureUserAffected(result, id)
}

// CreateOIDCUser вставляет пользователя с внешней идентичностью. Коллизия
// логина мапится на users.ErrLoginTaken — сервис подбирает другой логин.
func (store *Store) CreateOIDCUser(ctx context.Context, user users.User) (uuid.UUID, error) {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO users (
			id, login, display_name, password_hash, role,
			oidc_issuer, oidc_subject, created_at, updated_at
		) VALUES (?, ?, ?, '', ?, ?, ?, ?, ?)
	`,
		sqlite.EncodeUUID(user.ID),
		user.Login,
		user.DisplayName,
		string(user.Role),
		user.OIDCIssuer,
		user.OIDCSubject,
		sqlite.FormatTime(user.CreatedAt),
		sqlite.FormatTime(user.UpdatedAt),
	)
	if err != nil {
		if isUniqueViolation(err) {
			logger().Warn("OIDC user login collision", "login", user.Login)
			return uuid.Nil, users.ErrLoginTaken
		}
		return uuid.Nil, fmt.Errorf("insert OIDC user: %w", err)
	}
	return user.ID, nil
}

// UpdateOIDCProfile обновляет локальный профиль, связанный с OIDC-идентичностью.
// Пустые значения не перезаписывают существующие.
func (store *Store) UpdateOIDCProfile(ctx context.Context, id uuid.UUID, login, displayName string) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE users SET
			login = CASE WHEN ? != '' THEN ? ELSE login END,
			display_name = CASE WHEN ? != '' THEN ? ELSE display_name END,
			updated_at = ?
		WHERE id = ?
	`, login, login, displayName, displayName,
		sqlite.FormatTime(store.now().UTC()), sqlite.EncodeUUID(id))
	if err != nil {
		if isUniqueViolation(err) {
			return users.ErrLoginTaken
		}
		return fmt.Errorf("update OIDC profile: %w", err)
	}
	return ensureUserAffected(result, id)
}

// CreateSession вставляет сессию: id — SHA-256 токена, last_seen_at = now.
func (store *Store) CreateSession(
	ctx context.Context,
	tokenHash [32]byte,
	userID uuid.UUID,
	now, expiresAt time.Time,
) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?)
	`, tokenHash[:], sqlite.EncodeUUID(userID),
		sqlite.FormatTime(now), sqlite.FormatTime(expiresAt), sqlite.FormatTime(now))
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// FindSessionUser находит пользователя непросроченной сессии по хэшу токена
// и возвращает last_seen_at для sliding expiration. Просроченная или
// отсутствующая сессия мапится на users.ErrInvalidCredentials.
func (store *Store) FindSessionUser(
	ctx context.Context,
	tokenHash [32]byte,
	now time.Time,
) (users.User, time.Time, error) {
	var (
		user        users.User
		idRaw       []byte
		createdAt   string
		updatedAt   string
		lastSeenRaw string
	)
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT u.id, u.login, u.display_name, u.role, u.oidc_issuer, u.oidc_subject,
		       u.created_at, u.updated_at, s.last_seen_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.id = ? AND s.expires_at > ?
	`, tokenHash[:], sqlite.FormatTime(now)).Scan(
		&idRaw,
		&user.Login,
		&user.DisplayName,
		&user.Role,
		&user.OIDCIssuer,
		&user.OIDCSubject,
		&createdAt,
		&updatedAt,
		&lastSeenRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return users.User{}, time.Time{}, users.ErrInvalidCredentials
	}
	if err != nil {
		return users.User{}, time.Time{}, fmt.Errorf("find session user: %w", err)
	}
	if user.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
		return users.User{}, time.Time{}, fmt.Errorf("decode session user ID: %w", err)
	}
	seenAt, err := sqlite.ParseTime(lastSeenRaw)
	if err != nil {
		return users.User{}, time.Time{}, fmt.Errorf("parse session last_seen_at: %w", err)
	}
	return user, seenAt, nil
}

// TouchSession продлевает сессию (sliding expiration): обновляет last_seen_at
// и отодвигает expires_at на ttl от текущего момента.
func (store *Store) TouchSession(ctx context.Context, tokenHash [32]byte, now time.Time, ttl time.Duration) error {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE sessions
		SET last_seen_at = ?, expires_at = ?
		WHERE id = ? AND expires_at > ?
	`, sqlite.FormatTime(now), sqlite.FormatTime(now.Add(ttl)),
		tokenHash[:], sqlite.FormatTime(now))
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return users.ErrInvalidCredentials
	}
	return nil
}

// DeleteSession удаляет одну сессию по хэшу токена (logout).
func (store *Store) DeleteSession(ctx context.Context, tokenHash [32]byte) error {
	_, err := store.db.Writer().ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, tokenHash[:])
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteUserSessions удаляет все сессии пользователя (смена пароля).
func (store *Store) DeleteUserSessions(ctx context.Context, userID uuid.UUID) error {
	_, err := store.db.Writer().ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, sqlite.EncodeUUID(userID))
	if err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DeleteOtherSessions удаляет все сессии пользователя, кроме текущей
// (self-service смена пароля сохраняет сессию текущего устройства).
func (store *Store) DeleteOtherSessions(ctx context.Context, userID uuid.UUID, keepTokenHash [32]byte) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		DELETE FROM sessions WHERE user_id = ? AND id != ?
	`, sqlite.EncodeUUID(userID), keepTokenHash[:])
	if err != nil {
		return fmt.Errorf("delete other sessions: %w", err)
	}
	return nil
}

// GetSettings возвращает JSON-документ настроек пользователя; nil, nil —
// записи ещё нет.
func (store *Store) GetSettings(ctx context.Context, userID uuid.UUID) ([]byte, error) {
	var settings string
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT settings FROM user_settings WHERE user_id = ?
	`, sqlite.EncodeUUID(userID)).Scan(&settings)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load user settings: %w", err)
	}
	return []byte(settings), nil
}

// PutSettings сохраняет JSON-документ настроек пользователя (upsert).
func (store *Store) PutSettings(ctx context.Context, userID uuid.UUID, settings []byte) error {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO user_settings (user_id, settings, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET settings = excluded.settings, updated_at = excluded.updated_at
	`, sqlite.EncodeUUID(userID), string(settings), sqlite.FormatTime(store.now().UTC()))
	if err != nil {
		return fmt.Errorf("save user settings: %w", err)
	}
	return nil
}

// userScanner — общий интерфейс *sql.Row и *sql.Rows для scanUser.
type userScanner interface {
	Scan(dest ...any) error
}

// scanUser читает общий набор колонок пользователя из строки результата:
// декодирует UUID из BLOB и время из текстового RFC3339Nano.
func scanUser(scanner userScanner) (users.User, error) {
	var (
		user      users.User
		idRaw     []byte
		createdAt string
		updatedAt string
	)
	err := scanner.Scan(
		&idRaw,
		&user.Login,
		&user.DisplayName,
		&user.Role,
		&user.OIDCIssuer,
		&user.OIDCSubject,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return users.User{}, err
	}
	if user.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
		return users.User{}, fmt.Errorf("decode user ID: %w", err)
	}
	if user.CreatedAt, err = sqlite.ParseTime(createdAt); err != nil {
		return users.User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	if user.UpdatedAt, err = sqlite.ParseTime(updatedAt); err != nil {
		return users.User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	return user, nil
}

// ensureUserAffected превращает UPDATE без затронутых строк в
// users.ErrUserNotFound.
func ensureUserAffected(result sql.Result, id uuid.UUID) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: %s", users.ErrUserNotFound, id)
	}
	return nil
}

// isUniqueViolation распознаёт нарушение UNIQUE-ограничения modernc.org/sqlite.
func isUniqueViolation(err error) bool {
	var sqliteErr interface{ Error() string }
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return strings.Contains(sqliteErr.Error(), "UNIQUE constraint failed")
}
