package enrich

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// fakeRepository — in-memory реализация Repository: выборки отдают
// заранее заданные файлы, записи копятся для проверок.
type fakeRepository struct {
	mu                sync.Mutex
	total             int64
	archives          []string
	archiveFiles      map[string][]catalog.EnrichFile
	plainFiles        []catalog.EnrichFile
	hashUpdates       []catalog.MediaFileHashUpdate
	digestUpdates     []catalog.MediaFileDigestBatch
	annotationUpdates []catalog.PublicationAnnotationUpdate
	// rejectWrites имитирует гонку с импортом: записи отклоняются гардой.
	rejectWrites bool
}

func (repository *fakeRepository) ListArchivesMissingEnrich(context.Context, uuid.UUID) ([]string, error) {
	return repository.archives, nil
}

func (repository *fakeRepository) ListEnrichFilesInArchive(_ context.Context, _ uuid.UUID, archivePath string) ([]catalog.EnrichFile, error) {
	return repository.archiveFiles[archivePath], nil
}

func (repository *fakeRepository) ListPlainEnrichFiles(_ context.Context, _ uuid.UUID, afterID uuid.UUID, limit int) ([]catalog.EnrichFile, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	// Keyset по id: файлы отсортированы, выдаём порцию после курсора.
	var result []catalog.EnrichFile
	for _, file := range repository.plainFiles {
		if afterID == uuid.Nil || file.ID.String() > afterID.String() {
			result = append(result, file)
			if len(result) == limit {
				break
			}
		}
	}
	return result, nil
}

func (repository *fakeRepository) CountEnrichFiles(context.Context, uuid.UUID) (int64, error) {
	return repository.total, nil
}

func (repository *fakeRepository) SetMediaFileHashes(_ context.Context, updates []catalog.MediaFileHashUpdate) (int, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if repository.rejectWrites {
		return 0, nil
	}
	repository.hashUpdates = append(repository.hashUpdates, updates...)
	return len(updates), nil
}

func (repository *fakeRepository) SetMediaFileDigests(_ context.Context, batches []catalog.MediaFileDigestBatch) (int, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if repository.rejectWrites {
		return 0, nil
	}
	repository.digestUpdates = append(repository.digestUpdates, batches...)
	return len(batches), nil
}

func (repository *fakeRepository) SetPublicationAnnotations(_ context.Context, updates []catalog.PublicationAnnotationUpdate) (int, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if repository.rejectWrites {
		return 0, nil
	}
	repository.annotationUpdates = append(repository.annotationUpdates, updates...)
	return len(updates), nil
}

type fakeLibraryRepository struct {
	library catalog.Library
}

func (repository fakeLibraryRepository) Get(context.Context, uuid.UUID) (catalog.Library, error) {
	return repository.library, nil
}

const testFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <book-title>Книга</book-title>
      <annotation><p>Аннотация из FB2.</p></annotation>
    </title-info>
  </description>
  <body><section><p>Тело книги.</p></section></body>
</FictionBook>`

// writeTestEPUB собирает минимальный валидный EPUB с описанием.
func writeTestEPUB(t *testing.T, path string, description string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create EPUB: %v", err)
	}
	defer file.Close()

	archive := zip.NewWriter(file)
	writeZIPEntryString(t, archive, "META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)
	writeZIPEntryString(t, archive, "OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>EPUB</dc:title>
    <dc:description>`+description+`</dc:description>
  </metadata>
</package>`)
	if err := archive.Close(); err != nil {
		t.Fatalf("close EPUB archive: %v", err)
	}
}

func writeZIPEntryString(t *testing.T, archive *zip.Writer, name string, content string) {
	t.Helper()
	writer, err := archive.Create(name)
	if err != nil {
		t.Fatalf("create ZIP entry %q: %v", name, err)
	}
	if _, err := io.WriteString(writer, content); err != nil {
		t.Fatalf("write ZIP entry %q: %v", name, err)
	}
}

// writeTestArchive создаёт ZIP с записями книг.
func writeTestArchive(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	defer file.Close()

	archive := zip.NewWriter(file)
	for name, content := range entries {
		writeZIPEntryString(t, archive, name, content)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
}

func expectedHash(content string) string {
	hasher := xxhash.New()
	_, _ = hasher.Write([]byte(content))
	return HashPrefix + hex.EncodeToString(hasher.Sum(nil))
}

func enrichFile(t *testing.T, rootPath, relativePath, format string, needHash, needAnnotation bool) catalog.EnrichFile {
	t.Helper()
	info, err := os.Stat(filepath.Join(rootPath, filepath.FromSlash(relativePath)))
	if err != nil {
		t.Fatalf("stat %q: %v", relativePath, err)
	}
	return catalog.EnrichFile{
		MediaFile: catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: uuid.Must(uuid.NewV7()),
			RelativePath:  relativePath,
			Format:        format,
			Size:          info.Size(),
			Mtime:         info.ModTime().UTC().Truncate(time.Second),
		},
		NeedHash:       needHash,
		NeedAnnotation: needAnnotation,
	}
}

func archiveEnrichFile(innerPath, format string, size int64, needHash, needAnnotation bool) catalog.EnrichFile {
	return catalog.EnrichFile{
		MediaFile: catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: uuid.Must(uuid.NewV7()),
			ArchivePath:   "books.zip",
			InnerPath:     innerPath,
			Format:        format,
			Size:          size,
			Mtime:         time.Unix(1700000000, 0).UTC(),
		},
		NeedHash:       needHash,
		NeedAnnotation: needAnnotation,
	}
}

func TestEnrichLibraryPlainAndArchiveFiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rootPath := t.TempDir()

	// Plain-файлы: fb2 (хэш + аннотация) и txt (только хэш).
	if err := os.WriteFile(filepath.Join(rootPath, "book.fb2"), []byte(testFB2), 0o644); err != nil {
		t.Fatalf("write fb2: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "note.txt"), []byte("просто текст"), 0o644); err != nil {
		t.Fatalf("write txt: %v", err)
	}
	// Архив: fb2 с аннотацией и epub с описанием.
	epubPath := filepath.Join(t.TempDir(), "inner.epub")
	writeTestEPUB(t, epubPath, "<p>Аннотация из EPUB.</p>")
	epubBytes, err := os.ReadFile(epubPath)
	if err != nil {
		t.Fatalf("read epub: %v", err)
	}
	writeTestArchive(t, filepath.Join(rootPath, "books.zip"), map[string]string{
		"arch.fb2": testFB2,
	})
	// EPUB добавляем вторым архивным файлом отдельно (бинарное содержимое).
	appendToZip(t, filepath.Join(rootPath, "books.zip"), "arch.epub", epubBytes)

	library := catalog.Library{ID: uuid.Must(uuid.NewV7()), RootPath: rootPath}
	plainFB2 := enrichFile(t, rootPath, "book.fb2", "fb2", true, true)
	plainTXT := enrichFile(t, rootPath, "note.txt", "txt", true, false)
	archiveFB2 := archiveEnrichFile("arch.fb2", "fb2", int64(len(testFB2)), true, true)
	archiveEPUB := archiveEnrichFile("arch.epub", "epub", int64(len(epubBytes)), true, true)

	repository := &fakeRepository{
		total:        4,
		archives:     []string{"books.zip"},
		archiveFiles: map[string][]catalog.EnrichFile{"books.zip": {archiveFB2, archiveEPUB}},
		plainFiles:   []catalog.EnrichFile{plainFB2, plainTXT},
	}
	service := NewService(repository, fakeLibraryRepository{library: library}, 2, nil)

	var progressCalls int
	var lastTotal int64
	result, err := service.EnrichLibrary(ctx, library.ID, func(processed, total, bytes int64) {
		progressCalls++
		lastTotal = total
	})
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}

	if result.Hashed != 4 {
		t.Errorf("Hashed = %d, want 4", result.Hashed)
	}
	if result.Annotated != 3 {
		t.Errorf("Annotated = %d, want 3", result.Annotated)
	}
	if result.Failed != 0 {
		t.Errorf("Failed = %d, want 0", result.Failed)
	}
	if result.Bytes <= 0 {
		t.Errorf("Bytes = %d, want > 0", result.Bytes)
	}
	if progressCalls == 0 || lastTotal != 4 {
		t.Errorf("progress calls = %d, lastTotal = %d; want >0 и 4", progressCalls, lastTotal)
	}

	// Хэши соответствуют содержимому.
	hashes := make(map[uuid.UUID]string)
	for _, update := range repository.hashUpdates {
		hashes[update.FileID] = update.Hash
	}
	if hashes[plainFB2.ID] != expectedHash(testFB2) {
		t.Errorf("hash(book.fb2) = %q, want %q", hashes[plainFB2.ID], expectedHash(testFB2))
	}
	if hashes[plainTXT.ID] != expectedHash("просто текст") {
		t.Errorf("hash(note.txt) = %q", hashes[plainTXT.ID])
	}
	if hashes[archiveFB2.ID] != expectedHash(testFB2) {
		t.Errorf("hash(arch.fb2) = %q", hashes[archiveFB2.ID])
	}
	if hashes[archiveEPUB.ID] != expectedHash(string(epubBytes)) {
		t.Errorf("hash(arch.epub) не совпал с хэшем сырых байтов EPUB")
	}

	// Аннотации извлечены из обоих форматов; у txt аннотации нет.
	annotations := make(map[uuid.UUID]string)
	for _, update := range repository.annotationUpdates {
		annotations[update.PublicationID] = update.Annotation
	}
	if annotations[plainFB2.PublicationID] != "Аннотация из FB2." {
		t.Errorf("annotation(book.fb2) = %q", annotations[plainFB2.PublicationID])
	}
	if annotations[archiveEPUB.PublicationID] != "Аннотация из EPUB." {
		t.Errorf("annotation(arch.epub) = %q", annotations[archiveEPUB.PublicationID])
	}
	if _, ok := annotations[plainTXT.PublicationID]; ok {
		t.Error("txt не должен получать аннотацию")
	}
}

func TestEnrichLibraryNothingToDo(t *testing.T) {
	t.Parallel()

	repository := &fakeRepository{total: 0}
	service := NewService(repository, fakeLibraryRepository{
		library: catalog.Library{ID: uuid.Must(uuid.NewV7()), RootPath: t.TempDir()},
	}, 1, nil)

	result, err := service.EnrichLibrary(context.Background(), uuid.Must(uuid.NewV7()), nil)
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}
	if result != (Result{}) {
		t.Fatalf("Result = %+v, want zero", result)
	}
}

func TestEnrichLibraryCountsRejectedWrites(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rootPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootPath, "book.fb2"), []byte(testFB2), 0o644); err != nil {
		t.Fatalf("write fb2: %v", err)
	}

	library := catalog.Library{ID: uuid.Must(uuid.NewV7()), RootPath: rootPath}
	repository := &fakeRepository{
		total:        1,
		plainFiles:   []catalog.EnrichFile{enrichFile(t, rootPath, "book.fb2", "fb2", true, true)},
		rejectWrites: true,
	}
	service := NewService(repository, fakeLibraryRepository{library: library}, 1, nil)

	result, err := service.EnrichLibrary(ctx, library.ID, nil)
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}
	if result.Hashed != 0 || result.Annotated != 0 {
		t.Fatalf("Result = %+v, want нули при отклонённых записях", result)
	}
}

func TestEnrichLibraryMissingFileCountsAsFailed(t *testing.T) {
	t.Parallel()

	rootPath := t.TempDir()
	library := catalog.Library{ID: uuid.Must(uuid.NewV7()), RootPath: rootPath}
	missing := catalog.EnrichFile{
		MediaFile: catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: uuid.Must(uuid.NewV7()),
			RelativePath:  "gone.fb2",
			Format:        "fb2",
			Size:          10,
			Mtime:         time.Unix(1700000000, 0).UTC(),
		},
		NeedHash:       true,
		NeedAnnotation: true,
	}
	repository := &fakeRepository{total: 1, plainFiles: []catalog.EnrichFile{missing}}
	service := NewService(repository, fakeLibraryRepository{library: library}, 1, nil)

	result, err := service.EnrichLibrary(context.Background(), library.ID, nil)
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}
	if result.Failed != 1 || result.Hashed != 0 {
		t.Fatalf("Result = %+v, want Failed=1", result)
	}
}

// buildTreeEPUBZip собирает «packed EPUB»: zip с распакованным деревом
// EPUB под префиксом (в реальных коллекциях — вложенный 7z, но для
// логики enrich важен формат содержимого записи, а не внешний архив;
// zip-дерево проходит тем же кодом fallback'а).
func buildTreeEPUBZip(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	writeZIPEntryString(t, archive, "123456/mimetype", "application/epub+zip")
	writeZIPEntryString(t, archive, "123456/META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)
	writeZIPEntryString(t, archive, "123456/OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Книга</dc:title>
    <dc:description><p>Аннотация из packed EPUB.</p></dc:description>
  </metadata>
</package>`)
	if err := archive.Close(); err != nil {
		t.Fatalf("close tree zip: %v", err)
	}
	return buffer.Bytes()
}

// buildGzipWrappedFB2 заворачивает FB2 в gzip-обёртку (двойная упаковка fb2).
func buildGzipWrappedFB2(t *testing.T, content string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	if _, err := gzipWriter.Write([]byte(content)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buffer.Bytes()
}

func TestEnrichLibraryNestedBooks(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rootPath := t.TempDir()

	// Записи архива — «дважды упакованные» книги: epub-дерево в zip-обёртке
	// (аналог packed EPUB из вложенного 7z) и fb2 в gzip-обёртке.
	packedEPUB := buildTreeEPUBZip(t)
	wrappedFB2 := buildGzipWrappedFB2(t, testFB2)

	file, err := os.Create(filepath.Join(rootPath, "books.zip"))
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	archiveWriter := zip.NewWriter(file)
	for name, data := range map[string][]byte{"packed.epub": packedEPUB, "wrapped.fb2": wrappedFB2} {
		entryWriter, err := archiveWriter.Create(name)
		if err != nil {
			t.Fatalf("create entry %q: %v", name, err)
		}
		if _, err := entryWriter.Write(data); err != nil {
			t.Fatalf("write entry %q: %v", name, err)
		}
	}
	if err := archiveWriter.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close archive file: %v", err)
	}

	library := catalog.Library{ID: uuid.Must(uuid.NewV7()), RootPath: rootPath}
	epubFile := archiveEnrichFile("packed.epub", "epub", int64(len(packedEPUB)), true, true)
	fb2File := archiveEnrichFile("wrapped.fb2", "fb2", int64(len(wrappedFB2)), true, true)
	repository := &fakeRepository{
		total:    2,
		archives: []string{"books.zip"},
		archiveFiles: map[string][]catalog.EnrichFile{
			"books.zip": {epubFile, fb2File},
		},
	}
	service := NewService(repository, fakeLibraryRepository{library: library}, 1, nil)

	result, err := service.EnrichLibrary(ctx, library.ID, nil)
	if err != nil {
		t.Fatalf("EnrichLibrary() error = %v", err)
	}
	if result.Hashed != 2 || result.Annotated != 2 || result.Failed != 0 {
		t.Fatalf("Result = %+v, want Hashed=2 Annotated=2 Failed=0", result)
	}

	// Хэш — от сырых байтов записи (обёртки), а не распакованной книги.
	hashes := make(map[uuid.UUID]string)
	for _, update := range repository.hashUpdates {
		hashes[update.FileID] = update.Hash
	}
	if hashes[epubFile.ID] != expectedHash(string(packedEPUB)) {
		t.Errorf("hash(packed.epub) не совпал с хэшем сырых байтов обёртки")
	}
	if hashes[fb2File.ID] != expectedHash(string(wrappedFB2)) {
		t.Errorf("hash(wrapped.fb2) не совпал с хэшем сырых байтов обёртки")
	}

	annotations := make(map[uuid.UUID]string)
	for _, update := range repository.annotationUpdates {
		annotations[update.PublicationID] = update.Annotation
	}
	if annotations[epubFile.PublicationID] != "Аннотация из packed EPUB." {
		t.Errorf("annotation(packed.epub) = %q", annotations[epubFile.PublicationID])
	}
	if annotations[fb2File.PublicationID] != "Аннотация из FB2." {
		t.Errorf("annotation(wrapped.fb2) = %q", annotations[fb2File.PublicationID])
	}
}

// appendToZip дописывает бинарную запись в существующий ZIP (пересоздавая
// его: zip.Writer не умеет append).
func appendToZip(t *testing.T, archivePath, name string, content []byte) {
	t.Helper()
	existing := map[string][]byte{}
	if reader, err := zip.OpenReader(archivePath); err == nil {
		for _, entry := range reader.File {
			entryReader, err := entry.Open()
			if err != nil {
				t.Fatalf("open entry %q: %v", entry.Name, err)
			}
			data, err := io.ReadAll(entryReader)
			_ = entryReader.Close()
			if err != nil {
				t.Fatalf("read entry %q: %v", entry.Name, err)
			}
			existing[entry.Name] = data
		}
		_ = reader.Close()
	}
	existing[name] = content

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("recreate archive: %v", err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	for entryName, data := range existing {
		writer, err := archive.Create(entryName)
		if err != nil {
			t.Fatalf("create entry %q: %v", entryName, err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatalf("write entry %q: %v", entryName, err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
}
