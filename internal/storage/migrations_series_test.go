package storage

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"

	"bookcatalog/internal/storage/sqlite"
)

// TestUsersMigration00011SeriesStatusesAndShelfItems проверяет переход с
// версии 10 на 11: пересборка shelf_items и sync_journal сохраняет данные и
// монотонность seq, а также CHECK XOR и частичные уникальные индексы.
func TestUsersMigration00011SeriesStatusesAndShelfItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	database, err := sqlite.Open(filepath.Join(t.TempDir(), "users.sqlite"), 1)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()

	usersMigrations, err := fs.Sub(migrations, "migrations/users")
	if err != nil {
		t.Fatalf("fs.Sub() error = %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, database.Writer(), usersMigrations)
	if err != nil {
		t.Fatalf("goose.NewProvider() error = %v", err)
	}
	if _, err := provider.UpTo(ctx, 10); err != nil {
		t.Fatalf("UpTo(10) error = %v", err)
	}

	userID := uuid.Must(uuid.NewV7())
	shelfID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())
	itemID := uuid.Must(uuid.NewV7())
	shelfID2 := uuid.Must(uuid.NewV7())
	itemID2 := uuid.Must(uuid.NewV7())

	legacyItem, _ := json.Marshal(map[string]string{"publicationId": pubID.String()})
	for i := 0; i < 3; i++ {
		if _, err := database.Writer().ExecContext(ctx, `
			INSERT INTO sync_journal (user_id, entity_type, entity_id, operation, payload, created_at)
			VALUES (?, 'status', ?, 'upsert', ?, ?)
		`, userID[:], pubID[:], string(legacyItem), 1000+i); err != nil {
			t.Fatalf("insert legacy journal row %d: %v", i, err)
		}
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelves (id, user_id, name, created_at, updated_at) VALUES (?, ?, 'S1', 1, 1)
	`, shelfID[:], userID[:]); err != nil {
		t.Fatalf("insert legacy shelf: %v", err)
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, position, added_at, version, updated_at)
		VALUES (?, ?, ?, ?, 'a', 1, 1, 1)
	`, itemID[:], userID[:], shelfID[:], pubID[:]); err != nil {
		t.Fatalf("insert legacy shelf item: %v", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() to 11 error = %v", err)
	}

	// Старая строка элемента полки сохранена и является публикационной.
	var gotPub, gotSeries []byte
	if err := database.Reader().QueryRowContext(ctx, `
		SELECT publication_id, series_id FROM shelf_items WHERE id = ?
	`, itemID[:]).Scan(&gotPub, &gotSeries); err != nil {
		t.Fatalf("select migrated shelf item: %v", err)
	}
	if string(gotPub) != string(pubID[:]) || gotSeries != nil {
		t.Fatalf("migrated item = (%x, %x), want (%x, nil)", gotPub, gotSeries, pubID[:])
	}

	// Все прежние записи журнала сохранены с теми же seq.
	var oldCount, maxBefore int64
	if err := database.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM sync_journal WHERE seq <= 3
	`).Scan(&oldCount, &maxBefore); err != nil || oldCount != 3 || maxBefore != 3 {
		t.Fatalf("legacy journal rows = (%d, %d, err=%v), want (3, 3)", oldCount, maxBefore, err)
	}

	// Новые записи seriesStatus принимаются и получают seq строго выше прежнего max.
	seriesID := uuid.Must(uuid.NewV7())
	seriesItemID := uuid.Must(uuid.NewV7())
	nullTargetID := uuid.New()
	bothTargetID := uuid.New()
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO series_reading_status (user_id, series_id, status, updated_at, device_id, hlc)
		VALUES (?, ?, 'want', 100, 'dev', 'hlc-1')
	`, userID[:], seriesID[:]); err != nil {
		t.Fatalf("insert series status: %v", err)
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO sync_journal (user_id, entity_type, entity_id, operation, payload, created_at)
		VALUES (?, 'seriesStatus', ?, 'upsert', '{"seriesId":"x"}', 200)
	`, userID[:], seriesID[:]); err != nil {
		t.Fatalf("insert seriesStatus journal: %v", err)
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, series_id, position, added_at, version, updated_at)
		VALUES (?, ?, ?, NULL, ?, 'b', 1, 1, 1)
	`, seriesItemID[:], userID[:], shelfID[:], seriesID[:]); err != nil {
		t.Fatalf("insert series shelf item: %v", err)
	}
	var newSeq int64
	if err := database.Reader().QueryRowContext(ctx, `
		SELECT seq FROM sync_journal WHERE entity_type = 'seriesStatus'
	`).Scan(&newSeq); err != nil {
		t.Fatalf("query new seriesStatus seq: %v", err)
	}
	if newSeq <= maxBefore {
		t.Fatalf("new journal seq = %d, want > %d (AUTOINCREMENT откатился после пересборки)", newSeq, maxBefore)
	}

	// XOR CHECK: одновременно оба NULL или оба заданы — ошибка.
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, series_id, added_at, updated_at)
		VALUES (?, ?, ?, NULL, NULL, 1, 1)
	`, nullTargetID[:], userID[:], shelfID[:]); err == nil {
		t.Fatal("both NULL publication_id/series_id must be rejected by CHECK")
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, series_id, added_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 1, 1)
	`, bothTargetID[:], userID[:], shelfID[:], pubID[:], seriesID[:]); err == nil {
		t.Fatal("both non-NULL publication_id/series_id must be rejected by CHECK")
	}

	// Частичный уникальный индекс: та же серия в той же полке с другим id запрещена,
	// но разрешена на другой полке.
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, series_id, added_at, updated_at)
		VALUES (?, ?, ?, NULL, ?, 1, 1)
	`, itemID2[:], userID[:], shelfID[:], seriesID[:]); err == nil {
		t.Fatal("duplicate series item in same shelf must violate partial unique index")
	}
	otherShelf := uuid.Must(uuid.NewV7())
	otherItem := uuid.Must(uuid.NewV7())
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO shelf_items (id, user_id, shelf_id, publication_id, series_id, added_at, updated_at)
		VALUES (?, ?, ?, NULL, ?, 1, 1)
	`, otherItem[:], userID[:], otherShelf[:], seriesID[:]); err != nil {
		t.Fatalf("same series on another shelf must be allowed: %v", err)
	}
	_ = shelfID2

	// Откат на версию 10 удаляет series-only строки и таблицу статусов серий,
	// сохраняя элементы-публикации.
	if _, err := provider.DownTo(ctx, 10); err != nil {
		t.Fatalf("DownTo(10) error = %v", err)
	}
	if err := database.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM shelf_items WHERE publication_id IS NOT NULL
	`).Scan(&oldCount); err != nil || oldCount != 1 {
		t.Fatalf("shelf items after DownTo(10) = %d (err=%v), want 1", oldCount, err)
	}
}
