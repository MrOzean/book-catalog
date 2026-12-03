package oidc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeProvider — httptest-провайдер с discovery, JWKS и token endpoint.
type fakeProvider struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	kid    string
	// issuer — значение поля issuer в discovery-документе и iss в токенах;
	// пустое означает URL сервера без слэша. Authentik отдаёт issuer
	// со слэшем на конце — этот случай покрыт отдельным тестом.
	issuer string
	// signAlg — алгоритм подписи id_token и значение
	// id_token_signing_alg_values_supported; пустое означает RS256.
	signAlg string

	lastTokenRequest url.Values
	// nextNonce подставляется в id_token: тест знает nonce flow клиента
	// и сообщает его провайдеру до вызова callback.
	nextNonce       string
	tamperSignature bool
}

// issuerValue возвращает issuer провайдера: явно заданный или URL сервера.
func (provider *fakeProvider) issuerValue() string {
	if provider.issuer != "" {
		return provider.issuer
	}
	return provider.server.URL
}

// algValue возвращает алгоритм подписи провайдера (по умолчанию RS256).
func (provider *fakeProvider) algValue() string {
	if provider.signAlg != "" {
		return provider.signAlg
	}
	return "RS256"
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	provider := &fakeProvider{key: key, kid: "test-key"}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		base := provider.server.URL
		writeJSONDocument(w, map[string]any{
			"issuer":                                provider.issuerValue(),
			"authorization_endpoint":                base + "/authorize",
			"token_endpoint":                        base + "/token",
			"jwks_uri":                              base + "/jwks",
			"id_token_signing_alg_values_supported": []string{provider.algValue()},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONDocument(w, map[string]any{"keys": []map[string]any{{
			"kty": "RSA",
			"kid": provider.kid,
			"use": "sig",
			"alg": provider.algValue(),
			"n":   base64.RawURLEncoding.EncodeToString(provider.key.PublicKey.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		provider.lastTokenRequest = r.PostForm
		accessToken := "access-token-123"
		// at_hash считается хэш-функцией алгоритма подписи id_token.
		accessHashAlg := crypto.SHA256
		if provider.algValue() == "RS384" {
			accessHashAlg = crypto.SHA384
		}
		accessHash := accessHashAlg.New()
		_, _ = accessHash.Write([]byte(accessToken))
		// at_hash — левая половина хэша access token (OIDC Core, section 3.1.3.6).
		sum := accessHash.Sum(nil)
		atHash := base64.RawURLEncoding.EncodeToString(sum[:len(sum)/2])
		writeJSONDocument(w, map[string]any{
			"access_token": accessToken,
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token": provider.signToken(t, map[string]any{
				"iss":                provider.issuerValue(),
				"aud":                "book-catalog",
				"sub":                "subject-42",
				"exp":                time.Now().Add(time.Hour).Unix(),
				"iat":                time.Now().Unix(),
				"nonce":              provider.nextNonce,
				"at_hash":            atHash,
				"preferred_username": "glen",
				"name":               "Glen Reader",
				"groups":             []string{"readers", "book-catalog-admins"},
			}),
		})
	})
	provider.server = httptest.NewServer(mux)
	t.Cleanup(provider.server.Close)
	return provider
}

func writeJSONDocument(w http.ResponseWriter, document any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(document)
}

func (provider *fakeProvider) signToken(t *testing.T, claims map[string]any) string {
	t.Helper()

	hash := crypto.SHA256
	if provider.algValue() == "RS384" {
		hash = crypto.SHA384
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(
		fmt.Sprintf(`{"alg":%q,"kid":%q,"typ":"JWT"}`, provider.algValue(), provider.kid)))
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := header + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := hash.New()
	_, _ = digest.Write([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, provider.key, hash, digest.Sum(nil))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	if provider.tamperSignature {
		signature[0] ^= 0xff
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func newTestClient(provider *fakeProvider) *Client {
	return NewClient(Config{
		Issuer:       provider.server.URL,
		ClientID:     "book-catalog",
		ClientSecret: "secret",
		RedirectURI:  "http://127.0.0.1:8080/api/v1/auth/oidc/callback",
		AdminClaim:   "groups",
		AdminValue:   "book-catalog-admins",
	})
}

func mustQueryValue(t *testing.T, rawURL, key string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	value := parsed.Query().Get(key)
	if value == "" {
		t.Fatalf("query %q is empty in %q", key, rawURL)
	}
	return value
}

func TestLoginURLAndCallback(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	client := newTestClient(provider)

	loginURL, err := client.LoginURL(context.Background())
	if err != nil {
		t.Fatalf("LoginURL() error = %v", err)
	}
	if !strings.HasPrefix(loginURL, provider.server.URL+"/authorize?") {
		t.Fatalf("login URL = %q, want authorization endpoint of provider", loginURL)
	}
	state := mustQueryValue(t, loginURL, "state")
	mustQueryValue(t, loginURL, "nonce")
	if query := mustQueryValue(t, loginURL, "code_challenge_method"); query != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", query)
	}
	mustQueryValue(t, loginURL, "code_challenge")

	// Подписываем id_token с nonce из flow клиента.
	provider.nextNonce = client.peekNonce(t, state)

	identity, link, err := client.HandleCallback(context.Background(), state, "auth-code")
	if err != nil {
		t.Fatalf("HandleCallback() error = %v", err)
	}
	if link {
		t.Error("link = true for LoginURL flow, want false")
	}
	if identity.Subject != "subject-42" || identity.Login != "glen" {
		t.Errorf("identity = %+v", identity)
	}
	if identity.DisplayName != "Glen Reader" {
		t.Errorf("DisplayName = %q, want %q", identity.DisplayName, "Glen Reader")
	}
	if !identity.Admin {
		t.Error("Admin = false, want true from groups claim")
	}
	if identity.Issuer != provider.server.URL {
		t.Errorf("Issuer = %q, want %q", identity.Issuer, provider.server.URL)
	}

	if verifier := provider.lastTokenRequest.Get("code_verifier"); verifier == "" {
		t.Error("token request has no code_verifier")
	}
	if code := provider.lastTokenRequest.Get("code"); code != "auth-code" {
		t.Errorf("token request code = %q, want %q", code, "auth-code")
	}
}

func TestHandleCallbackRejectsTamperedToken(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	client := newTestClient(provider)

	loginURL, err := client.LoginURL(context.Background())
	if err != nil {
		t.Fatalf("LoginURL() error = %v", err)
	}
	state := mustQueryValue(t, loginURL, "state")
	provider.nextNonce = client.peekNonce(t, state)
	provider.tamperSignature = true

	if _, _, err := client.HandleCallback(context.Background(), state, "code"); err == nil {
		t.Error("HandleCallback() with tampered signature error = nil, want failure")
	}
}

func TestHandleCallbackRejectsUnknownState(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	client := newTestClient(provider)
	if _, _, err := client.HandleCallback(context.Background(), "unknown-state", "code"); !errors.Is(err, ErrUnknownState) {
		t.Errorf("HandleCallback() error = %v, want %v", err, ErrUnknownState)
	}
}

// TestLoginWithTrailingSlashIssuer воспроизводит Authentik: issuer
// (discovery и iss) заканчивается на «/», и клиент обязан принять его
// как есть — строгая сверка zitadel иначе отвечает "issuer does not match".
func TestLoginWithTrailingSlashIssuer(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	provider.issuer = provider.server.URL + "/"
	client := NewClient(Config{
		Issuer:       provider.issuer,
		ClientID:     "book-catalog",
		ClientSecret: "secret",
		RedirectURI:  "http://127.0.0.1:8080/api/v1/auth/oidc/callback",
	})

	loginURL, err := client.LoginURL(context.Background())
	if err != nil {
		t.Fatalf("LoginURL() error = %v", err)
	}
	state := mustQueryValue(t, loginURL, "state")
	provider.nextNonce = client.peekNonce(t, state)

	identity, _, err := client.HandleCallback(context.Background(), state, "auth-code")
	if err != nil {
		t.Fatalf("HandleCallback() error = %v", err)
	}
	if identity.Issuer != provider.issuer {
		t.Errorf("Issuer = %q, want %q", identity.Issuer, provider.issuer)
	}
}

// TestLoginWithNonDefaultSigningAlg воспроизводит провайдера, подписывающего
// id_token не RS256 (Authentik с ECDSA-ключом и т.п.): клиент обязан принять
// алгоритм, задекларированный в discovery, иначе callback падает с
// "signature algorithm not supported".
func TestLoginWithNonDefaultSigningAlg(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	provider.signAlg = "RS384"
	client := newTestClient(provider)

	loginURL, err := client.LoginURL(context.Background())
	if err != nil {
		t.Fatalf("LoginURL() error = %v", err)
	}
	state := mustQueryValue(t, loginURL, "state")
	provider.nextNonce = client.peekNonce(t, state)

	identity, _, err := client.HandleCallback(context.Background(), state, "auth-code")
	if err != nil {
		t.Fatalf("HandleCallback() error = %v", err)
	}
	if identity.Subject != "subject-42" {
		t.Errorf("identity = %+v", identity)
	}
}

func TestLinkURLMarksFlowAsLink(t *testing.T) {
	t.Parallel()

	provider := newFakeProvider(t)
	client := newTestClient(provider)

	linkURL, err := client.LinkURL(context.Background())
	if err != nil {
		t.Fatalf("LinkURL() error = %v", err)
	}
	state := mustQueryValue(t, linkURL, "state")
	provider.nextNonce = client.peekNonce(t, state)

	identity, link, err := client.HandleCallback(context.Background(), state, "auth-code")
	if err != nil {
		t.Fatalf("HandleCallback() error = %v", err)
	}
	if !link {
		t.Error("link = false for LinkURL flow, want true")
	}
	if identity.Subject != "subject-42" {
		t.Errorf("identity = %+v", identity)
	}
}

func TestClientDisabledWithoutIssuer(t *testing.T) {
	t.Parallel()

	client := NewClient(Config{})
	if client.Enabled() {
		t.Error("Enabled() = true without issuer, want false")
	}
	if _, err := client.LoginURL(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("LoginURL() error = %v, want %v", err, ErrNotConfigured)
	}
}

// peekNonce извлекает nonce flow: тест подписывает id_token сам и должен
// знать nonce, который клиент сверяет в callback.
func (client *Client) peekNonce(t *testing.T, state string) string {
	t.Helper()
	client.mu.Lock()
	defer client.mu.Unlock()
	flow, ok := client.flows[state]
	if !ok {
		t.Fatalf("flow for state %q not found", state)
	}
	return flow.Nonce
}
