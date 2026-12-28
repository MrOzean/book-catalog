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

// User — локальная учётная запись. OIDC-only пользователи имеют пустой
// PasswordHash и входят только через внешнюю идентичность.
type User struct {
	ID          uuid.UUID `json:"id"`
	Login       string    `json:"login"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        Role      `json:"role"`
	// Identities — привязанные внешние идентичности (OIDC). Заполняется
	// сервисом только в профильных выборках (GetProfile, List), в горячих
	// путях вроде ValidateToken остаётся пустым.
	Identities []Identity `json:"identities,omitempty"`
	// HasPassword — задан ли локальный пароль. Заполняется вместе с
	// Identities; нужен UI, чтобы предлагать установку первого пароля
	// OIDC-only пользователю.
	HasPassword bool      `json:"hasPassword,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Identity — привязка внешней (OIDC) идентичности к локальному пользователю.
// Пара (Issuer, Subject) уникальна глобально: одна внешняя учётная запись
// не может быть привязана к двум локальным.
type Identity struct {
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	CreatedAt time.Time `json:"createdAt"`
}

// Ошибки домена пользователей. ErrInvalidCredentials намеренно общая:
// не различает несуществующий логин и неверный пароль.
var (
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid login or password")
	ErrLoginTaken         = errors.New("login is already taken")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	// ErrOIDCLoginTaken — OIDC-идентичность не привязана ни к кому, а локальный
	// логин из claims уже занят. Нового пользователя не создаём (иначе
	// плодились бы дубликаты-сироты): пользователь должен войти по паролю
	// и привязать OIDC в профиле.
	ErrOIDCLoginTaken = errors.New("a user with this login already exists; sign in with a password and link OIDC in the profile")
	// ErrIdentityInUse — внешняя идентичность уже привязана к другому пользователю.
	ErrIdentityInUse = errors.New("this OIDC identity is linked to another user")
	// ErrIdentityNotFound — такая внешняя идентичность не привязана к пользователю.
	ErrIdentityNotFound = errors.New("OIDC identity is not linked")
	// ErrLastAuthMethod — нельзя отвязать последний способ входа: у пользователя
	// нет ни пароля, ни других идентичностей, и он потеряет доступ.
	ErrLastAuthMethod = errors.New("cannot unlink the last way to sign in")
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
	PasswordHashByID(ctx context.Context, id uuid.UUID) (string, error)
	SetPasswordHash(ctx context.Context, id uuid.UUID, passwordHash string) error
	SetRole(ctx context.Context, id uuid.UUID, role Role) error
	UpdateDisplayName(ctx context.Context, id uuid.UUID, displayName string) error
	// UpdateProfileFields обновляет логин и отображаемое имя (обновление
	// профиля из OIDC-claims). Пустые значения не перезаписывают существующие.
	UpdateProfileFields(ctx context.Context, id uuid.UUID, login, displayName string) error
	// Delete удаляет пользователя; сессии, настройки и привязки удаляются каскадом.
	Delete(ctx context.Context, id uuid.UUID) error

	// FindUserByIdentity находит пользователя по паре issuer/subject внешней
	// идентичности; ErrUserNotFound при отсутствии привязки.
	FindUserByIdentity(ctx context.Context, issuer, subject string) (User, error)
	// CreateWithIdentity атомарно создаёт пользователя и его первую внешнюю
	// идентичность. Коллизия логина мапится на ErrLoginTaken.
	CreateWithIdentity(ctx context.Context, user User, identity Identity) error
	// AddIdentity привязывает внешнюю идентичность к пользователю;
	// ErrIdentityInUse, если она уже привязана к кому-либо.
	AddIdentity(ctx context.Context, userID uuid.UUID, identity Identity) error
	// RemoveIdentity отвязывает внешнюю идентичность; ErrIdentityNotFound,
	// если такой привязки у пользователя нет.
	RemoveIdentity(ctx context.Context, userID uuid.UUID, issuer, subject string) error
	// ReassignIdentity переносит внешнюю идентичность к другому пользователю
	// (сценарий «провайдер заменён, дубликат учётки»); ErrIdentityNotFound,
	// если привязки не существует.
	ReassignIdentity(ctx context.Context, issuer, subject string, toUserID uuid.UUID) error
	// ListIdentities возвращает все привязки пользователя, отсортированные
	// по времени привязки.
	ListIdentities(ctx context.Context, userID uuid.UUID) ([]Identity, error)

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

	// OPDS-пароли: метаданные без хэшей, секреты для проверки Basic Auth,
	// создание/отзыв/отметка последнего использования.
	ListOPDSCredentials(ctx context.Context, userID uuid.UUID) ([]OPDSCredential, error)
	ListOPDSCredentialSecrets(ctx context.Context, userID uuid.UUID) ([]OPDSCredentialSecret, error)
	CountOPDSCredentials(ctx context.Context, userID uuid.UUID) (int64, error)
	CreateOPDSCredential(ctx context.Context, userID uuid.UUID, credential OPDSCredential, passwordHash string) error
	DeleteOPDSCredential(ctx context.Context, userID, credentialID uuid.UUID) error
	TouchOPDSCredential(ctx context.Context, userID, credentialID uuid.UUID, now time.Time) error

	// Пароли устройств KOSync: хранят Argon2id-хэш от клиентского MD5-ключа.
	ListKOSyncCredentials(ctx context.Context, userID uuid.UUID) ([]KOSyncCredential, error)
	ListKOSyncCredentialSecrets(ctx context.Context, userID uuid.UUID) ([]KOSyncCredentialSecret, error)
	CountKOSyncCredentials(ctx context.Context, userID uuid.UUID) (int64, error)
	CreateKOSyncCredential(ctx context.Context, userID uuid.UUID, credential KOSyncCredential, keyHash string) error
	DeleteKOSyncCredential(ctx context.Context, userID, credentialID uuid.UUID) error
	TouchKOSyncCredential(ctx context.Context, userID, credentialID uuid.UUID, now time.Time) error
}
