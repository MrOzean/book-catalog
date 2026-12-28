package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bookcatalog/internal/kosync"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/users"
)

// KOSync v1 (KOReader) под префиксом /kosync: клиент в поле custom_server
// указывает https://<host>/kosync и дописывает пути протокола напрямую к
// base URL (без версионного сегмента в пути — версия определяется Accept).
// Маршруты протокола намеренно без Swagger-аннотаций: у него свой vendor-
// протокол и нестандартные коды (402, 412, тела {"code":...}).

// Медиа-тип ответов — application/json (K-CT-3). Заголовок Accept запроса
// по K-ACC-3 не ужесточаем: клиент KOReader всегда шлёт vendor-тип, а curl и
// healthcheck-пробы могут слать */* или не слать заголовок вовсе.

// kosyncDocumentPattern — допустимый document id: общий алфавит для PUT и
// GET (K-DOC-ID-1: нельзя принимать на PUT то, что не умеем отдавать на GET).
var kosyncDocumentPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// normalizeKOSyncPath схлопывает двойные слэши только под /kosync ДО внешнего
// http.ServeMux: иначе ServeMux сам отвечает 307 Temporary Redirect, и PUT
// syncs/progress от клиента с base URL вида «/kosync/» уходит на редирект.
func normalizeKOSyncPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/kosync") && strings.Contains(p, "//") {
			for strings.Contains(p, "//") {
				p = strings.ReplaceAll(p, "//", "/")
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = p
			r2.URL.RawPath = ""
			next.ServeHTTP(w, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Реестр маршрутов протокола KOSync.
func (s *Server) registerKOSyncRoutes() {
	methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}
	if !s.deps.KOSyncEnabled || s.deps.KOSync == nil || s.deps.ReadingState == nil {
		notFound := http.HandlerFunc(http.NotFound)
		for _, method := range methods {
			s.mux.Handle(method+" /kosync", notFound)
			s.mux.Handle(method+" /kosync/{rest...}", notFound)
		}
		return
	}

	inner := http.NewServeMux()
	inner.HandleFunc("GET /healthcheck", s.handleKOSyncHealth)
	inner.HandleFunc("POST /users/create", s.handleKOSyncCreateDisabled)
	inner.Handle("GET /users/auth", s.kosyncAuth(http.HandlerFunc(s.handleKOSyncAuth)))
	inner.Handle("PUT /syncs/progress", s.kosyncAuth(http.HandlerFunc(s.handlePutKOSyncProgress)))
	inner.Handle("GET /syncs/progress/{document}", s.kosyncAuth(http.HandlerFunc(s.handleGetKOSyncProgress)))
	// Неподходящие методы на путях протокола отвечают 404, а не автоматическим
	// 405 ServeMux (K-URL-3: путь/метод вне таблицы не маршрутизируется).
	inner.Handle("/users/auth", http.HandlerFunc(http.NotFound))
	inner.Handle("/syncs/progress", http.HandlerFunc(http.NotFound))
	inner.Handle("/syncs/progress/", http.HandlerFunc(http.NotFound))

	// Срезаем префикс /kosync вручную: http.StripPrefix превратил бы путь
	// ровно "/kosync" в "", и внутренний ServeMux ответил бы 301 на "/".
	dispatch := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		rest := strings.TrimPrefix(r.URL.Path, "/kosync")
		if !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		// Пользователь мог указать base URL со слэшем на конце (/kosync/) —
		// клиент допишет ещё один слэш. Схлопываем, чтобы ServeMux не отвечал
		// 301-редиректом (PUT при редиректе может потерять тело).
		for strings.Contains(rest, "//") {
			rest = strings.ReplaceAll(rest, "//", "/")
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = rest
		r2.URL.RawPath = ""
		inner.ServeHTTP(w, r2)
	})

	// Методы указываем явно: бесметодный шаблон поддерева конфликтует с
	// SPA fallback "GET /" по правилам специфичности http.ServeMux.
	for _, method := range methods {
		s.mux.Handle(method+" /kosync", dispatch)
		s.mux.Handle(method+" /kosync/{rest...}", dispatch)
	}
}

// kosyncAuth закрывает аутентифицированные маршруты KOSync. Основной пароль
// аккаунта, OPDS-пароли и веб-сессии не принимаются — только пароль устройства
// KOSync, причём от клиента приходит его MD5 в x-auth-key. Поддерживается и
// Basic Auth (логин + открытый пароль устройства: сервер сам посчитает его MD5)
// для удобства проверки curl'ом и сторонних инструментов.
func (s *Server) kosyncAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Users == nil || s.authOpen() {
			ctx := context.WithValue(r.Context(), userContextKey{}, openModeUser)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}

		login := strings.TrimSpace(r.Header.Get("x-auth-user"))
		key := r.Header.Get("x-auth-key")
		if login == "" && key == "" {
			if basicLogin, basicPassword, ok := r.BasicAuth(); ok {
				login = strings.TrimSpace(basicLogin)
				key = users.KOSyncKeyHex(basicPassword)
			}
		}
		if login == "" || key == "" {
			writeKOSyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
			return
		}

		now := time.Now()
		rateKey := loginRateKey(r, strings.ToLower(login))
		if s.loginLimiter.blocked(rateKey, now) {
			s.logger.Warn("KOSync auth rate limit exceeded", "login", login, "remote_addr", r.RemoteAddr)
			w.Header().Set("Retry-After", "60")
			writeKOSyncError(w, http.StatusTooManyRequests, 2001, "Too many authentication attempts.")
			return
		}

		user, err := s.deps.Users.AuthenticateKOSync(r.Context(), login, key)
		if err != nil {
			s.loginLimiter.fail(rateKey, now)
			s.logger.Warn("KOSync authentication failed", "login", login, "remote_addr", r.RemoteAddr)
			writeKOSyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
			return
		}
		s.loginLimiter.reset(rateKey)
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) handleKOSyncHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"state": "OK"})
}

// Саморегистрация пользователей выключена: пароли устройств создаются только
// владельцем аккаунта в веб-профиле. 402 — намеренный статус эталонного KOSync
// (клиент объявляет expected_status [201, 402]), причина различается по code.
func (s *Server) handleKOSyncCreateDisabled(w http.ResponseWriter, _ *http.Request) {
	writeKOSyncError(w, http.StatusPaymentRequired, 2005, "User registration is disabled.")
}

func (s *Server) handleKOSyncAuth(w http.ResponseWriter, r *http.Request) {
	if _, ok := userFromContext(r.Context()); !ok {
		writeKOSyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorized": "OK"})
}

func (s *Server) handlePutKOSyncProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeKOSyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodySize))
	if err != nil {
		writeKOSyncError(w, http.StatusBadRequest, 103, "Could not parse JSON in body.")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeKOSyncError(w, http.StatusBadRequest, 103, "Could not parse JSON in body.")
		return
	}
	if trimmed[0] != '{' {
		// Массив — код 104, скаляры тоже отклоняем как не-объект.
		writeKOSyncError(w, http.StatusBadRequest, 104, "Body should be a JSON hash.")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		writeKOSyncError(w, http.StatusBadRequest, 103, "Could not parse JSON in body.")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeKOSyncError(w, http.StatusBadRequest, 103, "Could not parse JSON in body.")
		return
	}

	// document: пустой/не строка/с двоеточием — 2004, недопустимые символы — 2007.
	document, isString := payload["document"].(string)
	document = strings.TrimSpace(document)
	if !isString || document == "" || strings.Contains(document, ":") {
		writeKOSyncError(w, http.StatusForbidden, 2004, "Field 'document' not provided.")
		return
	}
	if !kosyncDocumentPattern.MatchString(document) || len(document) > reading.MaxKOSyncDocumentLength {
		writeKOSyncError(w, http.StatusForbidden, 2007,
			"Field 'document' contains characters the read route cannot serve.")
		return
	}

	percentage, ok := kosyncNumber(payload["percentage"])
	if !ok || math.IsNaN(percentage) || math.IsInf(percentage, 0) {
		writeKOSyncError(w, http.StatusForbidden, 2003, "Invalid request")
		return
	}
	progress, ok := payload["progress"].(string)
	if !ok {
		// Толерантность к числовому progress (например "progress": 56):
		// храним и отдаём его всегда строкой.
		if number, isNumber := payload["progress"].(json.Number); isNumber {
			progress = number.String()
			ok = true
		}
	}
	device, _ := payload["device"].(string)
	deviceID := ""
	if rawDeviceID, exists := payload["device_id"]; exists && rawDeviceID != nil {
		rawID, isString := rawDeviceID.(string)
		if !isString {
			writeKOSyncError(w, http.StatusForbidden, 2003, "Invalid request")
			return
		}
		deviceID = rawID
	}
	if !ok || strings.TrimSpace(device) == "" {
		writeKOSyncError(w, http.StatusForbidden, 2003, "Invalid request")
		return
	}

	stored, err := s.deps.KOSync.PushFromKOSync(r.Context(), user.ID, kosync.PushInput{
		Document:   document,
		Progress:   progress,
		Percentage: percentage,
		Device:     device,
		DeviceID:   deviceID,
	})
	if err != nil {
		var validationErr reading.ValidationError
		if errors.As(err, &validationErr) {
			writeKOSyncError(w, http.StatusForbidden, 2003, "Invalid request")
			return
		}
		s.logger.Error("KOSync progress write failed", "user_id", user.ID, "error", err)
		writeKOSyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
		return
	}

	// K-PUT-3: ровно два поля, timestamp в секундах.
	writeJSON(w, http.StatusOK, map[string]any{
		"document":  stored.Document,
		"timestamp": stored.Timestamp,
	})
}

func (s *Server) handleGetKOSyncProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeKOSyncError(w, http.StatusUnauthorized, 2001, "Unauthorized")
		return
	}
	document := strings.TrimSpace(r.PathValue("document"))
	if document == "" || !kosyncDocumentPattern.MatchString(document) || len(document) > reading.MaxKOSyncDocumentLength {
		writeKOSyncError(w, http.StatusForbidden, 2004, "Field 'document' not provided.")
		return
	}

	entry, found, err := s.deps.ReadingState.GetKOSyncProgress(r.Context(), user.ID, document)
	if err != nil {
		s.logger.Error("KOSync progress read failed", "user_id", user.ID, "error", err)
		writeKOSyncError(w, http.StatusBadGateway, 2000, "Unknown server error.")
		return
	}
	if !found {
		// K-GET-3: неизвестный документ — 200 с пустым объектом, НЕ 404 и
		// без ключа percentage (по нему клиент понимает, что прогресса нет).
		writeJSON(w, http.StatusOK, struct{}{})
		return
	}

	response := map[string]any{
		"document":   entry.Document,
		"percentage": entry.Percentage,
		"progress":   entry.Progress,
		"device":     entry.Device,
		"timestamp":  entry.Timestamp,
	}
	if entry.DeviceID != "" {
		response["device_id"] = entry.DeviceID
	}
	writeJSON(w, http.StatusOK, response)
}

// writeKOSyncError — единый формат ошибок протокола {"code":...,"message":...}.
func writeKOSyncError(w http.ResponseWriter, status, code int, message string) {
	writeJSON(w, status, map[string]any{"code": code, "message": message})
}

func kosyncNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		f, err := typed.Float64()
		return f, err == nil
	case float64:
		return typed, true
	case string:
		// Эталонный Lua-сервер делает tonumber() — числовую строку принимает.
		f, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
