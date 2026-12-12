package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

// newReadingTestServer собирает сервер с настоящими users/reading сервисами
// поверх временной users.sqlite и фейковым каталогом с одной публикацией
// и файлом. authMode "auto" без пользователей = open mode (Nil UUID).
func newReadingTestServer(t *testing.T, authMode string) (http.Handler, *fakeImporter, catalog.Publication) {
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
	readingStateService := reading.NewService(readingStore, readingStore, nil, 30*time.Minute)

	publication := catalog.Publication{
		ID:        uuid.Must(uuid.NewV7()),
		Title:     "Тестовая книга",
		SortTitle: "тестовая книга",
		File: &catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: uuid.Nil, // заполняется ниже
			Format:        "fb2",
			Hash:          "xxh64:beef",
		},
	}
	publication.File.PublicationID = publication.ID
	importer := &fakeImporter{page: catalog.PublicationPage{Items: []catalog.Publication{publication}}}

	handler := New(testLogger(), Dependencies{
		Users:        userService,
		AuthMode:     authMode,
		ReadingState: readingStateService,
		Importer:     importer,
	}).Handler()
	return handler, importer, publication
}

func doJSON(t *testing.T, handler http.Handler, method, path string, body any, wantStatus int) []byte {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != wantStatus {
		t.Fatalf("%s %s status = %d, want %d; body: %s", method, path, response.Code, wantStatus, response.Body.String())
	}
	return response.Body.Bytes()
}

func TestReadingProgressFlow(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "auto")

	// Сохранение позиции: публикация, формат и хэш резолвятся сервером.
	body := doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi", "cfi": "/6/2!/4"},
		"fraction": 0.42,
		"deviceId": "device-a",
	}, http.StatusOK)
	var putResponse ReadingProgressResponse
	if err := json.Unmarshal(body, &putResponse); err != nil {
		t.Fatalf("decode put response: %v", err)
	}
	if !putResponse.Applied || putResponse.Progress.Fraction != 0.42 {
		t.Fatalf("put response = %+v", putResponse)
	}
	if putResponse.Progress.PublicationID != publication.ID || putResponse.Progress.Format != "fb2" {
		t.Fatalf("resolved progress = %+v, want publication/format from catalog", putResponse.Progress)
	}

	// Чтение позиции по fileId.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/progress?fileId="+publication.File.ID.String(), nil, http.StatusOK)
	var getResponse ReadingProgressResponse
	if err := json.Unmarshal(body, &getResponse); err != nil {
		t.Fatalf("decode get response: %v", err)
	}
	if getResponse.Progress.Fraction != 0.42 || getResponse.Progress.Version != 1 {
		t.Fatalf("get response = %+v", getResponse)
	}

	// Все позиции публикации.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/progress?publicationId="+publication.ID.String(), nil, http.StatusOK)
	var listResponse ReadingProgressListResponse
	if err := json.Unmarshal(body, &listResponse); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listResponse.Items) != 1 {
		t.Fatalf("publication progress = %+v, want 1 item", listResponse)
	}

	// «Продолжить чтение» с обогащением карточкой.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/continue", nil, http.StatusOK)
	var continueResponse ReadingContinueResponse
	if err := json.Unmarshal(body, &continueResponse); err != nil {
		t.Fatalf("decode continue response: %v", err)
	}
	if len(continueResponse.Items) != 1 || continueResponse.Total != 1 {
		t.Fatalf("continue = %+v, want 1 item", continueResponse)
	}
	if continueResponse.Items[0].Publication == nil || continueResponse.Items[0].Publication.Title != publication.Title {
		t.Fatalf("continue publication = %+v", continueResponse.Items[0].Publication)
	}

	// История: одна сессия.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/history", nil, http.StatusOK)
	var historyResponse ReadingHistoryResponse
	if err := json.Unmarshal(body, &historyResponse); err != nil {
		t.Fatalf("decode history response: %v", err)
	}
	if len(historyResponse.Items) != 1 || historyResponse.Items[0].Publication == nil {
		t.Fatalf("history = %+v, want 1 enriched session", historyResponse)
	}

	// Сброс позиции.
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/progress/delete", map[string]any{
		"fileId": publication.File.ID,
	}, http.StatusOK)
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/progress?fileId="+publication.File.ID.String(), nil, http.StatusNotFound)
}

func TestReadingContinueToleratesMissingPublication(t *testing.T) {
	t.Parallel()
	handler, importer, publication := newReadingTestServer(t, "auto")

	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi", "cfi": "/6/2"},
		"fraction": 0.1,
	}, http.StatusOK)

	// Публикация исчезла из каталога: список не падает, карточка — null.
	importer.page = catalog.PublicationPage{}
	body := doJSON(t, handler, http.MethodGet, "/api/v1/reading/continue", nil, http.StatusOK)
	var response ReadingContinueResponse
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode continue response: %v", err)
	}
	if len(response.Items) != 1 || response.Items[0].Publication != nil {
		t.Fatalf("continue = %+v, want 1 item with null publication", response)
	}
}

func TestReadingAutoStatusFromProgress(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "auto")

	statusOf := func() reading.Status {
		t.Helper()
		body := doJSON(t, handler, http.MethodGet, "/api/v1/reading/status?publicationId="+publication.ID.String(), nil, http.StatusOK)
		var response ReadingStatusResponse
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatalf("decode status response: %v", err)
		}
		return response.Status.Status
	}

	// Принятая позиция ставит «читаю» — полка reading наполняется без
	// ручной установки статуса.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi", "cfi": "/6/2"},
		"fraction": 0.4,
	}, http.StatusOK)
	if status := statusOf(); status != reading.StatusReading {
		t.Fatalf("status after progress = %q, want reading", status)
	}

	// Порог прочитанности переводит в «прочитано».
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi", "cfi": "/6/9"},
		"fraction": 0.99,
	}, http.StatusOK)
	if status := statusOf(); status != reading.StatusDone {
		t.Fatalf("status at threshold = %q, want done", status)
	}

	// Полка прочитанного наполнилась автоматически и несёт последнюю позицию.
	body := doJSON(t, handler, http.MethodGet, "/api/v1/reading/statuses?status=done", nil, http.StatusOK)
	var shelfResponse ReadingStatusShelfResponse
	if err := json.Unmarshal(body, &shelfResponse); err != nil {
		t.Fatalf("decode shelf response: %v", err)
	}
	if len(shelfResponse.Items) != 1 || shelfResponse.Items[0].Publication == nil {
		t.Fatalf("done shelf = %+v, want 1 enriched item", shelfResponse)
	}
	if progress := shelfResponse.Items[0].Progress; progress == nil || progress.Fraction != 0.99 {
		t.Fatalf("shelf progress = %+v, want fraction 0.99", progress)
	}
}

func TestReadingStatusFlow(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "auto")

	// Статус не задан — не 404, а "none".
	body := doJSON(t, handler, http.MethodGet, "/api/v1/reading/status?publicationId="+publication.ID.String(), nil, http.StatusOK)
	var statusResponse ReadingStatusResponse
	if err := json.Unmarshal(body, &statusResponse); err != nil {
		t.Fatalf("decode status response: %v", err)
	}
	if statusResponse.Status.Status != reading.StatusNone {
		t.Fatalf("unset status = %q, want none", statusResponse.Status.Status)
	}

	// Установка статуса.
	body = doJSON(t, handler, http.MethodPut, "/api/v1/reading/status", map[string]any{
		"publicationId": publication.ID,
		"status":        "done",
	}, http.StatusOK)
	if err := json.Unmarshal(body, &statusResponse); err != nil {
		t.Fatalf("decode put status response: %v", err)
	}
	if statusResponse.Status.Status != reading.StatusDone {
		t.Fatalf("put status = %q, want done", statusResponse.Status.Status)
	}

	// Полка прочитанного с обогащением.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/statuses?status=done", nil, http.StatusOK)
	var shelfResponse ReadingStatusShelfResponse
	if err := json.Unmarshal(body, &shelfResponse); err != nil {
		t.Fatalf("decode shelf response: %v", err)
	}
	if len(shelfResponse.Items) != 1 || shelfResponse.Total != 1 ||
		shelfResponse.Items[0].Publication == nil {
		t.Fatalf("shelf = %+v, want 1 enriched item", shelfResponse)
	}

	// Снятие статуса.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/status", map[string]any{
		"publicationId": publication.ID,
		"status":        "none",
	}, http.StatusOK)
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/status?publicationId="+publication.ID.String(), nil, http.StatusOK)
	if err := json.Unmarshal(body, &statusResponse); err != nil {
		t.Fatalf("decode status response: %v", err)
	}
	if statusResponse.Status.Status != reading.StatusNone {
		t.Fatalf("status after none = %q", statusResponse.Status.Status)
	}
}

func TestReadingValidationAndNotFound(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "auto")

	// Неизвестный файл — 404 (резолв через каталог).
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   uuid.Must(uuid.NewV7()),
		"locator":  map[string]any{"type": "cfi"},
		"fraction": 0.5,
	}, http.StatusNotFound)

	// Локатор без type — 400.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"cfi": "/6/2"},
		"fraction": 0.5,
	}, http.StatusBadRequest)

	// fraction вне диапазона — 400.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi"},
		"fraction": 1.5,
	}, http.StatusBadRequest)

	// Неизвестный статус — 400.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/status", map[string]any{
		"publicationId": publication.ID,
		"status":        "bogus",
	}, http.StatusBadRequest)

	// Неизвестная публикация — 404.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/status", map[string]any{
		"publicationId": uuid.Must(uuid.NewV7()),
		"status":        "done",
	}, http.StatusNotFound)

	// page и cursor вместе — 400.
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/continue?page=2&cursor=abc", nil, http.StatusBadRequest)

	// Оба/ни одного идентификатора в GET progress — 400.
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/progress", nil, http.StatusBadRequest)
}

func TestReadingRequiresAuth(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "required")

	// Закрытый режим без сессии — 401 на всех маршрутах чтения.
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/continue", nil, http.StatusUnauthorized)
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/annotations?fileId="+publication.File.ID.String(), nil, http.StatusUnauthorized)
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/progress", map[string]any{
		"fileId":   publication.File.ID,
		"locator":  map[string]any{"type": "cfi"},
		"fraction": 0.5,
	}, http.StatusUnauthorized)
}

func TestReadingAnnotationFlow(t *testing.T) {
	t.Parallel()
	handler, _, publication := newReadingTestServer(t, "auto")

	// Создание выделения: публикация и хэш резолвятся сервером.
	body := doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations", map[string]any{
		"fileId":  publication.File.ID,
		"kind":    "highlight",
		"locator": map[string]any{"type": "cfi", "cfi": "/6/2!/4,/1:0,/3:10"},
		"color":   "#FFCC00",
		"excerpt": "выделенный фрагмент",
	}, http.StatusOK)
	var createResponse ReadingAnnotationResponse
	if err := json.Unmarshal(body, &createResponse); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	annotation := createResponse.Annotation
	if annotation.ID == uuid.Nil || annotation.PublicationID != publication.ID {
		t.Fatalf("created annotation = %+v, want resolved publication", annotation)
	}
	if annotation.Color != "#ffcc00" || annotation.Version != 1 {
		t.Fatalf("created annotation = color %q version %d", annotation.Color, annotation.Version)
	}

	// Заметка с текстом.
	body = doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations", map[string]any{
		"fileId":  publication.File.ID,
		"kind":    "note",
		"locator": map[string]any{"type": "cfi", "cfi": "/6/4"},
		"body":    "важная мысль",
	}, http.StatusOK)
	var noteResponse ReadingAnnotationResponse
	if err := json.Unmarshal(body, &noteResponse); err != nil {
		t.Fatalf("decode note response: %v", err)
	}

	// Список файла в порядке создания.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/annotations?fileId="+publication.File.ID.String(), nil, http.StatusOK)
	var listResponse ReadingAnnotationListResponse
	if err := json.Unmarshal(body, &listResponse); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listResponse.Total != 2 || len(listResponse.Items) != 2 ||
		listResponse.Items[0].Kind != reading.AnnotationHighlight ||
		listResponse.Items[1].Kind != reading.AnnotationNote {
		t.Fatalf("list = %+v, want highlight+note", listResponse)
	}

	// Правка: цвет выделения и текст заметки.
	body = doJSON(t, handler, http.MethodPatch, "/api/v1/reading/annotations", map[string]any{
		"annotationId": annotation.ID,
		"color":        "#00ff00",
	}, http.StatusOK)
	var patchResponse ReadingAnnotationResponse
	if err := json.Unmarshal(body, &patchResponse); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if patchResponse.Annotation.Color != "#00ff00" || patchResponse.Annotation.Version != 2 {
		t.Fatalf("patched annotation = %+v", patchResponse.Annotation)
	}

	// Валидация: заметка без текста — 400; body выделению — 400;
	// неизвестный файл — 404; чужая/несуществующая аннотация — 404.
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations", map[string]any{
		"fileId":  publication.File.ID,
		"kind":    "note",
		"locator": map[string]any{"type": "cfi", "cfi": "/6/6"},
	}, http.StatusBadRequest)
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations", map[string]any{
		"fileId":  publication.File.ID,
		"kind":    "highlight",
		"locator": map[string]any{"type": "cfi", "cfi": "/6/6"},
		"body":    "так нельзя",
	}, http.StatusBadRequest)
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations", map[string]any{
		"fileId":  uuid.Must(uuid.NewV7()),
		"kind":    "bookmark",
		"locator": map[string]any{"type": "cfi", "cfi": "/6/6"},
	}, http.StatusNotFound)
	doJSON(t, handler, http.MethodPatch, "/api/v1/reading/annotations", map[string]any{
		"annotationId": uuid.Must(uuid.NewV7()),
		"color":        "#00ff00",
	}, http.StatusNotFound)

	// Удаление; повторное — 404.
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations/delete", map[string]any{
		"annotationId": annotation.ID,
	}, http.StatusOK)
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/annotations/delete", map[string]any{
		"annotationId": annotation.ID,
	}, http.StatusNotFound)

	// В списке осталась только заметка.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/annotations?fileId="+publication.File.ID.String(), nil, http.StatusOK)
	if err := json.Unmarshal(body, &listResponse); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listResponse.Total != 1 || listResponse.Items[0].ID != noteResponse.Annotation.ID {
		t.Fatalf("list after delete = %+v", listResponse)
	}
}
