package kosync_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/kosync"
	"bookcatalog/internal/reading"
)

type fakeDigestCatalog struct {
	byDigest map[string]catalog.MediaFile
	digests  map[uuid.UUID][]string
}

func (c fakeDigestCatalog) FindMediaFileByDigest(_ context.Context, digest string) (catalog.MediaFile, uuid.UUID, error) {
	file, ok := c.byDigest[digest]
	if !ok {
		return catalog.MediaFile{}, uuid.Nil, catalog.ErrMediaFileNotFound
	}
	return file, uuid.Must(uuid.NewV7()), nil
}

func (c fakeDigestCatalog) MediaFileDigestValues(_ context.Context, fileID uuid.UUID) ([]string, error) {
	d, ok := c.digests[fileID]
	if !ok {
		return nil, catalog.ErrMediaFileNotFound
	}
	return d, nil
}

func (c fakeDigestCatalog) RecordMediaFileDigests(_ context.Context, _ uuid.UUID, _ []catalog.MediaFileDigestItem) error {
	return nil
}

type fakeReadingBridge struct {
	saved      []reading.KOSyncProgress
	putInputs  []reading.ProgressInput
	putErr     error
	nextResult reading.Progress
}

func (r *fakeReadingBridge) SaveKOSyncProgress(_ context.Context, _ uuid.UUID, entry reading.KOSyncProgress) (reading.KOSyncProgress, error) {
	entry.Timestamp = 1790000000
	r.saved = append(r.saved, entry)
	return entry, nil
}

func (r *fakeReadingBridge) PutProgress(_ context.Context, _ uuid.UUID, input reading.ProgressInput) (reading.Progress, bool, error) {
	if r.putErr != nil {
		return reading.Progress{}, false, r.putErr
	}
	r.putInputs = append(r.putInputs, input)
	return r.nextResult, true, nil
}

func TestBridgePushFromKOSyncBridgesKnownFileAndSkipsUnknown(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())
	file := catalog.MediaFile{ID: fileID, PublicationID: pubID, Format: "epub", Hash: "xxh64:abc"}

	cat := fakeDigestCatalog{byDigest: map[string]catalog.MediaFile{"digest1": file}}
	readingFake := &fakeReadingBridge{}
	bridge := kosync.NewBridge(cat, readingFake, nil)

	// Известный файл: нативная позиция сохранена + PutProgress с долей.
	stored, err := bridge.PushFromKOSync(ctx, userID, kosync.PushInput{
		Document: "digest1", Progress: "/body/DocFragment[3]/body/p[2].45",
		Percentage: 0.42, Device: "Kindle", DeviceID: "DEV123",
	})
	if err != nil {
		t.Fatalf("PushFromKOSync() error = %v", err)
	}
	if stored.Timestamp != 1790000000 || len(readingFake.saved) != 1 {
		t.Fatalf("native progress not saved: %+v", readingFake.saved)
	}
	if len(readingFake.putInputs) != 1 {
		t.Fatalf("PutProgress calls = %d, want 1", len(readingFake.putInputs))
	}
	input := readingFake.putInputs[0]
	if input.FileID != fileID || input.PublicationID != pubID || input.Fraction != 0.42 || input.ContentHash != "xxh64:abc" {
		t.Errorf("PutProgress input = %+v", input)
	}
	if input.DeviceID != "kosync:DEV123" {
		t.Errorf("DeviceID = %q, want kosync:DEV123", input.DeviceID)
	}
	var locator map[string]any
	if err := json.Unmarshal(input.Locator, &locator); err != nil {
		t.Fatalf("locator JSON: %v", err)
	}
	if locator["type"] != "fraction" || locator["fraction"] != 0.42 || locator["source"] != "kosync" {
		t.Errorf("locator = %v", locator)
	}

	// Неизвестный документ: нативный прогресс сохраняется, веб не дёргается,
	// ошибки нет (синхронизация между KOReader работает и без каталога).
	before := len(readingFake.putInputs)
	if _, err := bridge.PushFromKOSync(ctx, userID, kosync.PushInput{
		Document: "unknown", Progress: "12", Percentage: 0.2, Device: "Kindle",
	}); err != nil {
		t.Fatalf("unknown doc PushFromKOSync error = %v", err)
	}
	if len(readingFake.putInputs) != before {
		t.Fatal("PutProgress called for unknown document")
	}

	// Сбой PutProgress не валит KOSync PUT.
	readingFake.putErr = errors.New("db busy")
	if _, err := bridge.PushFromKOSync(ctx, userID, kosync.PushInput{
		Document: "digest1", Progress: "/body/p.1", Percentage: 0.5, Device: "Kindle",
	}); err != nil {
		t.Fatalf("bridge PutProgress failure leaked to KOSync response: %v", err)
	}
}

func TestBridgeHandleWebProgressOnlyPages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())

	cat := fakeDigestCatalog{
		digests: map[uuid.UUID][]string{fileID: {"aa11", "bb22", "cc33"}},
	}
	readingFake := &fakeReadingBridge{}
	bridge := kosync.NewBridge(cat, readingFake, nil)

	// CFI локатор — не трогаем xpointer в KOSync.
	bridge.HandleWebProgress(ctx, userID, reading.Progress{
		FileID: fileID, Fraction: 0.3, Locator: json.RawMessage(`{"type":"cfi","cfi":"/6/4[ch1]!/4/2/1:0"}`),
	})
	if len(readingFake.saved) != 0 {
		t.Fatalf("CFI web progress written to KOSync: %+v", readingFake.saved)
	}

	// Постраничный локатор (page 0-based 4) → строка "5" (1-based) под все дайджесты файла.
	bridge.HandleWebProgress(ctx, userID, reading.Progress{
		FileID: fileID, Fraction: 0.5, DeviceID: "webdev", Locator: json.RawMessage(`{"type":"page","page":4,"total":10}`),
	})
	if len(readingFake.saved) != 3 {
		t.Fatalf("saved = %d entries, want 3 digests", len(readingFake.saved))
	}
	seen := map[string]bool{}
	for _, entry := range readingFake.saved {
		seen[entry.Document] = true
		if entry.Progress != "5" || entry.Percentage != 0.5 || entry.Device != "Web" || entry.DeviceID != "web:webdev" {
			t.Errorf("entry = %+v", entry)
		}
	}
	if !seen["aa11"] || !seen["bb22"] || !seen["cc33"] {
		t.Errorf("digests covered = %v", seen)
	}
}
