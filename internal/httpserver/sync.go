package httpserver

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"bookcatalog/internal/syncer"
)

// sseKeepAliveInterval — период комментария keep-alive в SSE-потоке, чтобы
// прокси и браузер не закрывали idle-соединение раньше времени.
const sseKeepAliveInterval = 25 * time.Second

// HTTP-слой cursor-based синхронизации личных данных (M3).
// Конвенция API: чтение — GET с query, запись пакета — POST с телом.
// Все маршруты под requireAuth; изменения изолированы по userID.

// handleSyncPull возвращает страницу журнала изменений после cursor.
//
//	@Summary		Получить изменения для синхронизации
//	@Description	Возвращает до limit записей журнала личных данных (прогресс, статусы, аннотации, настройки) с seq > cursor в порядке возрастания seq. Курсор — монотонный номер записи журнала, не время устройства. Клиент сохраняет nextCursor даже при hasMore=false. Если cursor больше max(seq) журнала (после restore из бэкапа), возвращается reset=true и nextCursor=текущий max(seq) — клиент начинает полную синхронизацию.
//	@Tags			sync
//	@Produce		json
//	@Param			cursor	query		int			false	"Позиция в журнале (0 — с начала)"	minimum(0)
//	@Param			limit	query		int			false	"Размер страницы"	default(200)	minimum(1)	maximum(500)
//	@Success		200		{object}	syncer.PullResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/sync/pull [get]
func (s *Server) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	cursor := int64(0)
	if rawCursor := r.URL.Query().Get("cursor"); rawCursor != "" {
		parsed, err := strconv.ParseInt(rawCursor, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cursor must be an integer"})
			return
		}
		cursor = parsed
	}
	limit := 0
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be an integer"})
			return
		}
		limit = parsed
	}

	response, err := s.deps.Sync.Pull(r.Context(), user.ID, cursor, limit)
	if err != nil {
		s.writeSyncError(w, err, "pull sync changes")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleSyncPush применяет пакет операций клиентского outbox.
//
//	@Summary		Отправить изменения на синхронизацию
//	@Description	Применяет до 500 операций outbox устройства. Каждая операция идемпотентна по operationId: повторная доставка возвращает сохранённый результат без повторной записи. Конфликты версий (baseVersion) и LWW возвращаются со статусом conflict и актуальной сущностью. После push клиент выполняет pull от своего cursor.
//	@Tags			sync
//	@Accept			json
//	@Produce		json
//	@Param			batch	body		syncer.PushBatch	true	"Пакет операций устройства"
//	@Success		200		{object}	syncer.PushResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/sync/push [post]
func (s *Server) handleSyncPush(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var batch syncer.PushBatch
	if err := decodeJSON(w, r, &batch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	response, err := s.deps.Sync.Push(r.Context(), user.ID, batch)
	if err != nil {
		s.writeSyncError(w, err, "push sync operations")
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleSyncEvents открывает SSE-канал уведомлений об изменениях.
//
//	@Summary		Realtime-уведомления синхронизации (SSE)
//	@Description	Открывает поток Server-Sent Events. Событие ready сообщает текущий cursor журнала при подключении, событие change — что в журнале появились изменения пользователя. Это только ускоритель: клиент обязан получать данные через GET /api/v1/sync/pull от своего курсора.
//	@Tags			sync
//	@Produce		text/event-stream
//	@Success		200	{string}	string	"SSE-поток (retry, ready, change, keep-alive)"
//	@Failure		401	{object}	ErrorResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/sync/events [get]
func (s *Server) handleSyncEvents(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming is not supported"})
		return
	}

	// Подписка ДО чтения текущего cursor: иначе изменение, закоммиченное
	// между чтением seq и подпиской, не разбудило бы клиента до следующего.
	events, unsubscribe := s.deps.Sync.Subscribe(user.ID)
	defer unsubscribe()

	cursor, err := s.deps.Sync.CurrentSeq(r.Context(), user.ID)
	if err != nil {
		s.writeSyncError(w, err, "sync events cursor")
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("Connection", "keep-alive")
	// Отключаем буферизацию ответа в nginx для мгновенной доставки событий.
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	serverHLC := s.deps.Sync.ServerHLC()
	_, _ = fmt.Fprintf(w, "retry: 3000\nevent: ready\ndata: {\"cursor\":%d,\"serverHlc\":%q}\n\n", cursor, serverHLC)
	flusher.Flush()

	ticker := time.NewTicker(sseKeepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case _, open := <-events:
			if !open {
				return
			}
			cursor, err := s.deps.Sync.CurrentSeq(r.Context(), user.ID)
			if err != nil {
				s.logger.Warn("sync events cursor failed", "error", err)
				return
			}
			_, _ = fmt.Fprintf(w, "event: change\ndata: {\"cursor\":%d}\n\n", cursor)
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

// writeSyncError мапит ошибки синхронизации: валидация → 400, дедлайн → 503,
// остальное → 500.
func (s *Server) writeSyncError(w http.ResponseWriter, err error, operation string) {
	var validationErr syncer.ValidationError
	if errors.As(err, &validationErr) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
		return
	}
	s.writeCatalogError(w, err, operation)
}
