package readingsqlite

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
)

func TestEffectiveStatusSets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)
	userID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Truncate(time.Millisecond)
	gap := 30 * time.Minute

	wantPub := uuid.Must(uuid.NewV7())
	readingPub := uuid.Must(uuid.NewV7())
	donePub := uuid.Must(uuid.NewV7())
	progressOnlyPub := uuid.Must(uuid.NewV7())

	for _, record := range []reading.StatusRecord{
		{PublicationID: wantPub, Status: reading.StatusWant, UpdatedAt: base, DeviceID: "d"},
		{PublicationID: donePub, Status: reading.StatusDone, UpdatedAt: base, DeviceID: "d"},
	} {
		if _, err := store.SetStatus(ctx, userID, record); err != nil {
			t.Fatalf("SetStatus() error = %v", err)
		}
	}
	// Статус reading, дочитанный до порога, становится done (read_marks).
	if _, err := store.SaveProgress(ctx, userID, testProgress(uuid.Must(uuid.NewV7()), readingPub, 0.3, base, "d"), gap, base); err != nil {
		t.Fatalf("SaveProgress(reading) error = %v", err)
	}
	if _, err := store.SaveProgress(ctx, userID, testProgress(uuid.Must(uuid.NewV7()), donePub, 0.99, base, "d"), gap, base); err != nil {
		t.Fatalf("SaveProgress(done) error = %v", err)
	}
	// Прогресс без статуса считается reading.
	fileID := uuid.Must(uuid.NewV7())
	if _, err := store.SaveProgress(ctx, userID, testProgress(fileID, progressOnlyPub, 0.1, base, "d"), gap, base); err != nil {
		t.Fatalf("SaveProgress(progress-only) error = %v", err)
	}
	// Удаляем автостатус, оставляя прогресс.
	if _, err := store.SetStatus(ctx, userID, reading.StatusRecord{
		PublicationID: progressOnlyPub,
		Status:        reading.StatusNone,
		UpdatedAt:     base.Add(time.Minute),
		DeviceID:      "d",
	}); err != nil {
		t.Fatalf("SetStatus(none) error = %v", err)
	}

	want, readingSet, done, err := store.ReadStatusSets(ctx, userID)
	if err != nil {
		t.Fatalf("ReadStatusSets() error = %v", err)
	}
	if _, ok := want[wantPub]; !ok || len(want) != 1 {
		t.Fatalf("want set = %v, want only %s", want, wantPub)
	}
	if _, ok := readingSet[readingPub]; !ok {
		t.Fatalf("reading set missing %s: %v", readingPub, readingSet)
	}
	if _, ok := readingSet[progressOnlyPub]; !ok {
		t.Fatalf("reading set missing progress-only %s: %v", progressOnlyPub, readingSet)
	}
	if _, ok := done[donePub]; !ok || len(done) != 1 {
		t.Fatalf("done set = %v, want only %s", done, donePub)
	}

	users, err := store.ReadStatusUsersByPublications(ctx, []uuid.UUID{wantPub, donePub, progressOnlyPub})
	if err != nil {
		t.Fatalf("ReadStatusUsersByPublications() error = %v", err)
	}
	if len(users[wantPub].Want) != 1 || len(users[wantPub].Done) != 0 {
		t.Fatalf("wantPub users = %+v", users[wantPub])
	}
	if len(users[donePub].Done) != 1 || len(users[donePub].Reading) != 0 {
		t.Fatalf("donePub users = %+v", users[donePub])
	}
	if len(users[progressOnlyPub].Reading) != 1 {
		t.Fatalf("progressOnlyPub users = %+v", users[progressOnlyPub])
	}
}
