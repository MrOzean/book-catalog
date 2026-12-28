package catalogsqlite

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestMediaFileServedDigestsLookupAndInvalidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, library := setupEnrichStore(t)

	files, err := store.ListPlainEnrichFiles(ctx, library.ID, uuid.Nil, 10)
	if err != nil || len(files) != 2 {
		t.Fatalf("ListPlainEnrichFiles = %d, %v", len(files), err)
	}
	var fb2File catalog.EnrichFile
	for _, file := range files {
		if file.RelativePath == "book.fb2" {
			fb2File = file
			if !file.NeedDigests {
				t.Errorf("book.fb2 NeedDigests = false, want true после импорта")
			}
		}
	}

	batch := catalog.MediaFileDigestBatch{
		FileID: fb2File.ID, ExpectedSize: fb2File.Size, ExpectedMtime: fb2File.Mtime,
		Items: []catalog.MediaFileDigestItem{
			{Kind: catalog.DigestKindPartial, Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{Kind: catalog.DigestKindFilename, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		},
	}
	applied, err := store.SetMediaFileDigests(ctx, []catalog.MediaFileDigestBatch{batch})
	if err != nil || applied != 1 {
		t.Fatalf("SetMediaFileDigests = %d, %v; want 1, nil", applied, err)
	}
	// Файл больше не нуждается в дайджестах — условие выборки enrich стало false.
	if _, err := store.db.Writer().ExecContext(ctx,
		`UPDATE media_files SET hash = 'xxh64:done' WHERE id = ?`, encodeUUID(fb2File.ID)); err != nil {
		t.Fatal(err)
	}
	files, err = store.ListPlainEnrichFiles(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.ID == fb2File.ID && f.NeedDigests {
			t.Error("после записи дайджестов файл всё ещё NeedDigests")
		}
	}

	// Планировщик берёт обычный индекс media_file_digests_digest_idx.
	rows, err := store.db.Reader().QueryContext(ctx, "EXPLAIN QUERY PLAN "+findFileIDByDigestSQL, "test")
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	_ = rows.Close()
	if joined := strings.Join(details, " | "); !strings.Contains(joined, "media_file_digests_digest_idx") {
		t.Errorf("query plan без индекса дайджестов: %s", joined)
	}

	// Поиск по partial и filename MD5.
	for _, digest := range []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"} {
		found, libID, err := store.FindMediaFileByDigest(ctx, digest)
		if err != nil || found.ID != fb2File.ID || libID != library.ID {
			t.Fatalf("FindMediaFileByDigest(%s) = %+v, %v, err=%v", digest, found, libID, err)
		}
	}

	// Дайджест сконвертированного FB2 варианта тоже находит тот же файл.
	convertedDigest := "cccccccccccccccccccccccccccccccc"
	if err := store.RecordMediaFileDigests(ctx, fb2File.ID, []catalog.MediaFileDigestItem{
		{Kind: catalog.DigestKindPartialFB2, Digest: convertedDigest},
	}); err != nil {
		t.Fatalf("RecordMediaFileDigests: %v", err)
	}
	found, _, err := store.FindMediaFileByDigest(ctx, convertedDigest)
	if err != nil || found.ID != fb2File.ID {
		t.Fatalf("converted partial lookup = %+v, %v", found, err)
	}

	// Все актуальные дайджесты файла доступны для моста web → KOSync.
	values, err := store.MediaFileDigestValues(ctx, fb2File.ID)
	if err != nil || len(values) != 3 {
		t.Errorf("MediaFileDigestValues = %v, %v (want 3 digests)", values, err)
	}

	// Устаревание: изменился size/mtime в media_files (изменение файла на диске
	// или новое поколение импорта) — старые дайджесты перестают матчиться.
	if _, err := store.db.Writer().ExecContext(ctx,
		`UPDATE media_files SET size = size + 100 WHERE id = ?`, encodeUUID(fb2File.ID)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.FindMediaFileByDigest(ctx, convertedDigest); !errors.Is(err, catalog.ErrMediaFileNotFound) {
		t.Errorf("after size change lookup err = %v, want ErrMediaFileNotFound", err)
	}
	// Защита от гонки в батч-записи: старый size не проходит WHERE EXISTS.
	applied, err = store.SetMediaFileDigests(ctx, []catalog.MediaFileDigestBatch{batch})
	if err != nil || applied != 0 {
		t.Errorf("stale batch applied = %d, err=%v, want 0", applied, err)
	}
}
