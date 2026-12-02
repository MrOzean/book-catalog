// Package users — локальные пользователи, сессии и внешняя OIDC-идентичность.
// Пользовательские данные живут в отдельной users.sqlite, чтобы перестроение
// каталога их не затрагивало. Сервис является единственной точкой, через
// которую HTTP-слой и OIDC-клиент создают и проверяют сессии.
package users

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "users") }

// Role — роль локального пользователя: полный доступ (admin) или чтение (reader).
type Role string

// Допустимые значения Role.
const (
	RoleAdmin  Role = "admin"
	RoleReader Role = "reader"
)

// valid сообщает, что роль входит в допустимый набор.
func (role Role) valid() bool {
	return role == RoleAdmin || role == RoleReader
}

// User — локальная учётная запись. OIDC-пользователи имеют пустой
// PasswordHash и заполненную пару OIDCIssuer/OIDCSubject.
type User struct {
	ID          uuid.UUID `json:"id"`
	Login       string    `json:"login"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        Role      `json:"role"`
	OIDCIssuer  string    `json:"oidcIssuer,omitempty"`
	OIDCSubject string    `json:"oidcSubject,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Ошибки домена пользователей. ErrInvalidCredentials намеренно общая:
// не различает несуществующий логин и неверный пароль.
var (
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid login or password")
	ErrLoginTaken         = errors.New("login is already taken")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	// ErrNoLocalPassword — у пользователя нет локального пароля (OIDC-only),
	// self-service смена пароля невозможна.
	ErrNoLocalPassword = errors.New("user has no local password")
	// ErrCannotDeleteSelf — администратор не может удалить собственную учётную запись.
	ErrCannotDeleteSelf = errors.New("cannot delete own account")
	// ErrLastAdmin — нельзя удалить последнего администратора: иначе системой
	// некому будет управлять.
	ErrLastAdmin = errors.New("cannot delete the last admin")
)

// ValidationError — некорректный ввод пользователя (логин, роль), в отличие
// от ошибок инфраструктуры.
type ValidationError string

func (err ValidationError) Error() string {
	return string(err)
}

// CreateUserInput — входные данные для создания локального пользователя.
type CreateUserInput struct {
	Login       string
	Password    string
	Role        Role
	DisplayName string
}

// Session — выданная клиенту сессия. Token виден только один раз при login;
// в базе хранится SHA-256 от токена.
type Session struct {
	Token     string
	UserID    uuid.UUID
	ExpiresAt time.Time
}

// Store — персистентность users.sqlite. Контракт нужен сервису; SQLite —
// реализация в подпакете sqlite.
type Store interface {
	Count(ctx context.Context) (int64, error)
	// CountAdmins возвращает число пользователей с ролью admin — нужно,
	// чтобы не дать удалить последнего администратора.
	CountAdmins(ctx context.Context) (int64, error)
	Create(ctx context.Context, user User, passwordHash string) error
	List(ctx context.Context) ([]User, error)
	GetByID(ctx context.Context, id uuid.UUID) (User, error)
	FindByLogin(ctx context.Context, login string) (User, error)
	FindByOIDCIdentity(ctx context.Context, issuer, subject string) (User, error)
	PasswordHashByID(ctx context.Context, id uuid.UUID) (string, error)
	SetPasswordHash(ctx context.Context, id uuid.UUID, passwordHash string) error
	SetRole(ctx context.Context, id uuid.UUID, role Role) error
	UpdateDisplayName(ctx context.Context, id uuid.UUID, displayName string) error
	// Delete удаляет пользователя; сессии и настройки удаляются каскадом.
	Delete(ctx context.Context, id uuid.UUID) error
	// CreateOIDCUser создаёт или обновляет пользователя по внешней
	// идентичности. Login обязан быть уникальным: при коллизии store
	// возвращает ErrLoginTaken, сервис тогда подбирает другой логин.
	CreateOIDCUser(ctx context.Context, user User) (uuid.UUID, error)
	UpdateOIDCProfile(ctx context.Context, id uuid.UUID, login, displayName string) error

	CreateSession(ctx context.Context, tokenHash [32]byte, userID uuid.UUID, now, expiresAt time.Time) error
	// FindSessionUser возвращает пользователя и last_seen_at активной сессии.
	FindSessionUser(ctx context.Context, tokenHash [32]byte, now time.Time) (User, time.Time, error)
	// TouchSession продлевает сессию: last_seen_at = now, expires_at = now+ttl.
	TouchSession(ctx context.Context, tokenHash [32]byte, now time.Time, ttl time.Duration) error
	DeleteSession(ctx context.Context, tokenHash [32]byte) error
	// DeleteUserSessions завершает все сессии пользователя (смена пароля админом).
	DeleteUserSessions(ctx context.Context, userID uuid.UUID) error
	// DeleteOtherSessions завершает все сессии пользователя, кроме текущей
	// (self-service смена пароля не должна разлогинивать само устройство).
	DeleteOtherSessions(ctx context.Context, userID uuid.UUID, keepTokenHash [32]byte) error

	// GetSettings возвращает JSON-документ настроек пользователя; nil, nil —
	// настройки ещё не сохранялись.
	GetSettings(ctx context.Context, userID uuid.UUID) ([]byte, error)
	// PutSettings сохраняет JSON-документ настроек пользователя (upsert).
	PutSettings(ctx context.Context, userID uuid.UUID, settings []byte) error
}
