package readingsqlite

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// newTestStore создаёт стор поверх свежей мигрированной users.sqlite.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "users.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	return NewStore(database)
}

// testProgress собирает позицию с дефолтным локатором.
func testProgress(fileID, publicationID uuid.UUID, fraction float64, updatedAt time.Time, deviceID string) reading.Progress {
	return reading.Progress{
		FileID:        fileID,
		PublicationID: publicationID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2!/4"}`),
		Fraction:      fraction,
		UpdatedAt:     updatedAt,
		DeviceID:      deviceID,
	}
}

func TestSaveProgressLWWSemantics(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	gap := 30 * time.Minute

	// Первая запись принимается.
	result, err := store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, 0.5, base, "device-a"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress() error = %v", err)
	}
	if !result.Applied || result.Progress.Version != 1 {
		t.Fatalf("first save = applied %v version %d, want true/1", result.Applied, result.Progress.Version)
	}

	// Более свежая запись применяется и инкрементирует version; возврат
	// назад по книге (fraction меньше) легален — max(fraction) не используется.
	result, err = store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, 0.2, base.Add(time.Minute), "device-a"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress(back) error = %v", err)
	}
	if !result.Applied || result.Progress.Fraction != 0.2 || result.Progress.Version != 2 {
		t.Fatalf("back save = applied %v fraction %v version %d, want true/0.2/2",
			result.Applied, result.Progress.Fraction, result.Progress.Version)
	}

	// Устаревшая запись (updated_at старше сохранённого) отклоняется,
	// ответ — эффективная серверная позиция.
	result, err = store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, 0.9, base, "device-b"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress(stale) error = %v", err)
	}
	if result.Applied {
		t.Fatal("stale save applied, want rejected")
	}
	if result.Progress.Fraction != 0.2 || result.Progress.Version != 2 {
		t.Fatalf("stale save effective = fraction %v version %d, want 0.2/2",
			result.Progress.Fraction, result.Progress.Version)
	}

	// Tie по времени: выигрывает больший device_id (детерминированный порядок).
	result, err = store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, 0.7, base.Add(time.Minute), "device-b"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress(tie) error = %v", err)
	}
	if !result.Applied || result.Progress.Fraction != 0.7 {
		t.Fatalf("tie save = applied %v fraction %v, want true/0.7", result.Applied, result.Progress.Fraction)
	}
}

func TestSaveProgressCoalescesEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	gap := 30 * time.Minute

	save := func(fraction float64, at time.Time, deviceID string) {
		t.Helper()
		if _, err := store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, fraction, at, deviceID), gap, at); err != nil {
			t.Fatalf("SaveProgress() error = %v", err)
		}
	}
	save(0.1, base, "device-a")
	// Внутри окна — та же сессия.
	save(0.2, base.Add(10*time.Minute), "device-a")
	// За пределами окна — новая сессия.
	save(0.3, base.Add(2*time.Hour), "device-a")
	// Другое устройство — своя сессия, даже внутри окна.
	save(0.4, base.Add(2*time.Hour+time.Minute), "device-b")

	page, err := store.ListEvents(ctx, userID, reading.PageRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("events = %d, want 3 sessions", len(page.Items))
	}
	if page.Total != 3 {
		t.Fatalf("events total = %d, want 3", page.Total)
	}
	// Свежие первыми: сессия device-b, затем вторая device-a, затем первая.
	if page.Items[0].DeviceID != "device-b" {
		t.Fatalf("first event device = %q, want device-b", page.Items[0].DeviceID)
	}
	second := page.Items[1]
	if second.DeviceID != "device-a" || second.StartFraction != 0.3 || second.EndFraction != 0.3 {
		t.Fatalf("second event = %+v, want device-a session 0.3..0.3", second)
	}
	first := page.Items[2]
	if first.StartFraction != 0.1 || first.EndFraction != 0.2 {
		t.Fatalf("first session fractions = %v..%v, want 0.1..0.2", first.StartFraction, first.EndFraction)
	}
	if !first.StartedAt.Equal(base) || !first.UpdatedAt.Equal(base.Add(10*time.Minute)) {
		t.Fatalf("first session time = %v..%v", first.StartedAt, first.UpdatedAt)
	}
}

func TestReadMarkLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	gap := 30 * time.Minute

	assertMark := func(want bool, step string) {
		t.Helper()
		readSet, err := store.ReadSet(ctx, userID)
		if err != nil {
			t.Fatalf("ReadSet() error = %v", err)
		}
		_, marked := readSet[publicationID]
		if marked != want {
			t.Fatalf("%s: read mark = %v, want %v", step, marked, want)
		}
	}

	// Обычный прогресс отметки не создаёт.
	result, err := store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, 0.5, base, "d"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress() error = %v", err)
	}
	if result.MarkChanged {
		t.Fatal("MarkChanged = true for 0.5 progress, want false")
	}
	assertMark(false, "0.5 progress")

	// Пересечение порога fraction создаёт отметку.
	result, err = store.SaveProgress(ctx, userID,
		testProgress(fileID, publicationID, reading.ReadDoneFraction, base.Add(time.Minute), "d"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress(done fraction) error = %v", err)
	}
	if !result.MarkChanged {
		t.Fatal("MarkChanged = false on threshold crossing, want true")
	}
	assertMark(true, "fraction >= threshold")

	// Возврат назад по свежей записи снимает отметку (fraction-проекция).
	result, err = store.SaveProgress(ctx, userID,
		testProgress(fileID, publicationID, 0.3, base.Add(2*time.Minute), "d"), gap, base)
	if err != nil {
		t.Fatalf("SaveProgress(back) error = %v", err)
	}
	if !result.MarkChanged {
		t.Fatal("MarkChanged = false on backward move, want true")
	}
	assertMark(false, "backward move")

	// Статус done создаёт отметку независимо от прогресса.
	change, err := store.SetStatus(ctx, userID, reading.StatusRecord{
		PublicationID: publicationID,
		Status:        reading.StatusDone,
		UpdatedAt:     base.Add(3 * time.Minute),
	})
	if err != nil {
		t.Fatalf("SetStatus(done) error = %v", err)
	}
	if !change.MarkChanged {
		t.Fatal("MarkChanged = false on done status, want true")
	}
	assertMark(true, "done status")

	// Смена статуса на reading при fraction ниже порога снимает отметку.
	change, err = store.SetStatus(ctx, userID, reading.StatusRecord{
		PublicationID: publicationID,
		Status:        reading.StatusReading,
		UpdatedAt:     base.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatalf("SetStatus(reading) error = %v", err)
	}
	if !change.MarkChanged {
		t.Fatal("MarkChanged = false on done->reading, want true")
	}
	assertMark(false, "reading status")

	// Статус none удаляет запись статуса.
	if _, err := store.SetStatus(ctx, userID, reading.StatusRecord{
		PublicationID: publicationID,
		Status:        reading.StatusNone,
		UpdatedAt:     base.Add(5 * time.Minute),
	}); err != nil {
		t.Fatalf("SetStatus(none) error = %v", err)
	}
	if _, err := store.GetStatus(ctx, userID, publicationID); !errors.Is(err, reading.ErrStatusNotFound) {
		t.Fatalf("GetStatus() error = %v, want ErrStatusNotFound", err)
	}
}

func TestDeleteProgressRecomputesMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC()

	if _, err := store.SaveProgress(ctx, userID,
		testProgress(fileID, publicationID, 0.99, base, "d"), 30*time.Minute, base); err != nil {
		t.Fatalf("SaveProgress() error = %v", err)
	}

	change, err := store.DeleteProgress(ctx, userID, fileID)
	if err != nil {
		t.Fatalf("DeleteProgress() error = %v", err)
	}
	if !change.MarkChanged || change.PublicationID != publicationID {
		t.Fatalf("delete change = %+v, want mark removed for publication", change)
	}
	if _, err := store.GetProgress(ctx, userID, fileID); !errors.Is(err, reading.ErrProgressNotFound) {
		t.Fatalf("GetProgress() error = %v, want ErrProgressNotFound", err)
	}
	readSet, err := store.ReadSet(ctx, userID)
	if err != nil {
		t.Fatalf("ReadSet() error = %v", err)
	}
	if len(readSet) != 0 {
		t.Fatalf("read set = %v, want empty", readSet)
	}
}

func TestProgressIsolationBetweenUsers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Nil // open mode: синтетический пользователь
	fileID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC()

	if _, err := store.SaveProgress(ctx, userA, testProgress(fileID, publicationID, 0.5, base, "d"), 30*time.Minute, base); err != nil {
		t.Fatalf("SaveProgress(A) error = %v", err)
	}
	if _, err := store.GetProgress(ctx, userB, fileID); !errors.Is(err, reading.ErrProgressNotFound) {
		t.Fatalf("GetProgress(B) error = %v, want ErrProgressNotFound", err)
	}
	// Nil UUID — валидный владелец прогресса (open mode).
	if _, err := store.SaveProgress(ctx, userB, testProgress(fileID, publicationID, 0.7, base, "d"), 30*time.Minute, base); err != nil {
		t.Fatalf("SaveProgress(open mode) error = %v", err)
	}
	progress, err := store.GetProgress(ctx, userB, fileID)
	if err != nil || progress.Fraction != 0.7 {
		t.Fatalf("GetProgress(open mode) = %v, %v; want fraction 0.7", progress, err)
	}
}

func TestListContinueGroupsByPublication(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	publicationA := uuid.Must(uuid.NewV7())
	publicationB := uuid.Must(uuid.NewV7())
	fileA1 := uuid.Must(uuid.NewV7())
	fileA2 := uuid.Must(uuid.NewV7())
	fileB := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	gap := 30 * time.Minute

	save := func(fileID, publicationID uuid.UUID, fraction float64, at time.Time) {
		t.Helper()
		if _, err := store.SaveProgress(ctx, userID, testProgress(fileID, publicationID, fraction, at, "d"), gap, at); err != nil {
			t.Fatalf("SaveProgress() error = %v", err)
		}
	}
	save(fileA1, publicationA, 0.1, base)
	save(fileB, publicationB, 0.5, base.Add(time.Minute))
	// Более свежая позиция второго файла публикации A: в «Продолжить чтение»
	// публикация A должна быть одним элементом с этой позицией.
	save(fileA2, publicationA, 0.9, base.Add(2*time.Minute))

	page, err := store.ListContinue(ctx, userID, reading.PageRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListContinue() error = %v", err)
	}
	if len(page.Items) != 2 || page.Total != 2 {
		t.Fatalf("continue = %d items total %d, want 2/2", len(page.Items), page.Total)
	}
	if page.Items[0].PublicationID != publicationA || page.Items[0].FileID != fileA2 || page.Items[0].Fraction != 0.9 {
		t.Fatalf("first continue item = %+v, want publication A file A2 0.9", page.Items[0])
	}
	if page.Items[1].PublicationID != publicationB {
		t.Fatalf("second continue item = %+v, want publication B", page.Items[1])
	}

	// Keyset-cursor: вторая страница по одному элементу.
	first, err := store.ListContinue(ctx, userID, reading.PageRequest{PageSize: 1, Cursor: ""})
	if err != nil {
		t.Fatalf("ListContinue(cursor page 1) error = %v", err)
	}
	if len(first.Items) != 1 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("cursor page 1 = %d items hasMore %v cursor %q", len(first.Items), first.HasMore, first.NextCursor)
	}
	second, err := store.ListContinue(ctx, userID, reading.PageRequest{PageSize: 1, Cursor: first.NextCursor})
	if err != nil {
		t.Fatalf("ListContinue(cursor page 2) error = %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].PublicationID != publicationB || second.HasMore {
		t.Fatalf("cursor page 2 = %+v hasMore %v, want publication B and no more", second.Items, second.HasMore)
	}
}

func TestListStatusesShelf(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	publications := []uuid.UUID{uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())}
	for index, publicationID := range publications {
		if _, err := store.SetStatus(ctx, userID, reading.StatusRecord{
			PublicationID: publicationID,
			Status:        reading.StatusWant,
			UpdatedAt:     base.Add(time.Duration(index) * time.Minute),
		}); err != nil {
			t.Fatalf("SetStatus() error = %v", err)
		}
	}
	if _, err := store.SetStatus(ctx, userID, reading.StatusRecord{
		PublicationID: uuid.Must(uuid.NewV7()),
		Status:        reading.StatusDone,
		UpdatedAt:     base,
	}); err != nil {
		t.Fatalf("SetStatus(done) error = %v", err)
	}

	page, err := store.ListStatuses(ctx, userID, reading.StatusWant, reading.PageRequest{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("ListStatuses() error = %v", err)
	}
	if len(page.Items) != 2 || page.Total != 3 || !page.HasMore {
		t.Fatalf("shelf page = %d items total %d hasMore %v, want 2/3/true", len(page.Items), page.Total, page.HasMore)
	}
	// Свежие первыми.
	if page.Items[0].PublicationID != publications[2] {
		t.Fatalf("first shelf item = %s, want %s", page.Items[0].PublicationID, publications[2])
	}

	// Cursor-режим: продолжение без дубликатов и пропусков.
	cursorPage, err := store.ListStatuses(ctx, userID, reading.StatusWant, reading.PageRequest{PageSize: 2, Cursor: page.NextCursor})
	if err != nil {
		t.Fatalf("ListStatuses(cursor) error = %v", err)
	}
	if len(cursorPage.Items) != 1 || cursorPage.Items[0].PublicationID != publications[0] {
		t.Fatalf("cursor shelf = %+v, want single oldest item", cursorPage.Items)
	}
	if cursorPage.HasMore {
		t.Fatal("cursor shelf hasMore = true, want false")
	}
}

func TestReadUsersByPublications(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	otherID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC()

	for _, userID := range []uuid.UUID{userA, userB} {
		if _, err := store.SetStatus(ctx, userID, reading.StatusRecord{
			PublicationID: publicationID,
			Status:        reading.StatusDone,
			UpdatedAt:     base,
		}); err != nil {
			t.Fatalf("SetStatus() error = %v", err)
		}
	}

	readers, err := store.ReadUsersByPublications(ctx, []uuid.UUID{publicationID, otherID})
	if err != nil {
		t.Fatalf("ReadUsersByPublications() error = %v", err)
	}
	if len(readers[publicationID]) != 2 {
		t.Fatalf("readers = %v, want 2 users", readers[publicationID])
	}
	if _, ok := readers[otherID]; ok {
		t.Fatalf("readers for unread publication = %v, want none", readers[otherID])
	}
}

func TestKeysetCursorRejectsGarbage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	if _, err := store.ListContinue(ctx, uuid.Must(uuid.NewV7()), reading.PageRequest{
		PageSize: 10, Cursor: "not-a-cursor",
	}); err == nil {
		t.Fatal("ListContinue(garbage cursor) error = nil, want validation error")
	}
	if _, err := store.ListEvents(ctx, uuid.Must(uuid.NewV7()), reading.PageRequest{
		PageSize: 10, Cursor: "not-a-uuid",
	}); err == nil {
		t.Fatal("ListEvents(garbage cursor) error = nil, want validation error")
	}
}
