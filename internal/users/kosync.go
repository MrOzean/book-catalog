package users

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Пароли устройств KOSync (M5 KOReader): отдельные отзываемые пароли,
// привязанные к пользователю. Клиент KOReader вводит этот пароль в диалоге
// входа KOSync и отправляет на сервер только его MD5 (x-auth-key), поэтому
// в базе хранится Argon2id-хэш от MD5-ключа, а основной пароль аккаунта и
// OPDS-пароли для KOSync не принимаются.
const (
	MaxKOSyncCredentials    = 100
	MaxKOSyncCredentialName = 64
)

// KOSyncCredential — метаданные именованного пароля устройства без секрета.
type KOSyncCredential struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// KOSyncCredentialSecret — запись для проверки x-auth-key: ID и PHC-хэш
// от клиентского MD5-ключа.
type KOSyncCredentialSecret struct {
	ID           uuid.UUID
	PasswordHash string
}

// Ошибки домена паролей устройств KOSync.
var (
	ErrKOSyncCredentialNotFound  = errors.New("KOSync credential not found")
	ErrKOSyncCredentialLimit     = errors.New("too many KOSync credentials")
	ErrKOSyncCredentialNameTaken = errors.New("KOSync credential name is already taken")
)

// SetKOSyncPasswordPolicy задаёт политику паролей устройств KOSync (из env).
// По умолчанию действует standard.
func (service *Service) SetKOSyncPasswordPolicy(policy OPDSPasswordPolicy) {
	service.kosyncPasswordPolicy = policy
}

// KOSyncKeyHex возвращает lowercase hex MD5 пароля — значение, которое
// клиент KOReader передаёт в поле password при регистрации и в заголовке
// x-auth-key при запросах.
func KOSyncKeyHex(password string) string {
	sum := md5.Sum([]byte(password))
	return hex.EncodeToString(sum[:])
}

// ListKOSyncCredentials возвращает метаданные паролей устройств пользователя
// без хэшей в порядке создания.
func (service *Service) ListKOSyncCredentials(ctx context.Context, userID uuid.UUID) ([]KOSyncCredential, error) {
	if userID == uuid.Nil {
		return []KOSyncCredential{}, nil
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return nil, err
	}
	credentials, err := service.store.ListKOSyncCredentials(ctx, userID)
	if err != nil {
		service.logger.Error("list KOSync credentials failed", "user_id", userID, "error", err)
		return nil, fmt.Errorf("list KOSync credentials: %w", err)
	}
	if credentials == nil {
		credentials = []KOSyncCredential{}
	}
	return credentials, nil
}

// CreateKOSyncCredential создаёт именованный пароль устройства KOSync.
// Пароль задаёт пользователь; в базе сохраняется только Argon2id-хэш от его MD5.
func (service *Service) CreateKOSyncCredential(ctx context.Context, userID uuid.UUID, name, password string) (KOSyncCredential, error) {
	if userID == uuid.Nil {
		return KOSyncCredential{}, ValidationError("KOSync credentials are unavailable in open mode")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return KOSyncCredential{}, ValidationError("KOSync credential name is required")
	}
	if utf8.RuneCountInString(name) > MaxKOSyncCredentialName {
		return KOSyncCredential{}, ValidationError(fmt.Sprintf("KOSync credential name must be at most %d characters", MaxKOSyncCredentialName))
	}
	user, err := service.store.GetByID(ctx, userID)
	if err != nil {
		return KOSyncCredential{}, err
	}
	if err := validateClientPassword(service.kosyncPasswordPolicy, user.Login, password, "KOSync"); err != nil {
		return KOSyncCredential{}, err
	}
	count, err := service.store.CountKOSyncCredentials(ctx, userID)
	if err != nil {
		service.logger.Error("count KOSync credentials failed", "user_id", userID, "error", err)
		return KOSyncCredential{}, fmt.Errorf("count KOSync credentials: %w", err)
	}
	if count >= MaxKOSyncCredentials {
		return KOSyncCredential{}, ErrKOSyncCredentialLimit
	}
	hash, err := hashPassword(KOSyncKeyHex(password))
	if err != nil {
		return KOSyncCredential{}, err
	}
	credential := KOSyncCredential{
		ID:        uuid.Must(uuid.NewV7()),
		Name:      name,
		CreatedAt: service.now().UTC(),
	}
	if err := service.store.CreateKOSyncCredential(ctx, userID, credential, hash); err != nil {
		if errors.Is(err, ErrKOSyncCredentialNameTaken) {
			return KOSyncCredential{}, err
		}
		service.logger.Error("create KOSync credential failed", "user_id", userID, "error", err)
		return KOSyncCredential{}, fmt.Errorf("create KOSync credential: %w", err)
	}
	service.logger.Info("KOSync credential created", "user_id", userID, "credential_id", credential.ID, "name", credential.Name)
	return credential, nil
}

// DeleteKOSyncCredential отзывает именованный пароль устройства KOSync.
func (service *Service) DeleteKOSyncCredential(ctx context.Context, userID, credentialID uuid.UUID) error {
	if userID == uuid.Nil || credentialID == uuid.Nil {
		return ErrKOSyncCredentialNotFound
	}
	if err := service.store.DeleteKOSyncCredential(ctx, userID, credentialID); err != nil {
		if errors.Is(err, ErrKOSyncCredentialNotFound) {
			return err
		}
		service.logger.Error("delete KOSync credential failed", "user_id", userID, "credential_id", credentialID, "error", err)
		return fmt.Errorf("delete KOSync credential: %w", err)
	}
	service.logger.Info("KOSync credential revoked", "user_id", userID, "credential_id", credentialID)
	return nil
}

// AuthenticateKOSync проверяет заголовки x-auth-user и x-auth-key KOSync:
// логин пользователя и ключ устройства (MD5 пароля устройства, сравнение
// побайтово точное — регистр hex имеет значение, как в эталонном сервере).
// Основной пароль аккаунта и его OPDS-пароли не принимаются. При ошибке
// возвращает ErrInvalidCredentials без раскрытия деталей.
func (service *Service) AuthenticateKOSync(ctx context.Context, login, key string) (User, error) {
	login = strings.TrimSpace(login)
	user, err := service.store.FindByLogin(ctx, login)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			equalizeMissingLoginTime(key)
			return User{}, ErrInvalidCredentials
		}
		service.logger.Error("find KOSync user failed", "login", login, "error", err)
		return User{}, fmt.Errorf("find KOSync user: %w", err)
	}
	if key == "" {
		equalizeMissingLoginTime(key)
		return User{}, ErrInvalidCredentials
	}
	secrets, err := service.store.ListKOSyncCredentialSecrets(ctx, user.ID)
	if err != nil {
		service.logger.Error("load KOSync credentials failed", "user_id", user.ID, "error", err)
		return User{}, fmt.Errorf("load KOSync credentials: %w", err)
	}
	if len(secrets) == 0 {
		equalizeMissingLoginTime(key)
		return User{}, ErrInvalidCredentials
	}
	for _, secret := range secrets {
		if verifyPassword(key, secret.PasswordHash) == nil {
			if err := service.store.TouchKOSyncCredential(ctx, user.ID, secret.ID, service.now().UTC()); err != nil {
				service.logger.Warn("touch KOSync credential failed", "user_id", user.ID, "credential_id", secret.ID, "error", err)
			}
			return user, nil
		}
	}
	return User{}, ErrInvalidCredentials
}
