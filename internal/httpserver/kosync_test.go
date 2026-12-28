package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/kosync"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

type fakeKOSyncCatalog struct {
	byDigest map[string]catalog.MediaFile
	byFileID map[uuid.UUID][]string
}

func (c *fakeKOSyncCatalog) FindMediaFileByDigest(_ context.Context, digest string) (catalog.MediaFile, uuid.UUID, error) {
	file, ok := c.byDigest[digest]
	if !ok {
		return catalog.MediaFile{}, uuid.Nil, catalog.ErrMediaFileNotFound
	}
	return file, uuid.Must(uuid.NewV7()), nil
}

func (c *fakeKOSyncCatalog) MediaFileDigestValues(_ context.Context, fileID uuid.UUID) ([]string, error) {
	d, ok := c.byFileID[fileID]
	if !ok {
		return nil, catalog.ErrMediaFileNotFound
	}
	return d, nil
}

func (c *fakeKOSyncCatalog) RecordMediaFileDigests(_ context.Context, _ uuid.UUID, _ []catalog.MediaFileDigestItem) error {
	return nil
}

type kosyncTestEnv struct {
	handler    http.Handler
	users      *users.Service
	reading    *reading.Service
	db         *sqlite.DB
	notifyHits *atomic.Int32
}

func newKOSyncTestEnv(t *testing.T, authMode string, enabled bool, catalogIndex kosync.CatalogDigestIndex) *kosyncTestEnv {
	t.Helper()
	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	userStore := userssqlite.NewStore(database)
	userService := users.NewService(userStore, logger, time.Hour)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	userService.SetKOSyncPasswordPolicy(users.OPDSPasswordPolicyStandard)

	readingStore := readingsqlite.NewStore(database)
	readingService := reading.NewService(readingStore, nil, nil, 0)
	notifyHits := &atomic.Int32{}
	readingStore.SetChangeNotifier(func(uuid.UUID) { notifyHits.Add(1) })

	var bridge *kosync.Bridge
	if catalogIndex != nil {
		bridge = kosync.NewBridge(catalogIndex, readingService, logger)
	} else {
		bridge = kosync.NewBridge(nil, readingService, logger)
	}
	readingService.SetProgressListener(bridge.HandleWebProgress)

	handler := New(testLogger(), Dependencies{
		KOSync:               bridge,
		KOSyncEnabled:        enabled,
		KOSyncPasswordPolicy: users.OPDSPasswordPolicyStandard,
		Users:                userService,
		AuthMode:             authMode,
		ReadingState:         readingService,
		UI: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"spa": "ok"})
		}),
	}).Handler()

	return &kosyncTestEnv{
		handler: handler, users: userService, reading: readingService,
		db: database, notifyHits: notifyHits,
	}
}

func createKOSyncUser(t *testing.T, env *kosyncTestEnv, login, accountPassword, devicePassword string) users.User {
	t.Helper()
	ctx := context.Background()
	user, err := env.users.Create(ctx, users.CreateUserInput{
		Login: login, Password: accountPassword, Role: users.RoleReader,
	})
	if err != nil {
		t.Fatalf("Create(%s) error = %v", login, err)
	}
	if _, err := env.users.CreateKOSyncCredential(ctx, user.ID, "KOReader", devicePassword); err != nil {
		t.Fatalf("CreateKOSyncCredential() error = %v", err)
	}
	return user
}

func doKOSyncRequest(handler http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/vnd.koreader.v1+json")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func kosyncAuthHeaders(login, password string) map[string]string {
	return map[string]string{
		"x-auth-user": login,
		"x-auth-key":  users.KOSyncKeyHex(password),
	}
}

func decodeErrorCode(t *testing.T, response *httptest.ResponseRecorder) int {
	t.Helper()
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON (%d): %q: %v", response.Code, response.Body.String(), err)
	}
	return body.Code
}

func TestKOSyncHealthAuthAndDisabledRouting(t *testing.T) {
	t.Parallel()

	t.Run("disabled returns 404 and never SPA", func(t *testing.T) {
		t.Parallel()
		env := newKOSyncTestEnv(t, "open", false, nil)
		for _, req := range []struct{ method, path string }{
			{http.MethodGet, "/kosync"},
			{http.MethodGet, "/kosync/"},
			{http.MethodGet, "/kosync/healthcheck"},
			{http.MethodGet, "/kosync/users/auth"},
			{http.MethodPut, "/kosync/syncs/progress"},
			{http.MethodPost, "/kosync/users/create"},
		} {
			response := doKOSyncRequest(env.handler, req.method, req.path, `{}`, nil)
			if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), `"spa"`) {
				t.Errorf("%s %s: status=%d body=%s, want bare 404", req.method, req.path, response.Code, response.Body.String())
			}
		}
	})

	t.Run("healthcheck and registration disabled without auth", func(t *testing.T) {
		t.Parallel()
		env := newKOSyncTestEnv(t, "required", true, nil)

		health := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/healthcheck", "", map[string]string{"Accept": "*/*"})
		if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"state":"OK"`) {
			t.Fatalf("healthcheck = %d %s", health.Code, health.Body.String())
		}

		create := doKOSyncRequest(env.handler, http.MethodPost, "/kosync/users/create", `{"username":"newuser","password":"0123456789abcdef0123456789abcdef"}`, nil)
		if create.Code != http.StatusPaymentRequired || decodeErrorCode(t, create) != 2005 {
			t.Fatalf("users/create = %d code=%d body=%s, want 402/2005", create.Code, decodeErrorCode(t, create), create.Body.String())
		}

		// Несуществующие маршруты под /kosync не попадают в SPA и не принимают PUT/POST.
		unknown := doKOSyncRequest(env.handler, http.MethodPost, "/kosync/syncs/progress", `{}`, nil)
		if unknown.Code != http.StatusNotFound {
			t.Errorf("POST /kosync/syncs/progress status = %d, want 404", unknown.Code)
		}
		deleteMe := doKOSyncRequest(env.handler, http.MethodDelete, "/kosync/users/me", "", kosyncAuthHeaders("a", "b"))
		if deleteMe.Code != http.StatusNotFound {
			t.Errorf("DELETE /users/me status = %d, want 404 (unimplemented optional endpoint)", deleteMe.Code)
		}

		// Без пути хвоста (/kosync и /kosync/) — 404 без редиректа.
		for _, path := range []string{"/kosync", "/kosync/"} {
			root := doKOSyncRequest(env.handler, http.MethodGet, path, "", nil)
			if root.Code != http.StatusNotFound {
				t.Errorf("GET %s status = %d, want 404", path, root.Code)
			}
		}
	})

	t.Run("auth modes: login user key, reject other secrets, open mode", func(t *testing.T) {
		t.Parallel()
		env := newKOSyncTestEnv(t, "required", true, nil)
		alice := createKOSyncUser(t, env, "alice", "account password", "device secret")
		ctx := context.Background()
		if _, err := env.users.CreateOPDSCredential(ctx, alice.ID, "OPDS", "opds secret pass"); err != nil {
			t.Fatalf("CreateOPDSCredential() error = %v", err)
		}

		authorized := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/users/auth", "", kosyncAuthHeaders("alice", "device secret"))
		if authorized.Code != http.StatusOK || !strings.Contains(authorized.Body.String(), `"authorized":"OK"`) {
			t.Fatalf("users/auth valid = %d %s", authorized.Code, authorized.Body.String())
		}

		// Base URL с завершающим слэшем у пользователя даёт двойной слэш —
		// сервер схлопывает его без 301-редиректа (важно для PUT).
		doubleSlash := doKOSyncRequest(env.handler, http.MethodPut, "/kosync//syncs/progress",
			`{"document":"ds123","progress":"4","percentage":0.2,"device":"K"}`, kosyncAuthHeaders("alice", "device secret"))
		if doubleSlash.Code != http.StatusOK {
			t.Errorf("PUT /kosync//syncs/progress = %d, want 200 без редиректа", doubleSlash.Code)
		}

		for name, hdrs := range map[string]map[string]string{
			"missing headers":  {},
			"wrong key":        kosyncAuthHeaders("alice", "wrong password"),
			"account password": {"x-auth-user": "alice", "x-auth-key": users.KOSyncKeyHex("account password")},
			"opds password":    {"x-auth-user": "alice", "x-auth-key": users.KOSyncKeyHex("opds secret pass")},
			"unknown user":     kosyncAuthHeaders("nobody", "device secret"),
			"colon username":   kosyncAuthHeaders("a:b", "device secret"),
		} {
			response := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/users/auth", "", hdrs)
			if response.Code != http.StatusUnauthorized || decodeErrorCode(t, response) != 2001 {
				t.Errorf("%s: status=%d code=%d, want 401/2001", name, response.Code, decodeErrorCode(t, response))
			}
		}

		// Basic Auth с открытым паролем устройства — допустимая толерантность.
		basicReq := httptest.NewRequest(http.MethodGet, "/kosync/users/auth", nil)
		basicReq.SetBasicAuth("alice", "device secret")
		basicRec := httptest.NewRecorder()
		env.handler.ServeHTTP(basicRec, basicReq)
		if basicRec.Code != http.StatusOK {
			t.Errorf("Basic Auth with device password status = %d, want 200", basicRec.Code)
		}

		// Open mode: любые или отсутствующие заголовки пишут под uuid.Nil.
		openEnv := newKOSyncTestEnv(t, "open", true, nil)
		put := doKOSyncRequest(openEnv.handler, http.MethodPut, "/kosync/syncs/progress",
			`{"document":"abc123","progress":"7","percentage":0.25,"device":"Any"}`, nil)
		if put.Code != http.StatusOK {
			t.Fatalf("open mode PUT status = %d body = %s", put.Code, put.Body.String())
		}
		if _, found, err := openEnv.reading.GetKOSyncProgress(ctx, uuid.Nil, "abc123"); err != nil || !found {
			t.Errorf("open mode row under uuid.Nil found=%v err=%v", found, err)
		}
	})
}

func TestKOSyncProtocolLifecycleAndErrors(t *testing.T) {
	t.Parallel()

	env := newKOSyncTestEnv(t, "required", true, nil)
	createKOSyncUser(t, env, "alice", "account password", "device secret")
	createKOSyncUser(t, env, "bob", "bob account pass", "bob device secret")
	aliceHdr := kosyncAuthHeaders("alice", "device secret")

	// 1. Неизвестный документ — 200 {} без percentage (K-GET-3).
	unknown := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/59d481d168cca6267322f150c5f6a2a3", "", aliceHdr)
	if unknown.Code != http.StatusOK {
		t.Fatalf("GET unknown status = %d, want 200", unknown.Code)
	}
	var emptyMap map[string]any
	if err := json.Unmarshal(unknown.Body.Bytes(), &emptyMap); err != nil || len(emptyMap) != 0 {
		t.Fatalf("GET unknown body = %q, want exact {} (err=%v)", unknown.Body.String(), err)
	}

	// 2. PUT → GET round-trip: xpointer строкой, timestamp в секундах, metadata игнорируется.
	doc := "59d481d168cca6267322f150c5f6a2a3"
	xpointer := `/body/DocFragment[11]/body/div/p[7]/text().123`
	putBody := `{"document":"` + doc + `","progress":"` + xpointer + `","percentage":0.4213,"device":"Kobo_clara","device_id":"1A2B3C4D5E6F","timestamp":111,"metadata":{"filename":"leaves.epub","title":"Leaves"}}`
	put := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress", putBody, aliceHdr)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT progress = %d body=%s", put.Code, put.Body.String())
	}
	var putResp map[string]any
	if err := json.Unmarshal(put.Body.Bytes(), &putResp); err != nil {
		t.Fatal(err)
	}
	if len(putResp) != 2 || putResp["document"] != doc {
		t.Errorf("PUT response = %v, want ровно {document, timestamp}", putResp)
	}
	tsFloat, ok := putResp["timestamp"].(float64)
	if !ok || tsFloat < 1_600_000_000 || tsFloat > 2_000_000_000 {
		t.Errorf("timestamp = %v, want unix seconds", putResp["timestamp"])
	}

	get := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/"+doc, "", aliceHdr)
	var got map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["progress"] != xpointer || got["percentage"] != 0.4213 || got["device"] != "Kobo_clara" || got["device_id"] != "1A2B3C4D5E6F" || got["timestamp"] != tsFloat {
		t.Errorf("GET round-trip = %v", got)
	}
	if _, leaked := got["metadata"]; leaked {
		t.Errorf("metadata must not be stored/echoed: %v", got)
	}

	// 3. POST с валидным телом, но без Content-Type (K-CT-2) — 200.
	noCTReq := httptest.NewRequest(http.MethodPut, "/kosync/syncs/progress", strings.NewReader(
		`{"document":"abc_123DEF","progress":"56","percentage":0,"device":"Kobo"}`))
	noCTReq.Header.Set("Accept", "application/vnd.koreader.v1+json")
	for k, v := range aliceHdr {
		noCTReq.Header.Set(k, v)
	}
	noCTRec := httptest.NewRecorder()
	env.handler.ServeHTTP(noCTRec, noCTReq)
	if noCTRec.Code != http.StatusOK {
		t.Fatalf("PUT without Content-Type = %d, want 200: %s", noCTRec.Code, noCTRec.Body.String())
	}
	// progress "56" остаётся JSON-строкой (K-FLD-3), device_id не добавляется (K-GET-2).
	get56 := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/abc_123DEF", "", aliceHdr)
	var map56 map[string]any
	_ = json.Unmarshal(get56.Body.Bytes(), &map56)
	if _, isString := map56["progress"].(string); !isString || map56["progress"] != "56" {
		t.Errorf(`progress = %#v, want string "56"`, map56["progress"])
	}
	if map56["percentage"] != float64(0) {
		t.Errorf("percentage 0 = %v", map56["percentage"])
	}
	if _, hasDeviceID := map56["device_id"]; hasDeviceID {
		t.Errorf("device_id present though never sent: %v", map56)
	}

	// 4. LWW: поздний PUT с меньшим процентом побеждает (K-PUT-5).
	lww := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"abc_123DEF","progress":"2","percentage":0.05,"device":"Kobo"}`, aliceHdr)
	if lww.Code != http.StatusOK {
		t.Fatalf("LWW second PUT status = %d", lww.Code)
	}
	getLWW := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/abc_123DEF", "", aliceHdr)
	_ = json.Unmarshal(getLWW.Body.Bytes(), &map56)
	if map56["progress"] != "2" || map56["percentage"] != 0.05 {
		t.Errorf("after LWW = %v, want progress=2 percentage=0.05", map56)
	}

	// 5. Таблица ошибок с точными HTTP-статусами и числовыми code.
	cases := []struct {
		name, method, path, body string
		httpStatus, code         int
	}{
		{"bad json", "PUT", "/kosync/syncs/progress", `{"document":`, 400, 103},
		{"trailing json", "PUT", "/kosync/syncs/progress", `{} {}`, 400, 103},
		{"array body", "PUT", "/kosync/syncs/progress", `[1,2]`, 400, 104},
		{"scalar body", "PUT", "/kosync/syncs/progress", `42`, 400, 104},
		{"missing document", "PUT", "/kosync/syncs/progress", `{"progress":"1","percentage":0.1,"device":"K"}`, 403, 2004},
		{"empty document", "PUT", "/kosync/syncs/progress", `{"document":"","progress":"1","percentage":0.1,"device":"K"}`, 403, 2004},
		{"colon document", "PUT", "/kosync/syncs/progress", `{"document":"a:b","progress":"1","percentage":0.1,"device":"K"}`, 403, 2004},
		{"hyphen document PUT", "PUT", "/kosync/syncs/progress", `{"document":"has-a-hyphen","progress":"1","percentage":0.1,"device":"K"}`, 403, 2007},
		{"dot document PUT", "PUT", "/kosync/syncs/progress", `{"document":"has.a.dot","progress":"1","percentage":0.1,"device":"K"}`, 403, 2007},
		{"hyphen document GET", "GET", "/kosync/syncs/progress/has-a-hyphen", ``, 403, 2004},
		{"missing percentage", "PUT", "/kosync/syncs/progress", `{"document":"abc","progress":"1","device":"K"}`, 403, 2003},
		{"non-numeric percentage", "PUT", "/kosync/syncs/progress", `{"document":"abc","progress":"1","percentage":"abc","device":"K"}`, 403, 2003},
		{"null percentage", "PUT", "/kosync/syncs/progress", `{"document":"abc","progress":"1","percentage":null,"device":"K"}`, 403, 2003},
		{"missing progress", "PUT", "/kosync/syncs/progress", `{"document":"abc","percentage":0.1,"device":"K"}`, 403, 2003},
		{"missing device", "PUT", "/kosync/syncs/progress", `{"document":"abc","progress":"1","percentage":0.1}`, 403, 2003},
		{"non-string progress", "PUT", "/kosync/syncs/progress", `{"document":"abc","progress":true,"percentage":0.1,"device":"K"}`, 403, 2003},
	}
	for _, tc := range cases {
		response := doKOSyncRequest(env.handler, tc.method, tc.path, tc.body, aliceHdr)
		if response.Code != tc.httpStatus || decodeErrorCode(t, response) != tc.code {
			t.Errorf("%s: status=%d body=%s, want %d code=%d", tc.name, response.Code, response.Body.String(), tc.httpStatus, tc.code)
		}
	}

	// 6. Изоляция пользователей (K-ISO-1): bob не видит и не перезаписывает документ alice.
	bobHdr := kosyncAuthHeaders("bob", "bob device secret")
	bobGet := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/"+doc, "", bobHdr)
	if bobGet.Code != http.StatusOK || strings.TrimSpace(bobGet.Body.String()) != "{}" {
		t.Errorf("bob sees alice's document: %d %s", bobGet.Code, bobGet.Body.String())
	}
	bobPut := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"`+doc+`","progress":"/body/other","percentage":0.9,"device":"Kindle"}`, bobHdr)
	if bobPut.Code != http.StatusOK {
		t.Fatalf("bob PUT own progress failed: %d", bobPut.Code)
	}
	aliceGetAfter := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/"+doc, "", aliceHdr)
	if !strings.Contains(aliceGetAfter.Body.String(), xpointer) {
		t.Errorf("bob overwrote alice's progress: %s", aliceGetAfter.Body.String())
	}
}

func TestKOSyncWebBridgeSyncJournalSSEAndAcceptance(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fileID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())
	comicFileID := uuid.Must(uuid.NewV7())
	comicPubID := uuid.Must(uuid.NewV7())
	digest := "59d481d168cca6267322f150c5f6a2a3"
	comicDigest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	filenameDigest := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	cat := &fakeKOSyncCatalog{
		byDigest: map[string]catalog.MediaFile{
			digest: {ID: fileID, PublicationID: pubID, Format: "epub", Hash: "xxh64:book"},
		},
		byFileID: map[uuid.UUID][]string{
			comicFileID: {comicDigest, filenameDigest},
		},
	}
	env := newKOSyncTestEnv(t, "required", true, cat)
	alice := createKOSyncUser(t, env, "alice", "account password", "device secret")
	aliceHdr := kosyncAuthHeaders("alice", "device secret")

	// Неизвестный каталогу digest: KOSync работает, reading_progress пуст.
	putUnknown := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"dddddddddddddddddddddddddddddddd","progress":"/body/p.1","percentage":0.1,"device":"K"}`, aliceHdr)
	if putUnknown.Code != http.StatusOK {
		t.Fatalf("PUT unknown doc status = %d", putUnknown.Code)
	}

	// KOReader → web: файл найден по partialMD5 — progress пишется в общий стор,
	// ставит автостатус done (0.985 >= 0.98), журналируется в sync_journal и будит SSE.
	putKnown := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"`+digest+`","progress":"/body/DocFragment[4]/body/p[10].2","percentage":0.985,"device":"Kindle Oasis","device_id":"KO-1"}`, aliceHdr)
	if putKnown.Code != http.StatusOK {
		t.Fatalf("PUT known doc status = %d body=%s", putKnown.Code, putKnown.Body.String())
	}

	progress, err := env.reading.GetProgress(ctx, alice.ID, fileID)
	if err != nil {
		t.Fatalf("GetProgress after KOSync PUT error = %v", err)
	}
	if progress.Fraction != 0.985 || progress.DeviceID != "kosync:KO-1" || progress.ContentHash != "xxh64:book" {
		t.Errorf("bridged Progress = %+v", progress)
	}
	var locator map[string]any
	_ = json.Unmarshal(progress.Locator, &locator)
	if locator["type"] != "fraction" || locator["source"] != "kosync" {
		t.Errorf("bridged locator = %v", locator)
	}

	status, err := env.reading.GetStatus(ctx, alice.ID, pubID)
	if err != nil || status.Status != reading.StatusDone {
		t.Errorf("auto status = %+v, err = %v; want done", status, err)
	}

	var journalCount int
	if err := env.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sync_journal WHERE user_id = ? AND entity_type = 'progress'`,
		sqlite.EncodeUUID(alice.ID)).Scan(&journalCount); err != nil {
		t.Fatalf("count sync_journal: %v", err)
	}
	if journalCount == 0 {
		t.Error("sync_journal has no progress entry after KOSync bridge")
	}
	if env.notifyHits.Load() == 0 {
		t.Error("SSE change notifier was not called for bridged progress")
	}

	// Web → KOSync: постраничный локатор уходит в нативную позицию KOSync
	// под partialMD5 и filename MD5 с 1-based номером страницы.
	if _, _, err := env.reading.PutProgress(ctx, alice.ID, reading.ProgressInput{
		FileID: comicFileID, PublicationID: comicPubID, Format: "cbz",
		Locator: json.RawMessage(`{"type":"page","page":4,"total":10}`), Fraction: 0.5, DeviceID: "browser-1",
	}); err != nil {
		t.Fatalf("web PutProgress page error = %v", err)
	}
	getFromKoreader := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/"+comicDigest, "", aliceHdr)
	var fromWeb map[string]any
	_ = json.Unmarshal(getFromKoreader.Body.Bytes(), &fromWeb)
	if fromWeb["progress"] != "5" || fromWeb["device"] != "Web" {
		t.Errorf("web→KOSync page progress = %v, want progress=\"5\" device=Web", fromWeb)
	}

	// А для CFI-книги веб не затирает сохранённый xpointer устройства.
	const cDigest = "cccccccccccccccccccccccccccccccc"
	origXPointer := "/body/DocFragment[2]/body/p[3].1"
	cfiPut := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"`+cDigest+`","progress":"`+origXPointer+`","percentage":0.1,"device":"Kindle"}`, aliceHdr)
	if cfiPut.Code != http.StatusOK {
		t.Fatalf("setup CFI digest PUT = %d", cfiPut.Code)
	}
	otherFileID := uuid.Must(uuid.NewV7())
	otherPubID := uuid.Must(uuid.NewV7())
	cat.byDigest[cDigest] = catalog.MediaFile{ID: otherFileID, PublicationID: otherPubID, Format: "epub"}
	cat.byFileID[otherFileID] = []string{cDigest}

	if _, _, err := env.reading.PutProgress(ctx, alice.ID, reading.ProgressInput{
		FileID: otherFileID, PublicationID: otherPubID, Format: "epub",
		Locator: json.RawMessage(`{"type":"cfi","cfi":"/6/4[ch1]!/4/2/1:0"}`), Fraction: 0.35, DeviceID: "browser-1",
	}); err != nil {
		t.Fatalf("web CFI PutProgress error = %v", err)
	}
	getAfterCFI := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/syncs/progress/"+cDigest, "", aliceHdr)
	var afterCFIMap map[string]any
	_ = json.Unmarshal(getAfterCFI.Body.Bytes(), &afterCFIMap)
	if afterCFIMap["progress"] != origXPointer || afterCFIMap["device"] != "Kindle" {
		t.Errorf("CFI web progress overwrote KOSync xpointer: %v (want progress=%s)", afterCFIMap, origXPointer)
	}

	// Возврат назад по книге с KOReader тоже принимается (не max(progress)).
	backPut := doKOSyncRequest(env.handler, http.MethodPut, "/kosync/syncs/progress",
		`{"document":"`+digest+`","progress":"/body/DocFragment[1]/p.2","percentage":0.12,"device":"Kindle Oasis"}`, aliceHdr)
	if backPut.Code != http.StatusOK {
		t.Fatalf("backward KOSync PUT status = %d", backPut.Code)
	}
	backProgress, err := env.reading.GetProgress(ctx, alice.ID, fileID)
	if err != nil || backProgress.Fraction != 0.12 {
		t.Errorf("backward progress = %+v, err=%v, want fraction 0.12", backProgress, err)
	}
}

func TestKOSyncRateLimitRevocationAndProfileEndpoints(t *testing.T) {
	t.Parallel()

	env := newKOSyncTestEnv(t, "required", true, nil)
	createKOSyncUser(t, env, "paul", "account password", "initial device pass")

	// Отзываемый пароль перестаёт работать сразу после отзыва через профиль.
	token := loginAndGetToken(t, env.handler, "paul", "account password")
	createRec := httptest.NewRecorder()
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/profile/kosync-credentials",
		strings.NewReader(`{"name":"Kindle Paperwhite","password":"kosync kindle pass"}`))
	createReq.Header.Set("Authorization", "Bearer "+token)
	env.handler.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated || strings.Contains(createRec.Body.String(), "kosync kindle pass") {
		t.Fatalf("profile create KOSync credential = %d body=%s", createRec.Code, createRec.Body.String())
	}
	var credential users.KOSyncCredential
	if err := json.Unmarshal(createRec.Body.Bytes(), &credential); err != nil {
		t.Fatal(err)
	}

	methodsRec := doKOSyncRequest(env.handler, http.MethodGet, "/api/v1/auth/methods", "", nil)
	if !strings.Contains(methodsRec.Body.String(), `"kosync":true`) {
		t.Errorf("auth methods missing kosync:true: %s", methodsRec.Body.String())
	}

	listRec := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/profile/kosync-credentials", nil)
	listReq.Header.Set("Authorization", "Bearer "+token)
	env.handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "Kindle Paperwhite") {
		t.Errorf("profile list KOSync credentials = %d body=%s", listRec.Code, listRec.Body.String())
	}

	// Валидируем новый пароль на /users/auth, затем отзываем.
	keyHeaders := kosyncAuthHeaders("paul", "kosync kindle pass")
	if resp := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/users/auth", "", keyHeaders); resp.Code != http.StatusOK {
		t.Fatalf("new credential auth status = %d, want 200", resp.Code)
	}
	delRec := httptest.NewRecorder()
	delReq := httptest.NewRequest(http.MethodPost, "/api/v1/profile/kosync-credentials/delete",
		strings.NewReader(`{"credentialId":"`+credential.ID.String()+`"}`))
	delReq.Header.Set("Authorization", "Bearer "+token)
	env.handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("revoke credential status = %d", delRec.Code)
	}
	if resp := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/users/auth", "", keyHeaders); resp.Code != http.StatusUnauthorized {
		t.Errorf("revoked KOSync credential auth status = %d, want 401", resp.Code)
	}

	// Перебор неверного ключа упирается в rate limit (не более 5 попыток в минуту).
	// Берём отдельный логин ключа лимитера (IP|login), чтобы не пересекаться
	// с проверкой отзыва выше.
	for attempt := 1; attempt <= 6; attempt++ {
		resp := doKOSyncRequest(env.handler, http.MethodGet, "/kosync/users/auth", "",
			kosyncAuthHeaders("ratelimit-probe", "wrong password guess"))
		if attempt < 6 && resp.Code == http.StatusTooManyRequests {
			t.Fatalf("rate limit triggered too early at attempt %d", attempt)
		}
		if attempt == 6 && resp.Code != http.StatusTooManyRequests {
			t.Errorf("6th failed attempt status = %d, want 429", resp.Code)
		}
	}
}
