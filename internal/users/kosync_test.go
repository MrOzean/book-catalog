package users_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/users"
)

func TestServiceKOSyncCredentialsLifecycleAndAuth(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login:    "alice",
		Password: "account password",
		Role:     users.RoleReader,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// Политика standard: слабые пароли и совпадение с логином отклоняются.
	for _, weak := range []string{"", "short", "alice"} {
		if _, err := service.CreateKOSyncCredential(ctx, user.ID, "Kindle", weak); err == nil {
			t.Errorf("CreateKOSyncCredential(%q) error = nil, want validation error", weak)
		}
	}

	credential, err := service.CreateKOSyncCredential(ctx, user.ID, "Kindle", "kosync device secret")
	if err != nil {
		t.Fatalf("CreateKOSyncCredential() error = %v", err)
	}
	if _, err := service.CreateKOSyncCredential(ctx, user.ID, "kindle", "another secret pass"); !errors.Is(err, users.ErrKOSyncCredentialNameTaken) {
		t.Errorf("duplicate name error = %v, want ErrKOSyncCredentialNameTaken", err)
	}

	// OPDS-пароль — другой тип учётных данных, для KOSync не работает.
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "OPDS client", "opds secret pass"); err != nil {
		t.Fatalf("CreateOPDSCredential() error = %v", err)
	}

	// Правильный ключ — MD5 пароля устройства (lowercase hex), не сам пароль
	// и не ключ от другого сервиса.
	authed, err := service.AuthenticateKOSync(ctx, "alice", users.KOSyncKeyHex("kosync device secret"))
	if err != nil || authed.ID != user.ID {
		t.Fatalf("AuthenticateKOSync(valid) = %v, user %+v", err, authed)
	}
	if _, err := service.AuthenticateKOSync(ctx, "alice", "kosync device secret"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("plaintext password accepted as x-auth-key: %v", err)
	}
	if _, err := service.AuthenticateKOSync(ctx, "alice", users.KOSyncKeyHex("account password")); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("account password accepted for KOSync: %v", err)
	}
	if _, err := service.AuthenticateKOSync(ctx, "alice", users.KOSyncKeyHex("opds secret pass")); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("OPDS password accepted for KOSync: %v", err)
	}
	// Регистр hex значим (K-AUTH-3: побайтовое сравнение ключа).
	if _, err := service.AuthenticateKOSync(ctx, "alice", strings.ToUpper(users.KOSyncKeyHex("kosync device secret"))); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("uppercase hex MD5 key accepted: %v", err)
	}

	// last_used_at обновился.
	list, err := service.ListKOSyncCredentials(ctx, user.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListKOSyncCredentials() = %v, %v", list, err)
	}
	if list[0].LastUsedAt == nil {
		t.Error("LastUsedAt = nil after successful auth")
	}

	// Отзыв одного пароля не трогает второй; пользователь изолирован от чужих.
	cred2, err := service.CreateKOSyncCredential(ctx, user.ID, "Kobo", "second device pass")
	if err != nil {
		t.Fatalf("second credential error = %v", err)
	}
	if err := service.DeleteKOSyncCredential(ctx, user.ID, credential.ID); err != nil {
		t.Fatalf("DeleteKOSyncCredential() error = %v", err)
	}
	if _, err := service.AuthenticateKOSync(ctx, "alice", users.KOSyncKeyHex("kosync device secret")); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Error("revoked KOSync key still authenticates")
	}
	if _, err := service.AuthenticateKOSync(ctx, "alice", users.KOSyncKeyHex("second device pass")); err != nil {
		t.Errorf("second credential broken after revoke of first: %v", err)
	}
	if err := service.DeleteKOSyncCredential(ctx, user.ID, cred2.ID); err != nil {
		t.Errorf("cleanup delete error = %v", err)
	}

	// Политика strict / off.
	service.SetKOSyncPasswordPolicy(users.OPDSPasswordPolicyStrict)
	if _, err := service.CreateKOSyncCredential(ctx, user.ID, "Strict1", "lowercase-only-pass"); err == nil {
		t.Error("strict policy accepted single-class password")
	}
	service.SetKOSyncPasswordPolicy(users.OPDSPasswordPolicyOff)
	if _, err := service.CreateKOSyncCredential(ctx, user.ID, "PinDevice", "1234"); err != nil {
		t.Errorf("off policy rejected short password: %v", err)
	}

	// В open mode (Nil UUID) управление паролями недоступно.
	if _, err := service.CreateKOSyncCredential(ctx, uuid.Nil, "Dev", "some password"); err == nil {
		t.Error("open mode Nil user accepted KOSync credential creation")
	}
}
