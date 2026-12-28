package users

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

// SessionTTL по умолчанию — срок жизни сессии. Сессия продлевается при
// активности (sliding expiration), поэтому TTL применяется от последнего
// запроса. Нормальный сценарий UI: скачал книгу, читал офлайн неделю,
// переподключился — сессия жива и синхронизация работает без повторного входа.
const DefaultSessionTTL = 180 * 24 * time.Hour

// sessionTouchInterval ограничивает частоту UPDATE last_seen_at: не чаще
// одного раза в минуту на сессию.
const sessionTouchInterval = time.Minute

// ExternalIdentity — подтверждённая OIDC-клиентом внешняя идентичность.
type ExternalIdentity struct {
	Issuer      string
	Subject     string
	Login       string
	DisplayName string
	Admin       bool
	// RoleMapped — провайдер настроен на маппинг роли из claim
	// (AdminClaim/AdminValue заданы). Только тогда роль обновляется
	// при повторных входах; иначе ролью управляет администратор.
	RoleMapped bool
}

// Service — сценарии работы с пользователями и сессиями.
type Service struct {
	store                Store
	logger               *slog.Logger
	now                  func() time.Time
	sessionTTL           time.Duration
	hasUsers             atomic.Bool
	opdsPasswordPolicy   OPDSPasswordPolicy
	kosyncPasswordPolicy OPDSPasswordPolicy
}

// NewService создаёт сервис пользователей. Некорректный (<= 0) sessionTTL
// заменяется на DefaultSessionTTL.
func NewService(store Store, logger *slog.Logger, sessionTTL time.Duration) *Service {
	if sessionTTL <= 0 {
		sessionTTL = DefaultSessionTTL
	}
	return &Service{store: store, logger: logger, now: time.Now, sessionTTL: sessionTTL}
}

// LoadHasUsers восстанавливает флаг наличия пользователей после старта.
// В open mode (пользователей нет) API не требует авторизации.
func (service *Service) LoadHasUsers(ctx context.Context) error {
	count, err := service.store.Count(ctx)
	if err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	service.hasUsers.Store(count > 0)
	return nil
}

// HasUsers сообщает, создан ли хотя бы один пользователь (флаг в памяти,
// обновляется при создании и загрузке).
func (service *Service) HasUsers() bool {
	return service.hasUsers.Load()
}

// BootstrapAdmin создаёт администратора из env при первом старте, пока в
// базе нет ни одного пользователя. Пустые login/password отключают bootstrap.
func (service *Service) BootstrapAdmin(ctx context.Context, login, password string) error {
	login = strings.TrimSpace(login)
	if login == "" || password == "" {
		return nil
	}
	if service.HasUsers() {
		return nil
	}
	if _, err := service.Create(ctx, CreateUserInput{
		Login:    login,
		Password: password,
		Role:     RoleAdmin,
	}); err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}
	service.logger.Info("bootstrap admin user created", "login", login)
	return nil
}

// ResetAdmin создаёт или сбрасывает локального админа: гарантирует роль
// admin и устанавливает новый пароль, завершая все сессии этого пользователя.
// Это способ восстановить доступ, когда admin утрачен, без правки users.sqlite.
func (service *Service) ResetAdmin(ctx context.Context, login, password string) (User, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		login = "admin"
	}
	if len(password) < 8 {
		return User{}, ErrWeakPassword
	}

	existing, err := service.store.FindByLogin(ctx, login)
	if errors.Is(err, ErrUserNotFound) {
		user, err := service.Create(ctx, CreateUserInput{
			Login:    login,
			Password: password,
			Role:     RoleAdmin,
		})
		if err != nil {
			return User{}, fmt.Errorf("create admin: %w", err)
		}
		service.logger.Info("admin user created", "login", login)
		return user, nil
	}
	if err != nil {
		return User{}, fmt.Errorf("find admin: %w", err)
	}

	if existing.Role != RoleAdmin {
		if err := service.store.SetRole(ctx, existing.ID, RoleAdmin); err != nil {
			return User{}, fmt.Errorf("promote to admin: %w", err)
		}
	}
	if err := service.SetPassword(ctx, existing.ID, password); err != nil {
		return User{}, fmt.Errorf("reset admin password: %w", err)
	}
	service.logger.Info("admin password reset", "login", login)
	return service.store.GetByID(ctx, existing.ID)
}

func (service *Service) Create(ctx context.Context, input CreateUserInput) (User, error) {
	login := strings.TrimSpace(input.Login)
	if login == "" {
		return User{}, ValidationError("login is required")
	}
	if len(login) > 64 {
		return User{}, ValidationError("login must be at most 64 characters")
	}
	if input.Role == "" {
		input.Role = RoleReader
	}
	if !input.Role.valid() {
		return User{}, ValidationError("role must be \"admin\" or \"reader\"")
	}
	if len(input.Password) < 8 {
		return User{}, ErrWeakPassword
	}
	hash, err := hashPassword(input.Password)
	if err != nil {
		return User{}, err
	}
	user := User{
		ID:          uuid.Must(uuid.NewV7()),
		Login:       login,
		DisplayName: strings.TrimSpace(input.DisplayName),
		Role:        input.Role,
		CreatedAt:   service.now().UTC(),
		UpdatedAt:   service.now().UTC(),
	}
	if err := service.store.Create(ctx, user, hash); err != nil {
		if errors.Is(err, ErrLoginTaken) {
			return User{}, err
		}
		service.logger.Error("create user failed", "login", login, "error", err)
		return User{}, fmt.Errorf("create user: %w", err)
	}
	service.hasUsers.Store(true)
	service.logger.Info("user created", "user_id", user.ID, "login", login, "role", user.Role)
	return user, nil
}

// List возвращает всех пользователей, отсортированных по логину
// (без учёта регистра). Каждый дополняется привязками OIDC и признаком
// пароля (админке нужно видеть способы входа). Пустая база даёт пустой
// срез, не nil.
func (service *Service) List(ctx context.Context) ([]User, error) {
	usersList, err := service.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	if usersList == nil {
		usersList = []User{}
	}
	for index := range usersList {
		if err := service.populateProfile(ctx, &usersList[index]); err != nil {
			return nil, err
		}
	}
	return usersList, nil
}

// SetPassword устанавливает новый пароль и завершает все сессии
// пользователя (см. DeleteUserSessions ниже).
func (service *Service) SetPassword(ctx context.Context, userID uuid.UUID, password string) error {
	if len(password) < 8 {
		return ErrWeakPassword
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	if err := service.store.SetPasswordHash(ctx, userID, hash); err != nil {
		service.logger.Error("set password hash failed", "user_id", userID, "error", err)
		return fmt.Errorf("set password: %w", err)
	}
	// Смена пароля завершает все существующие сессии пользователя: украденный
	// токен не должен работать после того, как владелец сменил пароль.
	if err := service.store.DeleteUserSessions(ctx, userID); err != nil {
		service.logger.Warn("delete sessions after password change failed", "userId", userID, "error", err)
	}
	return nil
}

// UpdateProfile меняет отображаемое имя самого пользователя и возвращает
// обновлённую учётную запись.
func (service *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, displayName string) (User, error) {
	displayName = strings.TrimSpace(displayName)
	if len(displayName) > 128 {
		return User{}, ValidationError("display name must be at most 128 characters")
	}
	if err := service.store.UpdateDisplayName(ctx, userID, displayName); err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return User{}, err
		}
		service.logger.Error("update profile failed", "user_id", userID, "error", err)
		return User{}, fmt.Errorf("update profile: %w", err)
	}
	return service.store.GetByID(ctx, userID)
}

// ChangeOwnPassword меняет пароль самого пользователя с проверкой текущего.
// Текущая сессия (currentToken) сохраняется, остальные завершаются: смена
// пароля должна выкинуть потенциально украденные сессии, но не само устройство.
func (service *Service) ChangeOwnPassword(ctx context.Context, userID uuid.UUID, currentPassword, newPassword, currentToken string) error {
	passwordHash, err := service.store.PasswordHashByID(ctx, userID)
	if err != nil {
		return err
	}
	// У OIDC-only пользователя локального пароля ещё нет: активная сессия
	// уже подтвердила личность, поэтому первый пароль задаётся без текущего.
	// Это страховка на случай недоступности OIDC-провайдера.
	if passwordHash != "" {
		if err := verifyPassword(currentPassword, passwordHash); err != nil {
			return err
		}
	}
	if len(newPassword) < 8 {
		return ErrWeakPassword
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := service.store.SetPasswordHash(ctx, userID, hash); err != nil {
		service.logger.Error("change own password failed", "user_id", userID, "error", err)
		return fmt.Errorf("change password: %w", err)
	}
	if tokenHash, decodeErr := decodeToken(currentToken); decodeErr == nil {
		if err := service.store.DeleteOtherSessions(ctx, userID, tokenHash); err != nil {
			service.logger.Warn("delete other sessions failed", "userId", userID, "error", err)
		}
	} else if err := service.store.DeleteUserSessions(ctx, userID); err != nil {
		service.logger.Warn("delete sessions after password change failed", "userId", userID, "error", err)
	}
	service.logger.Info("user changed own password", "user_id", userID)
	return nil
}

// DeleteUser удаляет пользователя вместе с сессиями и настройками. Нельзя
// удалить собственную учётную запись и последнего администратора (поэтому
// через DeleteUser база не может опустеть и auto-режим не откроется сам).
func (service *Service) DeleteUser(ctx context.Context, actorID, userID uuid.UUID) error {
	if actorID == userID {
		return ErrCannotDeleteSelf
	}
	target, err := service.store.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if target.Role == RoleAdmin {
		admins, err := service.store.CountAdmins(ctx)
		if err != nil {
			return fmt.Errorf("count admins: %w", err)
		}
		if admins <= 1 {
			return ErrLastAdmin
		}
	}
	if err := service.store.Delete(ctx, userID); err != nil {
		service.logger.Error("delete user failed", "user_id", userID, "error", err)
		return fmt.Errorf("delete user: %w", err)
	}
	count, err := service.store.Count(ctx)
	if err != nil {
		service.logger.Warn("count users after delete failed", "error", err)
	} else {
		service.hasUsers.Store(count > 0)
	}
	service.logger.Info("user deleted", "user_id", userID, "login", target.Login)
	return nil
}

// MaxSettingsSize ограничивает размер JSON-документа настроек пользователя.
const MaxSettingsSize = 64 << 10

// GetSettings возвращает JSON-документ настроек пользователя. Пока настройки
// не сохранялись, возвращается пустой объект {}.
func (service *Service) GetSettings(ctx context.Context, userID uuid.UUID) ([]byte, error) {
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return nil, err
	}
	settings, err := service.store.GetSettings(ctx, userID)
	if err != nil {
		service.logger.Error("load settings failed", "user_id", userID, "error", err)
		return nil, fmt.Errorf("load settings: %w", err)
	}
	if len(settings) == 0 {
		return []byte("{}"), nil
	}
	return settings, nil
}

// PutSettings сохраняет JSON-документ настроек пользователя. Документ обязан
// быть JSON-объектом разумного размера — это защита от мусора и переполнения.
func (service *Service) PutSettings(ctx context.Context, userID uuid.UUID, settings []byte) error {
	if len(settings) == 0 || len(settings) > MaxSettingsSize {
		return ValidationError("settings must be a JSON object of at most 64 KiB")
	}
	var document map[string]any
	if err := json.Unmarshal(settings, &document); err != nil {
		return ValidationError("settings must be a valid JSON object")
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return err
	}
	if err := service.store.PutSettings(ctx, userID, settings); err != nil {
		service.logger.Error("save settings failed", "user_id", userID, "error", err)
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}

// SetRole меняет роль существующего пользователя.
func (service *Service) SetRole(ctx context.Context, userID uuid.UUID, role Role) error {
	if !role.valid() {
		return ValidationError("role must be \"admin\" or \"reader\"")
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return err
	}
	if err := service.store.SetRole(ctx, userID, role); err != nil {
		service.logger.Error("set role failed", "user_id", userID, "error", err)
		return fmt.Errorf("set role: %w", err)
	}
	service.logger.Info("user role changed", "user_id", userID, "role", role)
	return nil
}

// Login проверяет пароль и выдаёт новую сессию. Rate limit выполняется
// HTTP-слоем до вызова Login.
func (service *Service) Login(ctx context.Context, login, password string) (Session, User, error) {
	user, err := service.store.FindByLogin(ctx, strings.TrimSpace(login))
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			// Одинаковое сообщение и для несуществующего логина, и для
			// неверного пароля, чтобы не раскрывать существование логина.
			equalizeMissingLoginTime(password)
			return Session{}, User{}, ErrInvalidCredentials
		}
		service.logger.Error("find user by login failed", "login", login, "error", err)
		return Session{}, User{}, fmt.Errorf("find user: %w", err)
	}
	passwordHash, err := service.store.PasswordHashByID(ctx, user.ID)
	if err != nil {
		service.logger.Error("load password hash failed", "user_id", user.ID, "error", err)
		return Session{}, User{}, fmt.Errorf("load password hash: %w", err)
	}
	if passwordHash == "" {
		// Пользователь без пароля (OIDC-only) локально не логинится.
		return Session{}, User{}, ErrInvalidCredentials
	}
	if err := verifyPassword(password, passwordHash); err != nil {
		return Session{}, User{}, err
	}
	session, err := service.createSession(ctx, user.ID)
	if err != nil {
		return Session{}, User{}, err
	}
	return session, user, nil
}

// ValidateToken проверяет токен сессии и возвращает пользователя.
func (service *Service) ValidateToken(ctx context.Context, token string) (User, error) {
	tokenHash, err := decodeToken(token)
	if err != nil {
		return User{}, err
	}
	user, lastSeenAt, err := service.store.FindSessionUser(ctx, tokenHash, service.now().UTC())
	if err != nil {
		// Горячий путь: невалидные/просроченные токены — норма, детали
		// ошибки глушим, чтобы не засорять лог на каждый запрос.
		logger().Warn("session token validation failed")
		return User{}, err
	}
	// Sliding expiration: продлеваем сессию не чаще раза в минуту, чтобы
	// не писать в users.sqlite на каждый запрос.
	if service.now().Sub(lastSeenAt) >= sessionTouchInterval {
		if err := service.store.TouchSession(ctx, tokenHash, service.now().UTC(), service.sessionTTL); err != nil {
			service.logger.Warn("touch session failed", "user_id", user.ID, "error", err)
		}
	}
	return user, nil
}

// Logout завершает сессию по токену (удаляет её хэш из базы).
func (service *Service) Logout(ctx context.Context, token string) error {
	tokenHash, err := decodeToken(token)
	if err != nil {
		return err
	}
	if err := service.store.DeleteSession(ctx, tokenHash); err != nil {
		service.logger.Warn("delete session failed", "error", err)
		return err
	}
	return nil
}

// CreateOIDCSession выдаёт сессию после успешного OIDC-входа.
func (service *Service) CreateOIDCSession(ctx context.Context, userID uuid.UUID) (Session, error) {
	return service.createSession(ctx, userID)
}

// createSession генерирует токен сессии (32 случайных байта, base64url),
// сохраняет в базе его SHA-256 с expiration now+sessionTTL и возвращает
// клиентский токен (в базе токен в открытом виде не хранится).
func (service *Service) createSession(ctx context.Context, userID uuid.UUID) (Session, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256(raw)
	expiresAt := service.now().UTC().Add(service.sessionTTL)
	if err := service.store.CreateSession(ctx, hash, userID, service.now().UTC(), expiresAt); err != nil {
		service.logger.Error("create session failed", "user_id", userID, "error", err)
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	return Session{Token: token, UserID: userID, ExpiresAt: expiresAt}, nil
}

// UpsertOIDCUser находит или создаёт пользователя по OIDC-идентичности.
// Если идентичность не привязана, а логин из claims уже занят, новый
// пользователь НЕ создаётся (иначе смена провайдера плодила бы учётки-
// сироты): возвращается ErrOIDCLoginTaken, и пользователь привязывает
// OIDC к существующей учётке через профиль.
func (service *Service) UpsertOIDCUser(ctx context.Context, identity ExternalIdentity) (User, error) {
	if identity.Issuer == "" || identity.Subject == "" {
		return User{}, ValidationError("OIDC issuer and subject are required")
	}
	existing, err := service.store.FindUserByIdentity(ctx, identity.Issuer, identity.Subject)
	if err == nil {
		login := sanitizeLogin(identity.Login)
		if login != "" && login != existing.Login {
			if free, lookupErr := service.store.FindByLogin(ctx, login); lookupErr == nil && free.ID != existing.ID {
				login = ""
			} else if lookupErr != nil && !errors.Is(lookupErr, ErrUserNotFound) {
				return User{}, fmt.Errorf("check login collision: %w", lookupErr)
			}
		} else {
			login = ""
		}
		displayName := strings.TrimSpace(identity.DisplayName)
		if login != "" || (displayName != "" && displayName != existing.DisplayName) {
			if updateErr := service.store.UpdateProfileFields(ctx, existing.ID, login, displayName); updateErr != nil {
				service.logger.Error("update OIDC profile failed", "user_id", existing.ID, "error", updateErr)
				return User{}, fmt.Errorf("update OIDC profile: %w", updateErr)
			}
			if login != "" {
				existing.Login = login
			}
			if displayName != "" {
				existing.DisplayName = displayName
			}
		}
		// Роль перечитывается из admin-claim при каждом входе, но только
		// если маппинг настроен: иначе локальное назначение ролей
		// администратором затиралось бы каждым OIDC-логином.
		if identity.RoleMapped {
			desired := RoleReader
			if identity.Admin {
				desired = RoleAdmin
			}
			if existing.Role != desired {
				if roleErr := service.store.SetRole(ctx, existing.ID, desired); roleErr != nil {
					service.logger.Error("update OIDC role failed", "user_id", existing.ID, "error", roleErr)
					return User{}, fmt.Errorf("update OIDC role: %w", roleErr)
				}
				service.logger.Info("OIDC user role updated from claim", "user_id", existing.ID, "role", desired)
				existing.Role = desired
			}
		}
		return existing, nil
	}
	if !errors.Is(err, ErrUserNotFound) {
		service.logger.Error("find OIDC user failed", "issuer", identity.Issuer, "error", err)
		return User{}, fmt.Errorf("find OIDC user: %w", err)
	}

	login := sanitizeLogin(identity.Login)
	if login == "" {
		login = "user"
	}
	if _, lookupErr := service.store.FindByLogin(ctx, login); lookupErr == nil {
		// Логин занят другой учёткой: возможно, это тот же человек после
		// смены провайдера. Дубликат не создаём — пусть войдёт по паролю
		// и привяжет OIDC в профиле (или администратор перенесёт привязку).
		service.logger.Info("OIDC login conflicts with existing user", "login", login, "issuer", identity.Issuer)
		return User{}, ErrOIDCLoginTaken
	} else if !errors.Is(lookupErr, ErrUserNotFound) {
		return User{}, fmt.Errorf("check login collision: %w", lookupErr)
	}

	role := RoleReader
	if identity.Admin {
		role = RoleAdmin
	}
	user := User{
		ID:          uuid.Must(uuid.NewV7()),
		Login:       login,
		DisplayName: strings.TrimSpace(identity.DisplayName),
		Role:        role,
		CreatedAt:   service.now().UTC(),
		UpdatedAt:   service.now().UTC(),
	}
	newIdentity := Identity{
		Issuer:    identity.Issuer,
		Subject:   identity.Subject,
		CreatedAt: service.now().UTC(),
	}
	if err := service.store.CreateWithIdentity(ctx, user, newIdentity); err != nil {
		if errors.Is(err, ErrLoginTaken) {
			// Гонка: логин заняли между проверкой и вставкой.
			return User{}, ErrOIDCLoginTaken
		}
		service.logger.Error("create OIDC user failed", "login", user.Login, "issuer", identity.Issuer, "error", err)
		return User{}, fmt.Errorf("create OIDC user: %w", err)
	}
	service.hasUsers.Store(true)
	service.logger.Info("OIDC user provisioned", "login", user.Login, "issuer", identity.Issuer, "role", string(user.Role))
	return user, nil
}

// GetProfile возвращает пользователя с привязанными идентичностями и
// признаком локального пароля — полное представление для страницы профиля.
func (service *Service) GetProfile(ctx context.Context, userID uuid.UUID) (User, error) {
	user, err := service.store.GetByID(ctx, userID)
	if err != nil {
		return User{}, err
	}
	if err := service.populateProfile(ctx, &user); err != nil {
		return User{}, err
	}
	return user, nil
}

// populateProfile дополняет пользователя привязками OIDC и признаком
// локального пароля.
func (service *Service) populateProfile(ctx context.Context, user *User) error {
	identities, err := service.store.ListIdentities(ctx, user.ID)
	if err != nil {
		service.logger.Error("list OIDC identities failed", "user_id", user.ID, "error", err)
		return fmt.Errorf("list OIDC identities: %w", err)
	}
	user.Identities = identities
	passwordHash, err := service.store.PasswordHashByID(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("load password hash: %w", err)
	}
	user.HasPassword = passwordHash != ""
	return nil
}

// LinkOIDCIdentity привязывает внешнюю идентичность к существующему
// пользователю (self-service из профиля). Занятая другим пользователем
// идентичность возвращает ErrIdentityInUse.
func (service *Service) LinkOIDCIdentity(ctx context.Context, userID uuid.UUID, identity ExternalIdentity) (User, error) {
	if identity.Issuer == "" || identity.Subject == "" {
		return User{}, ValidationError("OIDC issuer and subject are required")
	}
	if _, err := service.store.GetByID(ctx, userID); err != nil {
		return User{}, err
	}
	newIdentity := Identity{
		Issuer:    identity.Issuer,
		Subject:   identity.Subject,
		CreatedAt: service.now().UTC(),
	}
	if err := service.store.AddIdentity(ctx, userID, newIdentity); err != nil {
		if !errors.Is(err, ErrIdentityInUse) {
			service.logger.Error("link OIDC identity failed", "user_id", userID, "error", err)
			return User{}, fmt.Errorf("link OIDC identity: %w", err)
		}
		return User{}, err
	}
	service.logger.Info("OIDC identity linked", "user_id", userID, "issuer", identity.Issuer)
	return service.GetProfile(ctx, userID)
}

// UnlinkOIDCIdentity отвязывает внешнюю идентичность от пользователя.
// Последний способ входа отвязать нельзя (ErrLastAuthMethod): иначе
// пользователь без пароля потеряет доступ к учётке.
func (service *Service) UnlinkOIDCIdentity(ctx context.Context, userID uuid.UUID, issuer, subject string) error {
	passwordHash, err := service.store.PasswordHashByID(ctx, userID)
	if err != nil {
		return err
	}
	identities, err := service.store.ListIdentities(ctx, userID)
	if err != nil {
		service.logger.Error("list OIDC identities failed", "user_id", userID, "error", err)
		return fmt.Errorf("list OIDC identities: %w", err)
	}
	if passwordHash == "" && len(identities) <= 1 {
		return ErrLastAuthMethod
	}
	if err := service.store.RemoveIdentity(ctx, userID, issuer, subject); err != nil {
		if !errors.Is(err, ErrIdentityNotFound) {
			service.logger.Error("unlink OIDC identity failed", "user_id", userID, "error", err)
			return fmt.Errorf("unlink OIDC identity: %w", err)
		}
		return err
	}
	service.logger.Info("OIDC identity unlinked", "user_id", userID, "issuer", issuer)
	return nil
}

// RelinkOIDCIdentity переносит внешнюю идентичность к другому пользователю
// (admin): основной сценарий — провайдер заменён/перенастроен, вход создал
// дубликат учётки, и привязку нужно вернуть на основную. Источник после
// переноса может остаться без способов входа — это ожидаемо для учётки-
// дубликата, администратор удаляет её обычным способом.
func (service *Service) RelinkOIDCIdentity(ctx context.Context, issuer, subject string, toUserID uuid.UUID) error {
	if issuer == "" || subject == "" {
		return ValidationError("OIDC issuer and subject are required")
	}
	if _, err := service.store.GetByID(ctx, toUserID); err != nil {
		return err
	}
	owner, err := service.store.FindUserByIdentity(ctx, issuer, subject)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return ErrIdentityNotFound
		}
		return fmt.Errorf("find OIDC identity owner: %w", err)
	}
	if owner.ID == toUserID {
		return nil
	}
	if err := service.store.ReassignIdentity(ctx, issuer, subject, toUserID); err != nil {
		service.logger.Error("relink OIDC identity failed", "to_user_id", toUserID, "error", err)
		return fmt.Errorf("relink OIDC identity: %w", err)
	}
	service.logger.Info("OIDC identity relinked", "from_user_id", owner.ID, "to_user_id", toUserID, "issuer", issuer)
	return nil
}

// sanitizeLogin обрезает пробелы и ограничивает логин 64 символами
// (схема БД) для значений, пришедших из внешних OIDC-claims.
func sanitizeLogin(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 64 {
		value = value[:64]
	}
	return value
}

// equalizeMissingLoginTime выполняет сопоставимую по времени проверку
// пароля для несуществующих логинов, чтобы не раскрывать их по времени ответа.
func equalizeMissingLoginTime(password string) {
	digest := sha256.Sum256([]byte(password))
	_ = verifyPassword(string(digest[:]), dummyHash)
}

var dummyHash = func() string {
	salt := make([]byte, argonSaltLen)
	key := argon2.IDKey([]byte("book-catalog-dummy"), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	)
}()

// decodeToken декодирует токен сессии из base64url и возвращает его SHA-256 —
// именно хэш, а не сам токен, является ключом сессии в базе.
func decodeToken(token string) ([32]byte, error) {
	var zero [32]byte
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil || len(raw) != 32 {
		return zero, ErrInvalidCredentials
	}
	return sha256.Sum256(raw), nil
}
