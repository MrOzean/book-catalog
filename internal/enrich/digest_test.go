package enrich

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/convert"
	"bookcatalog/internal/kosync"
)

type fakeOpener map[uuid.UUID]content.File

func (f fakeOpener) OpenFile(_ context.Context, fileID uuid.UUID, _ string) (content.File, error) {
	return f[fileID], nil
}

func TestEnrichServedDigestsOriginalAndConvertedFB2(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePlain := func(rel string, data []byte) catalog.MediaFile {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		return catalog.MediaFile{ID: uuid.Must(uuid.NewV7()), Format: filepath.Ext(rel)[1:], RelativePath: rel, Size: info.Size(), Mtime: info.ModTime()}
	}

	bookContent := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	fb2Meta := writePlain("subdir/My Book.epub", bookContent)
	fb2Meta.Format = "epub"
	txtData := []byte("Глава 1\r\nПривет, мир!\r\n\r\nГлава 2\nВторая часть текста книги.")
	txtMeta := writePlain("books/my_story.txt", txtData)

	repo := &fakeRepository{
		total: 2,
		plainFiles: []catalog.EnrichFile{
			{MediaFile: fb2Meta, NeedDigests: true}, // NeedHash=false: хэш уже был — досчитываем только дайджесты
			{MediaFile: txtMeta, NeedDigests: true},
		},
	}
	libraries := fakeLibraryRepository{library: catalog.Library{
		ID: uuid.Must(uuid.NewV7()), RootPath: root, SourceType: catalog.SourceTypeFolder,
	}}

	service := NewService(repo, libraries, 1, nil)
	result, err := service.EnrichLibrary(context.Background(), libraries.library.ID, nil)
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}
	if result.Hashed != 0 || result.Digested != 2 {
		t.Errorf("Result = %+v, want Hashed=0 Digested=2", result)
	}
	if len(repo.digestUpdates) != 2 {
		t.Fatalf("digestUpdates batches = %d, want 2", len(repo.digestUpdates))
	}

	byID := map[uuid.UUID]map[string]string{}
	for _, batch := range repo.digestUpdates {
		m := map[string]string{}
		for _, item := range batch.Items {
			m[item.Kind] = item.Digest
		}
		byID[batch.FileID] = m
	}

	wantOriginal, _ := kosync.PartialMD5(bytes.NewReader(bookContent))
	if byID[fb2Meta.ID][catalog.DigestKindPartial] != wantOriginal || byID[fb2Meta.ID][catalog.DigestKindFilename] != kosync.FilenameMD5("My Book.epub") {
		t.Errorf("epub digests = %v, want partial=%s", byID[fb2Meta.ID], wantOriginal)
	}

	// Дайджест сконвертированного FB2 должен побайтово совпадать с конвертацией
	// HTTP-эндпоинта (?convert=fb2): тот же вход, тот же заголовок из имени.
	wantConvertedFB2, err := convert.TXTToFB2(txtData, convert.BookTitleFromFileName("my_story.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantConvertedDigest, _ := kosync.PartialMD5(bytes.NewReader(wantConvertedFB2))
	originalTxtDigest, _ := kosync.PartialMD5(bytes.NewReader(txtData))
	if originalTxtDigest == wantConvertedDigest {
		t.Fatal("sanity check: converted FB2 digest must differ from raw TXT digest")
	}
	txtKinds := byID[txtMeta.ID]
	if txtKinds[catalog.DigestKindPartial] != originalTxtDigest ||
		txtKinds[catalog.DigestKindPartialFB2] != wantConvertedDigest ||
		txtKinds[catalog.DigestKindFilename] != kosync.FilenameMD5("my_story.txt") ||
		txtKinds[catalog.DigestKindFilenameFB2] != kosync.FilenameMD5("my_story.fb2") {
		t.Errorf("txt digests = %v, want partial=%s partial_fb2=%s", txtKinds, originalTxtDigest, wantConvertedDigest)
	}
}

func TestEnrichNestedWrapperDigestUsesOpenedServedBytes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	innerBook := bytes.Repeat([]byte("inner fb2 body content "), 512)
	// Архивная запись — gzip-обёртка вокруг .fb2: её сырые байты НЕ равны тому,
	// что скачивает клиент (OpenFile распаковывает обёртку).
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(innerBook)
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	relPath := "wrapped.fb2"
	if err := os.WriteFile(filepath.Join(root, relPath), gzBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(root, relPath))

	fileID := uuid.Must(uuid.NewV7())
	mf := catalog.MediaFile{ID: fileID, Format: "fb2", RelativePath: relPath, Size: info.Size(), Mtime: info.ModTime()}
	repo := &fakeRepository{total: 1, plainFiles: []catalog.EnrichFile{{MediaFile: mf, NeedDigests: true}}}
	service := NewService(repo, fakeLibraryRepository{library: catalog.Library{
		ID: uuid.Must(uuid.NewV7()), RootPath: root, SourceType: catalog.SourceTypeFolder,
	}}, 1, nil)

	// Без opener — дайджест не должен ошибочно посчитаться по gzip-обёртке.
	if _, err := service.EnrichLibrary(context.Background(), uuid.Must(uuid.NewV7()), nil); err != nil {
		t.Fatal(err)
	}
	if len(repo.digestUpdates) != 0 {
		t.Fatalf("nested file digested from wrapper stream without opener: %+v", repo.digestUpdates)
	}

	// С opener (content.OpenFile) — partialMD5 ровно распакованного файла.
	reader := bytes.NewReader(innerBook)
	service.SetContentOpener(fakeOpener{fileID: {
		Reader: io.NopCloser(reader), ReaderAt: reader, Size: int64(len(innerBook)), Name: "wrapped.fb2", Format: "fb2",
	}})
	if _, err := service.EnrichLibrary(context.Background(), uuid.Must(uuid.NewV7()), nil); err != nil {
		t.Fatal(err)
	}
	wantInner, _ := kosync.PartialMD5(bytes.NewReader(innerBook))
	wrapperDigest, _ := kosync.PartialMD5(bytes.NewReader(gzBuf.Bytes()))
	if len(repo.digestUpdates) != 1 {
		t.Fatalf("digestUpdates = %d, want 1", len(repo.digestUpdates))
	}
	got := repo.digestUpdates[0].Items[0].Digest
	if got != wantInner || got == wrapperDigest {
		t.Errorf("nested partialMD5 = %s, want inner %s (не обёртки %s)", got, wantInner, wrapperDigest)
	}
}
