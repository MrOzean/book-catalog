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

func TestServiceUpsertOIDCUserLinksAndProvisions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)

	// Локальный пользователь занимает логин — OIDC получает суффикс.
	local, err := service.Create(ctx, users.CreateUserInput{
		Login: "erin", Password: "local password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_ = local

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
	if user.Login == "erin" || user.Role != users.RoleReader {
		t.Errorf("provisioned OIDC user = %+v", user)
	}
	if user.OIDCIssuer != identity.Issuer || user.OIDCSubject != identity.Subject {
		t.Errorf("OIDC identity = %q/%q, want %q/%q", user.OIDCIssuer, user.OIDCSubject, identity.Issuer, identity.Subject)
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
	if len(usersList) != 2 {
		t.Errorf("users count = %d, want 2", len(usersList))
	}

	// Admin-маппинг через claim.
	adminIdentity := users.ExternalIdentity{
		Issuer:  identity.Issuer,
		Subject: "subject-admin",
		Login:   "root-idp",
		Admin:   true,
	}
	admin, err := service.UpsertOIDCUser(ctx, adminIdentity)
	if err != nil {
		t.Fatalf("UpsertOIDCUser(admin) error = %v", err)
	}
	if admin.Role != users.RoleAdmin {
		t.Errorf("OIDC admin role = %q, want %q", admin.Role, users.RoleAdmin)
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

	// OIDC-only пользователь без локального пароля получает ErrNoLocalPassword.
	oidcUser, err := service.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://idp.example.com", Subject: "subject-hank", Login: "hank-idp",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	if err := service.ChangeOwnPassword(ctx, oidcUser.ID, "anything", "second password", ""); !errors.Is(err, users.ErrNoLocalPassword) {
		t.Errorf("ChangeOwnPassword() OIDC-only error = %v, want %v", err, users.ErrNoLocalPassword)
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
