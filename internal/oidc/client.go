// Package oidc — вход через внешних OIDC-провайдеров (Authelia, Keycloak,
// Authentik, PocketID и совместимые) на базе github.com/zitadel/oidc v3.
//
// Библиотека закрывает пограничные случаи ручной верификации: discovery,
// JWKS с refetch при неизвестном kid (ротация ключей провайдера), clock
// leeway, сверка iss/aud/exp/at_hash, allowlist алгоритмов подписи.
//
// Сессии и локальные пользователи остаются в internal/users — пакет
// выполняет только OIDC-обмен и возвращает подтверждённую внешнюю
// идентичность.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

const (
	flowTTL     = 10 * time.Minute
	httpTimeout = 15 * time.Second
)

var (
	ErrNotConfigured = errors.New("OIDC is not configured")
	ErrUnknownState  = errors.New("unknown or expired login state")
	ErrIDToken       = errors.New("invalid ID token")
)

type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURI — точный redirect URI, зарегистрированный у провайдера.
	RedirectURI string
	Scopes      []string
	// UsernameClaim — claim для локального логина (по умолчанию preferred_username).
	UsernameClaim string
	// AdminClaim/AdminValue: если у пользователя claim равен значению,
	// ему выдаётся роль admin. Пустый AdminClaim отключает маппинг.
	AdminClaim string
	AdminValue string
	HTTPClient *http.Client
}

// Identity — подтверждённые данные внешнего пользователя после callback.
type Identity struct {
	Issuer      string
	Subject     string
	Login       string
	DisplayName string
	Admin       bool
}

type loginFlow struct {
	CodeVerifier string
	Nonce        string
	ExpiresAt    time.Time
}

type nonceContextKey struct{}

// Client выполняет вход через OIDC-провайдера. Горутино-безопасен.
// Провайдер инициализируется лениво при первом запросе: недоступность
// провайдера в момент старта сервера не должна ронять приложение.
type Client struct {
	config Config

	initOnce sync.Once
	provider rp.RelyingParty
	initErr  error

	mu    sync.Mutex
	flows map[string]loginFlow
}

func NewClient(config Config) *Client {
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: httpTimeout}
	}
	return &Client{config: config, flows: make(map[string]loginFlow)}
}

// Enabled сообщает, сконфигурирован ли OIDC.
func (client *Client) Enabled() bool {
	return client != nil && strings.TrimSpace(client.config.Issuer) != ""
}

func (client *Client) relyingParty(ctx context.Context) (rp.RelyingParty, error) {
	client.initOnce.Do(func() {
		scopes := client.config.Scopes
		if len(scopes) == 0 {
			scopes = []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail}
		}
		client.provider, client.initErr = rp.NewRelyingPartyOIDC(
			ctx,
			strings.TrimSuffix(client.config.Issuer, "/"),
			client.config.ClientID,
			client.config.ClientSecret,
			client.config.RedirectURI,
			scopes,
			rp.WithHTTPClient(client.config.HTTPClient),
			rp.WithVerifierOpts(
				// Допуск по времени: часы провайдера и сервера могут
				// расходиться на десятки секунд.
				rp.WithIssuedAtOffset(time.Minute),
				// Ожидаемый nonce передаётся через контекст callback:
				// каждый flow проверяет свой nonce.
				rp.WithNonce(func(ctx context.Context) string {
					value, _ := ctx.Value(nonceContextKey{}).(string)
					return value
				}),
			),
		)
	})
	return client.provider, client.initErr
}

// LoginURL формирует URL авторизации провайдера (PKCE S256 + nonce)
// и запоминает flow по state для последующей сверки в HandleCallback.
func (client *Client) LoginURL(ctx context.Context) (string, error) {
	if !client.Enabled() {
		return "", ErrNotConfigured
	}
	provider, err := client.relyingParty(ctx)
	if err != nil {
		return "", fmt.Errorf("initialize OIDC provider: %w", err)
	}

	state, err := randomValue(16)
	if err != nil {
		return "", err
	}
	nonce, err := randomValue(16)
	if err != nil {
		return "", err
	}
	verifier, err := randomValue(48)
	if err != nil {
		return "", err
	}
	challenge := sha256.Sum256([]byte(verifier))

	client.mu.Lock()
	client.pruneFlowsLocked(time.Now())
	client.flows[state] = loginFlow{
		CodeVerifier: verifier,
		Nonce:        nonce,
		ExpiresAt:    time.Now().Add(flowTTL),
	}
	client.mu.Unlock()

	rawURL := rp.AuthURL(state, provider, rp.WithCodeChallenge(base64.RawURLEncoding.EncodeToString(challenge[:])))
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("parse authorization URL: %w", err)
	}
	query := parsed.Query()
	query.Set("nonce", nonce)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// HandleCallback завершает вход: обменивает код на токены, библиотека
// верифицирует подпись по JWKS и claims (iss/aud/exp/at_hash), сверяем
// nonce из flow и возвращаем внешнюю идентичность.
func (client *Client) HandleCallback(ctx context.Context, state, code string) (Identity, error) {
	if !client.Enabled() {
		return Identity{}, ErrNotConfigured
	}
	flow, err := client.takeFlow(state)
	if err != nil {
		return Identity{}, err
	}
	provider, err := client.relyingParty(ctx)
	if err != nil {
		return Identity{}, fmt.Errorf("initialize OIDC provider: %w", err)
	}

	// Nonce сверяет верификатор через контекст.
	ctx = context.WithValue(ctx, nonceContextKey{}, flow.Nonce)
	tokens, err := rp.CodeExchange[*oidc.IDTokenClaims](ctx, code, provider, rp.WithCodeVerifier(flow.CodeVerifier))
	if err != nil {
		return Identity{}, fmt.Errorf("exchange authorization code: %w", err)
	}
	claims := tokens.IDTokenClaims
	if claims == nil {
		return Identity{}, ErrIDToken
	}
	return client.identityFromClaims(claims, tokens.IDToken)
}

func (client *Client) takeFlow(state string) (loginFlow, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	flow, ok := client.flows[state]
	if !ok || time.Now().After(flow.ExpiresAt) {
		delete(client.flows, state)
		return loginFlow{}, ErrUnknownState
	}
	delete(client.flows, state)
	return flow, nil
}

func (client *Client) pruneFlowsLocked(now time.Time) {
	for state, flow := range client.flows {
		if now.After(flow.ExpiresAt) {
			delete(client.flows, state)
		}
	}
}

// identityFromClaims собирает внешнюю идентичность. Username берётся из
// настроенного claim, далее fallback на name/email. Admin-маппинг читает
// произвольный claim из уже верифицированного payload токена.
func (client *Client) identityFromClaims(claims *oidc.IDTokenClaims, rawIDToken string) (Identity, error) {
	login := claims.PreferredUsername
	if client.config.UsernameClaim != "" {
		login = stringClaim(rawIDToken, client.config.UsernameClaim)
	}
	if login == "" {
		login = claims.Name
	}
	if login == "" {
		login = claims.Email
	}

	identity := Identity{
		Issuer:      claims.GetIssuer(),
		Subject:     claims.GetSubject(),
		Login:       login,
		DisplayName: claims.Name,
	}
	if client.config.AdminClaim != "" && client.config.AdminValue != "" {
		identity.Admin = claimEquals(rawIDToken, client.config.AdminClaim, client.config.AdminValue)
	}
	return identity, nil
}

// rawClaims декодирует payload уже верифицированного ID-токена
// (подпись проверена библиотекой в CodeExchange).
func rawClaims(rawIDToken string) map[string]any {
	parts := strings.Split(rawIDToken, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil
	}
	return claims
}

func stringClaim(rawIDToken, name string) string {
	value, _ := rawClaims(rawIDToken)[name].(string)
	return value
}

func claimEquals(rawIDToken, name, expected string) bool {
	claims := rawClaims(rawIDToken)
	switch value := claims[name].(type) {
	case string:
		return value == expected
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok && text == expected {
				return true
			}
		}
	}
	return false
}

func randomValue(byteLength int) (string, error) {
	value := make([]byte, byteLength)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}
