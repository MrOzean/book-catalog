package users

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// OPDS-пароли — отдельные отзываемые учётные данные для OPDS-клиентов.
// Именованный пароль привязан к пользователю; в Basic Auth передаются
// обычный логин и этот пароль. Основной пароль аккаунта для OPDS не
// принимается.
const (
	MaxOPDSCredentials    = 100
	MaxOPDSCredentialName = 64
)

// OPDSCredential — метаданные именованного OPDS-пароля без секрета.
type OPDSCredential struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// OPDSCredentialSecret — запись для проверки Basic Auth: ID и PHC-хэш.
type OPDSCredentialSecret struct {
	ID           uuid.UUID
	PasswordHash string
}

// OPDSPasswordPolicy — политика паролей OPDS, задаваемая env.
type OPDSPasswordPolicy string

// Допустимые политики паролей OPDS.
const (
	OPDSPasswordPolicyStandard OPDSPasswordPolicy = "standard"
	OPDSPasswordPolicyStrict   OPDSPasswordPolicy = "strict"
	OPDSPasswordPolicyOff      OPDSPasswordPolicy = "off"
)

// ParseOPDSPasswordPolicy нормализует значение env. Пустая строка даёт
// standard.
func ParseOPDSPasswordPolicy(value string) (OPDSPasswordPolicy, error) {
	switch OPDSPasswordPolicy(strings.ToLower(strings.TrimSpace(value))) {
	case "", OPDSPasswordPolicyStandard:
		return OPDSPasswordPolicyStandard, nil
	case OPDSPasswordPolicyStrict:
		return OPDSPasswordPolicyStrict, nil
	case OPDSPasswordPolicyOff:
		return OPDSPasswordPolicyOff, nil
	default:
		return "", ValidationError("OPDS_PASSWORD_POLICY must be \"standard\", \"strict\" or \"off\"")
	}
}

// Ошибки домена OPDS-паролей.
var (
	ErrOPDSCredentialNotFound  = errors.New("OPDS credential not found")
	ErrOPDSCredentialLimit     = errors.New("too many OPDS credentials")
	ErrOPDSCredentialNameTaken = errors.New("OPDS credential name is already taken")
)

// validateOPDSPassword применяет выбранную политику к паролю OPDS.
// Пароль сверяется с логином: использование логина как пароля запрещено.
func validateOPDSPassword(policy OPDSPasswordPolicy, login, password string) error {
	return validateClientPassword(policy, login, password, "OPDS")
}

// validateClientPassword — общая проверка политики для отзываемых паролей
// внешних клиентов (OPDS, KOSync); label используется в тексте ошибок.
func validateClientPassword(policy OPDSPasswordPolicy, login, password, label string) error {
	if policy == "" {
		policy = OPDSPasswordPolicyStandard
	}
	length := utf8.RuneCountInString(password)
	if length == 0 {
		return ValidationError(label + " password is required")
	}
	if length > 128 {
		return ValidationError(label + " password must be at most 128 characters")
	}
	if policy == OPDSPasswordPolicyOff {
		return nil
	}
	if policy == OPDSPasswordPolicyStrict && length < 12 {
		return ValidationError(label + " password must be at least 12 characters")
	}
	if length < 8 {
		return ValidationError(label + " password must be at least 8 characters")
	}
	if strings.EqualFold(strings.TrimSpace(password), strings.TrimSpace(login)) {
		return ValidationError(label + " password must not match login")
	}
	if policy == OPDSPasswordPolicyStrict {
		var upper, lower, digit, symbol bool
		for _, r := range password {
			switch {
			case unicode.IsUpper(r):
				upper = true
			case unicode.IsLower(r):
				lower = true
			case unicode.IsDigit(r):
				digit = true
			default:
				symbol = true
			}
		}
		classes := 0
		for _, ok := range []bool{upper, lower, digit, symbol} {
			if ok {
				classes++
			}
		}
		if classes < 3 {
			return ValidationError(label + " password must contain at least three character classes")
		}
	}
	return nil
}

// SetOPDSPasswordPolicy задаёт политику паролей OPDS (из env). По умолчанию
// действует standard.
func (service *Service) SetOPDSPasswordPolicy(policy OPDSPasswordPolicy) {
	service.opdsPasswordPolicy = policy
}

// ListOPDSCredentials возвращает именованные OPDS-пароли пользователя без
// хэшей паролей (в порядке создания).
func (service *Service) ListOPDSCredentials(ctx context.Context, userID uuid.UUID) ([]OPDSCredential, error) {
	if userID == uuid.Nil {
		return []OPDSCredential{}, nil
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return nil, err
	}
	credentials, err := service.store.ListOPDSCredentials(ctx, userID)
	if err != nil {
		service.logger.Error("list OPDS credentials failed", "user_id", userID, "error", err)
		return nil, fmt.Errorf("list OPDS credentials: %w", err)
	}
	if credentials == nil {
		credentials = []OPDSCredential{}
	}
	return credentials, nil
}

// CreateOPDSCredential создаёт именованный OPDS-пароль. Пароль задаёт сам
// пользователь; в базе хранится только Argon2id-хэш.
func (service *Service) CreateOPDSCredential(ctx context.Context, userID uuid.UUID, name, password string) (OPDSCredential, error) {
	if userID == uuid.Nil {
		return OPDSCredential{}, ValidationError("OPDS credentials are unavailable in open mode")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return OPDSCredential{}, ValidationError("OPDS credential name is required")
	}
	if utf8.RuneCountInString(name) > MaxOPDSCredentialName {
		return OPDSCredential{}, ValidationError(fmt.Sprintf("OPDS credential name must be at most %d characters", MaxOPDSCredentialName))
	}
	user, err := service.store.GetByID(ctx, userID)
	if err != nil {
		return OPDSCredential{}, err
	}
	if err := validateOPDSPassword(service.opdsPasswordPolicy, user.Login, password); err != nil {
		return OPDSCredential{}, err
	}
	count, err := service.store.CountOPDSCredentials(ctx, userID)
	if err != nil {
		service.logger.Error("count OPDS credentials failed", "user_id", userID, "error", err)
		return OPDSCredential{}, fmt.Errorf("count OPDS credentials: %w", err)
	}
	if count >= MaxOPDSCredentials {
		return OPDSCredential{}, ErrOPDSCredentialLimit
	}
	hash, err := hashPassword(password)
	if err != nil {
		return OPDSCredential{}, err
	}
	credential := OPDSCredential{
		ID:        uuid.Must(uuid.NewV7()),
		Name:      name,
		CreatedAt: service.now().UTC(),
	}
	if err := service.store.CreateOPDSCredential(ctx, userID, credential, hash); err != nil {
		if errors.Is(err, ErrOPDSCredentialNameTaken) {
			return OPDSCredential{}, err
		}
		service.logger.Error("create OPDS credential failed", "user_id", userID, "error", err)
		return OPDSCredential{}, fmt.Errorf("create OPDS credential: %w", err)
	}
	service.logger.Info("OPDS credential created", "user_id", userID, "credential_id", credential.ID, "name", credential.Name)
	return credential, nil
}

// DeleteOPDSCredential отзывает именованный OPDS-пароль пользователя.
func (service *Service) DeleteOPDSCredential(ctx context.Context, userID, credentialID uuid.UUID) error {
	if userID == uuid.Nil || credentialID == uuid.Nil {
		return ErrOPDSCredentialNotFound
	}
	if err := service.store.DeleteOPDSCredential(ctx, userID, credentialID); err != nil {
		if errors.Is(err, ErrOPDSCredentialNotFound) {
			return err
		}
		service.logger.Error("delete OPDS credential failed", "user_id", userID, "credential_id", credentialID, "error", err)
		return fmt.Errorf("delete OPDS credential: %w", err)
	}
	service.logger.Info("OPDS credential revoked", "user_id", userID, "credential_id", credentialID)
	return nil
}

// AuthenticateOPDS проверяет Basic Auth для OPDS: логин пользователя и один
// из его именованных OPDS-паролей. Обычный пароль аккаунта не принимается.
// При ошибке возвращает ErrInvalidCredentials без раскрытия деталей.
func (service *Service) AuthenticateOPDS(ctx context.Context, login, password string) (User, error) {
	login = strings.TrimSpace(login)
	user, err := service.store.FindByLogin(ctx, login)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			equalizeMissingLoginTime(password)
			return User{}, ErrInvalidCredentials
		}
		service.logger.Error("find OPDS user failed", "login", login, "error", err)
		return User{}, fmt.Errorf("find OPDS user: %w", err)
	}
	if strings.TrimSpace(password) == "" {
		equalizeMissingLoginTime(password)
		return User{}, ErrInvalidCredentials
	}
	secrets, err := service.store.ListOPDSCredentialSecrets(ctx, user.ID)
	if err != nil {
		service.logger.Error("load OPDS credentials failed", "user_id", user.ID, "error", err)
		return User{}, fmt.Errorf("load OPDS credentials: %w", err)
	}
	if len(secrets) == 0 {
		equalizeMissingLoginTime(password)
		return User{}, ErrInvalidCredentials
	}
	for _, secret := range secrets {
		if verifyPassword(password, secret.PasswordHash) == nil {
			if err := service.store.TouchOPDSCredential(ctx, user.ID, secret.ID, service.now().UTC()); err != nil {
				service.logger.Warn("touch OPDS credential failed", "user_id", user.ID, "credential_id", secret.ID, "error", err)
			}
			return user, nil
		}
	}
	return User{}, ErrInvalidCredentials
}
