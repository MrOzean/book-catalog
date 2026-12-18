package users_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/users"
)

func TestServiceOPDSCredentialsLifecycle(t *testing.T) {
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

	weak := []string{"short", "alice"}
	for _, password := range weak {
		if _, err := service.CreateOPDSCredential(ctx, user.ID, "KOReader", password); err == nil {
			t.Errorf("CreateOPDSCredential(%q) error = nil, want validation error", password)
		}
	}
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "KOReader", "alice"); err == nil {
		t.Error("password matching login accepted")
	}

	credential, err := service.CreateOPDSCredential(ctx, user.ID, "KOReader", "opds secret one")
	if err != nil {
		t.Fatalf("CreateOPDSCredential() error = %v", err)
	}
	if credential.Name != "KOReader" || credential.ID == uuid.Nil {
		t.Errorf("credential = %+v", credential)
	}
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "koreader", "another secret"); !errors.Is(err, users.ErrOPDSCredentialNameTaken) {
		t.Errorf("duplicate name error = %v, want ErrOPDSCredentialNameTaken", err)
	}
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "Calibre", "opds secret two"); err != nil {
		t.Fatalf("second credential Create() error = %v", err)
	}

	// Обычный пароль аккаунта для OPDS не принимается, каждый именованный — да.
	if _, err := service.AuthenticateOPDS(ctx, "alice", "account password"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("AuthenticateOPDS(account password) error = %v, want invalid credentials", err)
	}
	for _, secret := range []string{"opds secret one", "opds secret two"} {
		authed, err := service.AuthenticateOPDS(ctx, "alice", secret)
		if err != nil {
			t.Fatalf("AuthenticateOPDS(%q) error = %v", secret, err)
		}
		if authed.ID != user.ID {
			t.Errorf("AuthenticateOPDS user = %s, want %s", authed.ID, user.ID)
		}
	}

	list, err := service.ListOPDSCredentials(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListOPDSCredentials() error = %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("credentials = %d, want 2", len(list))
	}
	foundLastUsed := false
	for _, item := range list {
		if item.LastUsedAt != nil {
			foundLastUsed = true
		}
	}
	if !foundLastUsed {
		t.Error("LastUsedAt not updated after successful authentication")
	}

	if err := service.DeleteOPDSCredential(ctx, user.ID, credential.ID); err != nil {
		t.Fatalf("DeleteOPDSCredential() error = %v", err)
	}
	if _, err := service.AuthenticateOPDS(ctx, "alice", "opds secret one"); !errors.Is(err, users.ErrInvalidCredentials) {
		t.Errorf("revoked credential auth error = %v, want invalid credentials", err)
	}
	if _, err := service.AuthenticateOPDS(ctx, "alice", "opds secret two"); err != nil {
		t.Errorf("other credential auth error = %v, want nil", err)
	}
	if err := service.DeleteOPDSCredential(ctx, user.ID, credential.ID); !errors.Is(err, users.ErrOPDSCredentialNotFound) {
		t.Errorf("missing credential delete error = %v, want ErrOPDSCredentialNotFound", err)
	}
}

func TestServiceOPDSPasswordPolicies(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := newTestService(t)
	user, err := service.Create(ctx, users.CreateUserInput{
		Login:    "bob",
		Password: "account password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	service.SetOPDSPasswordPolicy(users.OPDSPasswordPolicyStrict)
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "strict-bad", "alllowercase1"); err == nil {
		t.Error("strict policy accepted password with one character class")
	}
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "strict-ok", "Long Secret 123!"); err != nil {
		t.Errorf("strict policy rejected strong password: %v", err)
	}

	service.SetOPDSPasswordPolicy(users.OPDSPasswordPolicyOff)
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "off-short", "x"); err != nil {
		t.Errorf("off policy rejected short password: %v", err)
	}
	if _, err := service.CreateOPDSCredential(ctx, user.ID, "off-empty", ""); err == nil {
		t.Error("off policy accepted empty password")
	}
}
