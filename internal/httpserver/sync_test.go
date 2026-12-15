package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func newSyncTestServer(t *testing.T) (http.Handler, *users.Service, catalog.Publication) {
	t.Helper()
	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	userService := users.NewService(
		userssqlite.NewStore(database),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		time.Hour,
	)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	readingStore := readingsqlite.NewStore(database)
	readingService := reading.NewService(readingStore, readingStore, nil, 30*time.Minute)

	publication := catalog.Publication{
		ID:        uuid.Must(uuid.NewV7()),
		Title:     "Sync Book",
		SortTitle: "sync book",
		File: &catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: uuid.Nil,
			Format:        "fb2",
			Hash:          "xxh64:cafe",
		},
	}
	publication.File.PublicationID = publication.ID
	importer := &fakeImporter{page: catalog.PublicationPage{Items: []catalog.Publication{publication}}}
	syncService := syncer.NewService(syncer.NewStore(database), readingService, userService, importer, importer)
	readingStore.SetChangeNotifier(syncService.Notify)

	handler := New(testLogger(), Dependencies{
		Users:        userService,
		AuthMode:     "auto",
		ReadingState: readingService,
		Sync:         syncService,
		Importer:     importer,
	}).Handler()
	return handler, userService, publication
}

func TestSyncHTTPPullPush(t *testing.T) {
	t.Parallel()
	handler, userService, publication := newSyncTestServer(t)
	ctx := context.Background()

	// Без пользователей — open mode (Nil UUID): push прогресса и pull журнала.
	op := map[string]any{
		"operationId": uuid.Must(uuid.NewV7()).String(),
		"entityType":  "progress",
		"entityId":    publication.File.ID,
		"operation":   "upsert",
		"deviceId":    "device-open",
		"data": map[string]any{
			"locator":  map[string]any{"type": "cfi", "cfi": "/6/2"},
			"fraction": 0.5,
		},
	}
	doJSON(t, handler, http.MethodPost, "/api/v1/sync/push", map[string]any{
		"batchId":    "batch-open",
		"deviceId":   "device-open",
		"operations": []any{op},
	}, http.StatusOK)

	body := doJSON(t, handler, http.MethodGet, "/api/v1/sync/pull?cursor=0", nil, http.StatusOK)
	var pull syncer.PullResponse
	if err := json.Unmarshal(body, &pull); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	// Прогресс + автостатус reading.
	if len(pull.Changes) != 2 || pull.HasMore || pull.NextCursor != 2 {
		t.Fatalf("open mode pull = %+v, want 2 changes, nextCursor 2", pull)
	}

	// Валидация query-параметров.
	doJSON(t, handler, http.MethodGet, "/api/v1/sync/pull?cursor=-1", nil, http.StatusBadRequest)
	doJSON(t, handler, http.MethodGet, "/api/v1/sync/pull?limit=1000", nil, http.StatusBadRequest)
	doJSON(t, handler, http.MethodGet, "/api/v1/sync/pull?cursor=abc", nil, http.StatusBadRequest)

	// Создаём пользователя: режим закрывается, без токена — 401.
	if _, err := userService.Create(ctx, users.CreateUserInput{
		Login:    "alice",
		Password: "password-123",
		Role:     users.RoleReader,
	}); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if err := userService.LoadHasUsers(ctx); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	doJSON(t, handler, http.MethodGet, "/api/v1/sync/pull", nil, http.StatusUnauthorized)
	doJSON(t, handler, http.MethodPost, "/api/v1/sync/push", map[string]any{}, http.StatusUnauthorized)

	token := loginAndGetToken(t, handler, "alice", "password-123")
	authPush := httptest.NewRequest(http.MethodPost, "/api/v1/sync/push", bytes.NewReader([]byte(`{
		"operations": [{
			"operationId": "`+uuid.Must(uuid.NewV7()).String()+`",
			"entityType": "annotation",
			"entityId": "`+uuid.Must(uuid.NewV7()).String()+`",
			"operation": "upsert",
			"data": {
				"fileId": "`+publication.File.ID.String()+`",
				"kind": "bookmark",
				"locator": {"type": "cfi", "cfi": "/6/4"},
				"excerpt": "chapter 2"
			}
		}]
	}`)))
	authPush.Header.Set("Authorization", "Bearer "+token)
	authPushRec := httptest.NewRecorder()
	handler.ServeHTTP(authPushRec, authPush)
	if authPushRec.Code != http.StatusOK {
		t.Fatalf("auth push status = %d, body: %s", authPushRec.Code, authPushRec.Body.String())
	}

	authPull := httptest.NewRequest(http.MethodGet, "/api/v1/sync/pull", nil)
	authPull.Header.Set("Authorization", "Bearer "+token)
	authPullRec := httptest.NewRecorder()
	handler.ServeHTTP(authPullRec, authPull)
	if authPullRec.Code != http.StatusOK {
		t.Fatalf("auth pull status = %d, body: %s", authPullRec.Code, authPullRec.Body.String())
	}
	var userPull syncer.PullResponse
	if err := json.Unmarshal(authPullRec.Body.Bytes(), &userPull); err != nil {
		t.Fatalf("decode user pull: %v", err)
	}
	// Изменения open mode не попадают в журнал залогиненного пользователя.
	if len(userPull.Changes) != 1 || userPull.Changes[0].EntityType != syncer.EntityAnnotation {
		t.Fatalf("user pull = %+v, want 1 annotation change", userPull)
	}
}

// readSSEFrame читает одно SSE-событие до пустой строки.
func readSSEFrame(reader *bufio.Reader) (string, error) {
	var lines []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			return strings.Join(lines, "\n"), nil
		}
		lines = append(lines, line)
	}
}

func TestSyncEventsSSE(t *testing.T) {
	t.Parallel()
	handler, _, publication := newSyncTestServer(t)
	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/sync/events", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("GET /sync/events error = %v", err)
	}
	defer response.Body.Close()

	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, Content-Type = %q, want text/event-stream; body: %s", response.StatusCode, got, body)
	}
	reader := bufio.NewReader(response.Body)
	ready, err := readSSEFrame(reader)
	if err != nil {
		t.Fatalf("read ready frame: %v", err)
	}
	if !strings.Contains(ready, "event: ready") || !strings.Contains(ready, `"cursor":0`) {
		t.Fatalf("ready frame = %q, want cursor 0", ready)
	}

	// Запись прогресса через обычный REST-будит SSE-подписчика после коммита.
	payload := fmt.Sprintf(`{"fileId":%q,"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.4,"deviceId":"sse-test"}`,
		publication.File.ID)
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/api/v1/reading/progress", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequest(put) error = %v", err)
	}
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := server.Client().Do(putReq)
	if err != nil {
		t.Fatalf("PUT progress error = %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT progress status = %d", putResp.StatusCode)
	}

	change, err := readSSEFrame(reader)
	if err != nil {
		t.Fatalf("read change frame: %v", err)
	}
	// Прогресс (seq=1) + автостатус reading (seq=2) → уведомление схлопывается,
	// а клиент получает актуальный cursor=2 для pull.
	if !strings.Contains(change, "event: change") || !strings.Contains(change, `"cursor":2`) {
		t.Fatalf("change frame = %q, want event: change cursor 2", change)
	}
}
