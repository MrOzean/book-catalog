package users_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func newTestService(t *testing.T) *users.Service {
	t.Helper()

	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	ctx := context.Background()
	if err := storage.MigrateUsers(ctx, database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	service := users.NewService(userssqlite.NewStore(database), slog.New(slog.NewTextHandler(io.Discard, nil)), users.DefaultSessionTTL)
	if err := service.LoadHasUsers(ctx); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	return service
}

func TestServiceCreateAndLogin(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	if service.HasUsers() {
		t.Fatal("HasUsers() = true on empty database, want false")
	}
	user, err := service.Create(ctx, users.CreateUserInput{
		Login:    "alice",
		Password: "correct horse",
		Role:     users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if !service.HasUsers() {
		t.Error("HasUsers() = false after Create, want true")
	}
	if user.ID.Version() != 7 {
		t.Errorf("user ID version = %d, want 7", user.ID.Version())
	}

	session, loggedIn, err := service.Login(ctx, "Alice", "correct horse")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loggedIn.ID != user.ID || session.Token == "" {
		t.Errorf("Login() = %+v, %+v", session, loggedIn)
	}

	validated, err := service.ValidateToken(ctx, session.Token)
	if err != nil {
		t.Fatalf("ValidateToken() error = %v", err)
	}
	if validated.ID != user.ID || validated.Role != users.RoleAdmin {
		t.Errorf("ValidateToken() = %+v", validated)
	}

	if err := service.Logout(ctx, session.Token); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if _, err := service.ValidateToken(ctx, session.Token); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("ValidateToken() after logout error = %v, want %v", err, users.ErrInvalidCredentials)
	}
}

func TestServiceLoginRejectsWrongPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "bob", Password: "right password",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if _, _, err := service.Login(ctx, "bob", "wrong password"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("Login() error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if _, _, err := service.Login(ctx, "nobody", "wrong password"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("Login() for unknown user error = %v, want %v", err, users.ErrInvalidCredentials)
	}
}

func TestServiceRejectsDuplicateLoginAndWeakPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "carol", Password: "long enough",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "CAROL", Password: "long enough",
	}); !errors.Is(err, users.ErrLoginTaken) {
		t.Errorf("Create() duplicate login error = %v, want %v", err, users.ErrLoginTaken)
	}
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "dave", Password: "short",
	}); !errors.Is(err, users.ErrWeakPassword) {
		t.Errorf("Create() weak password error = %v, want %v", err, users.ErrWeakPassword)
	}
}

func TestServiceBootstrapAdminCreatesOnlyFirstUser(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	if err := service.BootstrapAdmin(ctx, "admin", "admin password"); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	usersList, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(usersList) != 1 || usersList[0].Login != "admin" || usersList[0].Role != users.RoleAdmin {
		t.Fatalf("users after bootstrap = %+v", usersList)
	}

	// Повторный вызов и вызов после появления пользователей — no-op.
	if err := service.BootstrapAdmin(ctx, "admin2", "admin password"); err != nil {
		t.Fatalf("second BootstrapAdmin() error = %v", err)
	}
	if usersList, err = service.List(ctx); err != nil || len(usersList) != 1 {
		t.Errorf("users after second bootstrap = %d, want 1 (err = %v)", len(usersList), err)
	}
}

func TestServiceUpsertOIDCUserProvisions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	identity := users.ExternalIdentity{
		Issuer:      "https://idp.example.com",
		Subject:     "subject-123",
		Login:       "erin",
		DisplayName: "Erin Reader",
	}
	user, err := service.UpsertOIDCUser(ctx, identity)
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	if user.Login != "erin" || user.Role != users.RoleReader {
		t.Errorf("provisioned OIDC user = %+v", user)
	}
	profile, err := service.GetProfile(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetProfile() error = %v", err)
	}
	if len(profile.Identities) != 1 ||
		profile.Identities[0].Issuer != identity.Issuer ||
		profile.Identities[0].Subject != identity.Subject {
		t.Errorf("identities = %+v, want %q/%q", profile.Identities, identity.Issuer, identity.Subject)
	}
	if profile.HasPassword {
		t.Error("HasPassword = true for OIDC-only user, want false")
	}

	// Повторный вход той же идентичностью не создаёт дубликат.
	again, err := service.UpsertOIDCUser(ctx, identity)
	if err != nil {
		t.Fatalf("second UpsertOIDCUser() error = %v", err)
	}
	if again.ID != user.ID {
		t.Errorf("second upsert ID = %s, want %s", again.ID, user.ID)
	}
	usersList, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(usersList) != 1 {
		t.Errorf("users count = %d, want 1", len(usersList))
	}
	if len(usersList[0].Identities) != 1 {
		t.Errorf("List() identities = %+v, want 1 привязка", usersList[0].Identities)
	}
}

func TestServiceUpsertOIDCUserRejectsLoginConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	// Локальный пользователь занимает логин: OIDC-вход с тем же логином
	// не создаёт дубликат, а возвращает ErrOIDCLoginTaken.
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "erin", Password: "local password",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	identity := users.ExternalIdentity{
		Issuer:  "https://idp.example.com",
		Subject: "subject-123",
		Login:   "erin",
	}
	if _, err := service.UpsertOIDCUser(ctx, identity); !errors.Is(err, users.ErrOIDCLoginTaken) {
		t.Fatalf("UpsertOIDCUser() error = %v, want %v", err, users.ErrOIDCLoginTaken)
	}
	usersList, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(usersList) != 1 {
		t.Errorf("users count = %d, want 1 (дубликат не создан)", len(usersList))
	}
}

func TestServiceUpsertOIDCUserUpdatesRoleFromMappedClaim(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	identity := users.ExternalIdentity{
		Issuer:     "https://idp.example.com",
		Subject:    "subject-admin",
		Login:      "root-idp",
		Admin:      true,
		RoleMapped: true,
	}
	admin, err := service.UpsertOIDCUser(ctx, identity)
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	if admin.Role != users.RoleAdmin {
		t.Errorf("OIDC admin role = %q, want %q", admin.Role, users.RoleAdmin)
	}

	// Claim перестал давать admin — при следующем входе роль понижается.
	demoted := identity
	demoted.Admin = false
	updated, err := service.UpsertOIDCUser(ctx, demoted)
	if err != nil {
		t.Fatalf("second UpsertOIDCUser() error = %v", err)
	}
	if updated.Role != users.RoleReader {
		t.Errorf("role after claim change = %q, want %q", updated.Role, users.RoleReader)
	}

	// Без маппинга claim роль не трогаем: ей управляет администратор.
	if err := service.SetRole(ctx, admin.ID, users.RoleAdmin); err != nil {
		t.Fatalf("SetRole() error = %v", err)
	}
	unmapped := identity
	unmapped.Admin = false
	unmapped.RoleMapped = false
	kept, err := service.UpsertOIDCUser(ctx, unmapped)
	if err != nil {
		t.Fatalf("third UpsertOIDCUser() error = %v", err)
	}
	if kept.Role != users.RoleAdmin {
		t.Errorf("role without claim mapping = %q, want %q", kept.Role, users.RoleAdmin)
	}
}

func TestServiceLinkUnlinkOIDCIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	local, err := service.Create(ctx, users.CreateUserInput{
		Login: "erin", Password: "local password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	other, err := service.Create(ctx, users.CreateUserInput{
		Login: "frank", Password: "frank password",
	})
	if err != nil {
		t.Fatalf("Create(other) error = %v", err)
	}

	identity := users.ExternalIdentity{Issuer: "https://idp.example.com", Subject: "subject-123"}
	linked, err := service.LinkOIDCIdentity(ctx, local.ID, identity)
	if err != nil {
		t.Fatalf("LinkOIDCIdentity() error = %v", err)
	}
	if len(linked.Identities) != 1 || !linked.HasPassword {
		t.Errorf("profile after link = %+v", linked)
	}

	// После привязки OIDC-вход ведёт в ту же учётку.
	loggedIn, err := service.UpsertOIDCUser(ctx, identity)
	if err != nil {
		t.Fatalf("UpsertOIDCUser() after link error = %v", err)
	}
	if loggedIn.ID != local.ID {
		t.Errorf("upsert ID = %s, want %s (привязанная учётка)", loggedIn.ID, local.ID)
	}

	// Идентичность занята: привязать её к другому пользователю нельзя.
	if _, err := service.LinkOIDCIdentity(ctx, other.ID, identity); !errors.Is(err, users.ErrIdentityInUse) {
		t.Errorf("LinkOIDCIdentity() busy error = %v, want %v", err, users.ErrIdentityInUse)
	}

	// Отвязка: у пользователя остаётся пароль, поэтому можно.
	if err := service.UnlinkOIDCIdentity(ctx, local.ID, identity.Issuer, identity.Subject); err != nil {
		t.Fatalf("UnlinkOIDCIdentity() error = %v", err)
	}
	profile, err := service.GetProfile(ctx, local.ID)
	if err != nil {
		t.Fatalf("GetProfile() error = %v", err)
	}
	if len(profile.Identities) != 0 {
		t.Errorf("identities after unlink = %+v, want empty", profile.Identities)
	}
	if err := service.UnlinkOIDCIdentity(ctx, local.ID, identity.Issuer, identity.Subject); !errors.Is(err, users.ErrIdentityNotFound) {
		t.Errorf("second UnlinkOIDCIdentity() error = %v, want %v", err, users.ErrIdentityNotFound)
	}
}

func TestServiceUnlinkOIDCIdentityRejectsLastAuthMethod(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	// OIDC-only пользователь без пароля: единственную привязку отвязать нельзя.
	oidcUser, err := service.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://idp.example.com", Subject: "subject-123", Login: "erin",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	if err := service.UnlinkOIDCIdentity(ctx, oidcUser.ID, "https://idp.example.com", "subject-123"); !errors.Is(err, users.ErrLastAuthMethod) {
		t.Errorf("UnlinkOIDCIdentity() error = %v, want %v", err, users.ErrLastAuthMethod)
	}

	// После установки пароля отвязка разрешена.
	if err := service.SetPassword(ctx, oidcUser.ID, "local password"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	if err := service.UnlinkOIDCIdentity(ctx, oidcUser.ID, "https://idp.example.com", "subject-123"); err != nil {
		t.Errorf("UnlinkOIDCIdentity() with password error = %v, want nil", err)
	}
}

func TestServiceRelinkOIDCIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	main, err := service.Create(ctx, users.CreateUserInput{
		Login: "erin", Password: "local password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Провайдер заменён: вход создал новую учётку с другим логином.
	duplicate, err := service.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://new-idp.example.com", Subject: "subject-123", Login: "erin.new",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}

	// Admin переносит привязку на основную учётку.
	if err := service.RelinkOIDCIdentity(ctx, "https://new-idp.example.com", "subject-123", main.ID); err != nil {
		t.Fatalf("RelinkOIDCIdentity() error = %v", err)
	}
	loggedIn, err := service.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://new-idp.example.com", Subject: "subject-123", Login: "erin.new",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() after relink error = %v", err)
	}
	if loggedIn.ID != main.ID {
		t.Errorf("upsert ID = %s, want %s (основная учётка)", loggedIn.ID, main.ID)
	}
	duplicateProfile, err := service.GetProfile(ctx, duplicate.ID)
	if err != nil {
		t.Fatalf("GetProfile(duplicate) error = %v", err)
	}
	if len(duplicateProfile.Identities) != 0 {
		t.Errorf("duplicate identities = %+v, want empty", duplicateProfile.Identities)
	}

	// Перенос несуществующей привязки и на несуществующего пользователя — 404-ошибки.
	if err := service.RelinkOIDCIdentity(ctx, "https://new-idp.example.com", "unknown", main.ID); !errors.Is(err, users.ErrIdentityNotFound) {
		t.Errorf("RelinkOIDCIdentity() unknown identity error = %v, want %v", err, users.ErrIdentityNotFound)
	}
	if err := service.RelinkOIDCIdentity(ctx, "https://new-idp.example.com", "subject-123", uuid.Nil); !errors.Is(err, users.ErrUserNotFound) {
		t.Errorf("RelinkOIDCIdentity() unknown user error = %v, want %v", err, users.ErrUserNotFound)
	}
}

func TestServiceSetPasswordAndRole(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login: "frank", Password: "first password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := service.SetRole(ctx, user.ID, users.RoleAdmin); err != nil {
		t.Fatalf("SetRole() error = %v", err)
	}
	if err := service.SetPassword(ctx, user.ID, "second password"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	if _, _, err := service.Login(ctx, "frank", "first password"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("Login() with old password error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if _, _, err := service.Login(ctx, "frank", "second password"); err != nil {
		t.Errorf("Login() with new password error = %v", err)
	}
	if err := service.SetPassword(ctx, user.ID, "tiny"); !errors.Is(err, users.ErrWeakPassword) {
		t.Errorf("SetPassword() weak error = %v, want %v", err, users.ErrWeakPassword)
	}
}

func TestServiceUpdateProfile(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login: "gina", Password: "gina password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	updated, err := service.UpdateProfile(ctx, user.ID, "  Gina Reader  ")
	if err != nil {
		t.Fatalf("UpdateProfile() error = %v", err)
	}
	if updated.DisplayName != "Gina Reader" {
		t.Errorf("DisplayName = %q, want %q", updated.DisplayName, "Gina Reader")
	}

	if _, err := service.UpdateProfile(ctx, user.ID, string(make([]byte, 200))); err == nil {
		t.Error("UpdateProfile() with 200-char name error = nil, want validation error")
	}
	if _, err := service.UpdateProfile(ctx, uuid.Nil, "nobody"); !errors.Is(err, users.ErrUserNotFound) {
		t.Errorf("UpdateProfile() unknown user error = %v, want %v", err, users.ErrUserNotFound)
	}
}

func TestServiceChangeOwnPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login: "hank", Password: "first password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	current, _, err := service.Login(ctx, "hank", "first password")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	other, _, err := service.Login(ctx, "hank", "first password")
	if err != nil {
		t.Fatalf("second Login() error = %v", err)
	}

	// Неверный текущий пароль и слабый новый отклоняются.
	if err := service.ChangeOwnPassword(ctx, user.ID, "wrong", "second password", current.Token); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("ChangeOwnPassword() wrong current error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if err := service.ChangeOwnPassword(ctx, user.ID, "first password", "tiny", current.Token); !errors.Is(err, users.ErrWeakPassword) {
		t.Errorf("ChangeOwnPassword() weak error = %v, want %v", err, users.ErrWeakPassword)
	}

	if err := service.ChangeOwnPassword(ctx, user.ID, "first password", "second password", current.Token); err != nil {
		t.Fatalf("ChangeOwnPassword() error = %v", err)
	}

	// Текущая сессия сохранена, остальные завершены.
	if _, err := service.ValidateToken(ctx, current.Token); err != nil {
		t.Errorf("ValidateToken(current) after change error = %v, want nil", err)
	}
	if _, err := service.ValidateToken(ctx, other.Token); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("ValidateToken(other) after change error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if _, _, err := service.Login(ctx, "hank", "second password"); err != nil {
		t.Errorf("Login() with new password error = %v", err)
	}

	// OIDC-only пользователь задаёт первый пароль без текущего: активная
	// сессия уже подтвердила личность. После этого возможен локальный вход.
	oidcUser, err := service.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://idp.example.com", Subject: "subject-hank", Login: "hank-idp",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	if err := service.ChangeOwnPassword(ctx, oidcUser.ID, "", "second password", ""); err != nil {
		t.Errorf("ChangeOwnPassword() initial password error = %v, want nil", err)
	}
	if _, _, err := service.Login(ctx, "hank-idp", "second password"); err != nil {
		t.Errorf("Login() OIDC-only user with initial password error = %v", err)
	}
	// А вот смена уже существующего пароля требует текущий.
	if err := service.ChangeOwnPassword(ctx, oidcUser.ID, "wrong", "third password", ""); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("ChangeOwnPassword() wrong current error = %v, want %v", err, users.ErrInvalidCredentials)
	}
}

func TestServiceDeleteUser(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	admin, err := service.Create(ctx, users.CreateUserInput{
		Login: "iris", Password: "iris password", Role: users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create(admin) error = %v", err)
	}
	reader, err := service.Create(ctx, users.CreateUserInput{
		Login: "jack", Password: "jack password",
	})
	if err != nil {
		t.Fatalf("Create(reader) error = %v", err)
	}

	// Себя удалить нельзя.
	if err := service.DeleteUser(ctx, admin.ID, admin.ID); !errors.Is(err, users.ErrCannotDeleteSelf) {
		t.Errorf("DeleteUser(self) error = %v, want %v", err, users.ErrCannotDeleteSelf)
	}
	// Последнего админа удалить нельзя.
	if err := service.DeleteUser(ctx, reader.ID, admin.ID); !errors.Is(err, users.ErrLastAdmin) {
		t.Errorf("DeleteUser(last admin) error = %v, want %v", err, users.ErrLastAdmin)
	}

	// Читателя удаляем: сессии и настройки исчезают вместе с ним.
	session, _, err := service.Login(ctx, "jack", "jack password")
	if err != nil {
		t.Fatalf("Login(reader) error = %v", err)
	}
	if err := service.PutSettings(ctx, reader.ID, []byte(`{"theme":"dark"}`)); err != nil {
		t.Fatalf("PutSettings() error = %v", err)
	}
	if err := service.DeleteUser(ctx, admin.ID, reader.ID); err != nil {
		t.Fatalf("DeleteUser(reader) error = %v", err)
	}
	if _, err := service.ValidateToken(ctx, session.Token); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("ValidateToken() of deleted user error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if _, err := service.GetSettings(ctx, reader.ID); !errors.Is(err, users.ErrUserNotFound) {
		t.Errorf("GetSettings() of deleted user error = %v, want %v", err, users.ErrUserNotFound)
	}

	// Второй админ позволяет удалить первого, но последний остаётся защищён.
	secondAdmin, err := service.Create(ctx, users.CreateUserInput{
		Login: "lena", Password: "lena password", Role: users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create(second admin) error = %v", err)
	}
	if err := service.DeleteUser(ctx, secondAdmin.ID, admin.ID); err != nil {
		t.Fatalf("DeleteUser(admin) error = %v", err)
	}
	if err := service.DeleteUser(ctx, uuid.Nil, secondAdmin.ID); !errors.Is(err, users.ErrLastAdmin) {
		t.Errorf("DeleteUser(last admin by open-mode actor) error = %v, want %v", err, users.ErrLastAdmin)
	}
	if _, err := service.List(ctx); err != nil {
		t.Fatalf("List() error = %v", err)
	}
}

func TestServiceSettings(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login: "kate", Password: "kate password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// До первого сохранения — пустой объект.
	settings, err := service.GetSettings(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetSettings() error = %v", err)
	}
	if string(settings) != "{}" {
		t.Errorf("GetSettings() = %s, want {}", settings)
	}

	document := []byte(`{"reader":{"fontSize":18},"theme":"sepia"}`)
	if err := service.PutSettings(ctx, user.ID, document); err != nil {
		t.Fatalf("PutSettings() error = %v", err)
	}
	settings, err = service.GetSettings(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetSettings() after put error = %v", err)
	}
	if string(settings) != string(document) {
		t.Errorf("GetSettings() = %s, want %s", settings, document)
	}

	// Документ заменяется целиком.
	replacement := []byte(`{"theme":"dark"}`)
	if err := service.PutSettings(ctx, user.ID, replacement); err != nil {
		t.Fatalf("PutSettings(replacement) error = %v", err)
	}
	if settings, err = service.GetSettings(ctx, user.ID); err != nil || string(settings) != string(replacement) {
		t.Errorf("GetSettings() = %s, %v; want %s", settings, err, replacement)
	}

	// Невалидные документы отклоняются.
	for _, invalid := range [][]byte{nil, []byte(`[1,2]`), []byte(`"text"`), []byte(`{broken`)} {
		if err := service.PutSettings(ctx, user.ID, invalid); err == nil {
			t.Errorf("PutSettings(%s) error = nil, want validation error", invalid)
		}
	}
	if _, err := service.GetSettings(ctx, uuid.Nil); !errors.Is(err, users.ErrUserNotFound) {
		t.Errorf("GetSettings() unknown user error = %v, want %v", err, users.ErrUserNotFound)
	}
}

func TestServiceResetAdminCreatesAndResets(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	// Создание первого админа на пустой базе.
	created, err := service.ResetAdmin(ctx, "", "first password")
	if err != nil {
		t.Fatalf("ResetAdmin() on empty database error = %v", err)
	}
	if created.Login != "admin" || created.Role != users.RoleAdmin {
		t.Errorf("created admin = %+v", created)
	}

	// Сброс пароля: старые сессии завершены, новый пароль работает.
	oldSession, _, err := service.Login(ctx, "admin", "first password")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	reset, err := service.ResetAdmin(ctx, "admin", "second password")
	if err != nil {
		t.Fatalf("ResetAdmin() error = %v", err)
	}
	if reset.ID != created.ID || reset.Role != users.RoleAdmin {
		t.Errorf("reset admin = %+v", reset)
	}
	if _, err := service.ValidateToken(ctx, oldSession.Token); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("old session after reset error = %v, want %v", err, users.ErrInvalidCredentials)
	}
	if _, _, err := service.Login(ctx, "admin", "second password"); err != nil {
		t.Errorf("Login() with new password error = %v", err)
	}

	// Существующий reader становится admin.
	if _, err := service.Create(ctx, users.CreateUserInput{
		Login: "plain", Password: "plain password", Role: users.RoleReader,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	promoted, err := service.ResetAdmin(ctx, "plain", "plain password")
	if err != nil {
		t.Fatalf("ResetAdmin(reader) error = %v", err)
	}
	if promoted.Role != users.RoleAdmin {
		t.Errorf("promoted role = %q, want %q", promoted.Role, users.RoleAdmin)
	}

	if _, err := service.ResetAdmin(ctx, "admin", "short"); !errors.Is(err, users.ErrWeakPassword) {
		t.Errorf("ResetAdmin() weak password error = %v, want %v", err, users.ErrWeakPassword)
	}
}
