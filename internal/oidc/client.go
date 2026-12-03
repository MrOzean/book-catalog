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
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

// flowTTL — время жизни незавершённого login flow (state в памяти);
// httpTimeout — таймаут HTTP-запросов к провайдеру (discovery, token endpoint).
const (
	flowTTL     = 10 * time.Minute
	httpTimeout = 15 * time.Second
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "oidc") }

// Ошибки OIDC-клиента: провайдер не сконфигурирован, state не найден
// или просрочен, ID-токен отсутствует/невалиден.
var (
	ErrNotConfigured = errors.New("OIDC is not configured")
	ErrUnknownState  = errors.New("unknown or expired login state")
	ErrIDToken       = errors.New("invalid ID token")
)

// Config — параметры OIDC-клиента. ClientSecret и токены в логи не попадают.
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
	// RoleMapped — настроен маппинг роли из claim (AdminClaim/AdminValue):
	// только тогда сервис обновляет роль при повторных входах.
	RoleMapped bool
}

// loginFlow — состояние одной попытки входа, привязанной к state:
// PKCE verifier (S256-челлендж отправлен в authorization request) и
// ожидаемый nonce для сверки с ID-токеном. Link-пометка отличает flow
// привязки идентичности к текущему пользователю от обычного входа.
type loginFlow struct {
	CodeVerifier string
	Nonce        string
	ExpiresAt    time.Time
	Link         bool
}

// nonceContextKey — ключ контекста callback-запроса, по которому верификатор
// ID-токена получает ожидаемый nonce текущего flow.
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

// NewClient создаёт OIDC-клиент; nil HTTPClient заменяется клиентом
// с httpTimeout.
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

// relyingParty лениво инициализирует провайдера (discovery документа,
// JWKS) при первом запросе: недоступность провайдера в момент старта
// сервера не должна ронять приложение. Результат и ошибка кэшируются
// в sync.Once.
func (client *Client) relyingParty(ctx context.Context) (rp.RelyingParty, error) {
	client.initOnce.Do(func() {
		scopes := client.config.Scopes
		if len(scopes) == 0 {
			scopes = []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail}
		}
		// Issuer передаём как сконфигурирован: zitadel сверяет его с полем
		// issuer discovery-документа строго (ErrIssuerInvalid), а слэш на
		// конце — часть идентификатора (Authentik отдаёт iss со слэшем).
		// URL discovery при этом строится безопасно: библиотека сама
		// нормализует слэш при склейке с /.well-known/openid-configuration.
		client.provider, client.initErr = rp.NewRelyingPartyOIDC(
			ctx,
			client.config.Issuer,
			client.config.ClientID,
			client.config.ClientSecret,
			client.config.RedirectURI,
			scopes,
			rp.WithHTTPClient(client.config.HTTPClient),
			// Принимаем алгоритмы подписи, задекларированные провайдером в
			// discovery (id_token_signing_alg_values_supported): по умолчанию
			// верификатор знает только RS256, а Authentik/Keycloak могут
			// подписывать ES256/EdDSA. Поле обязательно по спецификации
			// (OIDC Discovery, section 3), доверяем документу своего issuer'а.
			rp.WithSigningAlgsFromDiscovery(),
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

// LoginURL формирует URL авторизации провайдера для обычного входа.
func (client *Client) LoginURL(ctx context.Context) (string, error) {
	return client.authURL(ctx, false)
}

// LinkURL формирует URL авторизации для привязки идентичности к уже
// аутентифицированному пользователю: callback получит пометку link и
// привяжет identity к текущей сессии вместо создания нового пользователя.
func (client *Client) LinkURL(ctx context.Context) (string, error) {
	return client.authURL(ctx, true)
}

// authURL формирует URL авторизации провайдера (PKCE S256 + nonce)
// и запоминает flow по state для последующей сверки в HandleCallback.
func (client *Client) authURL(ctx context.Context, link bool) (string, error) {
	if !client.Enabled() {
		return "", ErrNotConfigured
	}
	provider, err := client.relyingParty(ctx)
	if err != nil {
		logger().Error("initialize OIDC provider failed", "error", err)
		return "", fmt.Errorf("initialize OIDC provider: %w", err)
	}

	// State связывает callback с flow (защита от CSRF), nonce — с ID-токеном,
	// PKCE verifier подтверждает, что код обменивает тот же клиент, который
	// начал вход. Значения случайные и живут в памяти только flowTTL.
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
		Link:         link,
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
// nonce из flow и возвращаем внешнюю идентичность. Второе возвращаемое
// значение — пометка link-flow (привязка к текущему пользователю).
func (client *Client) HandleCallback(ctx context.Context, state, code string) (Identity, bool, error) {
	if !client.Enabled() {
		return Identity{}, false, ErrNotConfigured
	}
	flow, err := client.takeFlow(state)
	if err != nil {
		// Обычно это устаревший или подделанный callback — без секретов.
		logger().Warn("OIDC login state unknown or expired")
		return Identity{}, false, err
	}
	provider, err := client.relyingParty(ctx)
	if err != nil {
		logger().Error("initialize OIDC provider failed", "error", err)
		return Identity{}, false, fmt.Errorf("initialize OIDC provider: %w", err)
	}

	// Nonce сверяет верификатор через контекст.
	ctx = context.WithValue(ctx, nonceContextKey{}, flow.Nonce)
	tokens, err := rp.CodeExchange[*oidc.IDTokenClaims](ctx, code, provider, rp.WithCodeVerifier(flow.CodeVerifier))
	if err != nil {
		logger().Error("OIDC code exchange failed", "error", err)
		return Identity{}, false, fmt.Errorf("exchange authorization code: %w", err)
	}
	claims := tokens.IDTokenClaims
	if claims == nil {
		logger().Warn("OIDC ID token has no claims")
		return Identity{}, false, ErrIDToken
	}
	identity, err := client.identityFromClaims(claims, tokens.IDToken)
	if err != nil {
		return Identity{}, false, err
	}
	return identity, flow.Link, nil
}

// takeFlow забирает flow по state (одноразово: повторный callback со тем же
// state не сработает) и отвергает просроченные flow.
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

// pruneFlowsLocked удаляет просроченные flow. Вызывается под client.mu.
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
		identity.RoleMapped = true
	}
	if identity.Login == "" {
		// Провайдер не вернул ни одного подходящего claim: вход не сможет
		// смапиться на локальный логин.
		logger().Warn("OIDC identity has no login claim", "issuer", identity.Issuer, "subject", identity.Subject)
	}
	// Отладочный след маппинга: какие claims вообще пришли и во что они
	// превратились. Токен и секреты не логируем; значения показываем только
	// для настроенных claim'ов (username/admin), остальное — имена.
	logAttrs := []any{
		"issuer", identity.Issuer,
		"subject", identity.Subject,
		"login", identity.Login,
		"display_name", identity.DisplayName,
		"admin", identity.Admin,
		"role_mapped", identity.RoleMapped,
		"username_claim", client.config.UsernameClaim,
		"claims", sortedClaimNames(rawIDToken),
	}
	if client.config.AdminClaim != "" {
		logAttrs = append(logAttrs,
			"admin_claim", client.config.AdminClaim,
			"admin_value", client.config.AdminValue,
			"admin_claim_value", rawClaimValue(rawIDToken, client.config.AdminClaim),
		)
	}
	logger().Debug("OIDC identity resolved", logAttrs...)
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

// stringClaim извлекает строковый claim из сырого payload токена.
func stringClaim(rawIDToken, name string) string {
	value, _ := rawClaims(rawIDToken)[name].(string)
	return value
}

// rawClaimValue возвращает значение claim как есть (строка, массив и т.д.) —
// для отладочного лога маппинга роли.
func rawClaimValue(rawIDToken, name string) any {
	return rawClaims(rawIDToken)[name]
}

// sortedClaimNames возвращает отсортированные имена claims из payload:
// по ним видно, какие claims реально присылает провайдер, без значений.
func sortedClaimNames(rawIDToken string) []string {
	claims := rawClaims(rawIDToken)
	names := make([]string, 0, len(claims))
	for name := range claims {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// claimEquals сверяет claim со значением; claim может быть строкой или
// массивом строк (например, groups).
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

// randomValue генерирует криптостойкое случайное значение в base64url
// (state, nonce, PKCE verifier).
func randomValue(byteLength int) (string, error) {
	value := make([]byte, byteLength)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}
