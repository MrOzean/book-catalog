package archives

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/MrOzean/go-zip-ppmd"
)

func TestOpenZIPDeflate(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "books.zip")
	createZIPArchive(t, archivePath, zip.Deflate, []byte("book content"))

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	if archive.Format() != FormatZIP {
		t.Errorf("Format() = %q, want %q", archive.Format(), FormatZIP)
	}
	entries := archive.Entries()
	if len(entries) != 1 || entries[0].Name != "book.fb2" || entries[0].IsDir {
		t.Fatalf("Entries() = %+v", entries)
	}

	reader, err := archive.OpenEntry("book.fb2")
	if err != nil {
		t.Fatalf("OpenEntry() error = %v", err)
	}
	defer reader.Close()
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if string(content) != "book content" {
		t.Errorf("content = %q", content)
	}
}

func TestEntrySize(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "books.zip")
	createZIPArchive(t, archivePath, zip.Deflate, []byte("book content"))

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	size, ok := archive.EntrySize("book.fb2")
	if !ok || size != int64(len("book content")) {
		t.Errorf("EntrySize(book.fb2) = %d, %v; want %d, true", size, ok, len("book content"))
	}
	if _, ok := archive.EntrySize("missing.fb2"); ok {
		t.Error("EntrySize(missing.fb2) must report unknown size")
	}
}

func TestEntrySizeOfStreamIsUnknown(t *testing.T) {
	t.Parallel()

	// gzip-поток: размер записи без распаковки неизвестен.
	archivePath := filepath.Join(t.TempDir(), "book.fb2.gz")
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	if _, err := gzipWriter.Write([]byte("book content")); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(archivePath, buffer.Bytes(), 0o644); err != nil {
		t.Fatalf("write gzip: %v", err)
	}

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	if _, ok := archive.EntrySize("book.fb2"); ok {
		t.Error("stream archive must report unknown entry size")
	}
}

func TestOpenZIPPPMd(t *testing.T) {
	t.Parallel()

	// Фикстуры — реальные ZIP с PPMd (method 98) из тестового набора
	// go-zip-ppmd (созданы 7-Zip, режимы restore restart и cutoff).
	for _, name := range []string{"sample_ppmd_restart.zip", "sample_ppmd_cutoff.zip"} {
		t.Run(name, func(t *testing.T) {
			archive, err := Open(filepath.Join("testdata", name))
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer archive.Close()

			entries := archive.Entries()
			if len(entries) == 0 {
				t.Fatal("archive has no entries")
			}
			reader, err := archive.OpenEntry(entries[0].Name)
			if err != nil {
				t.Fatalf("OpenEntry() error = %v", err)
			}
			content, err := io.ReadAll(reader)
			closeErr := reader.Close()
			if err != nil {
				t.Fatalf("ReadAll() error = %v", err)
			}
			if closeErr != nil {
				t.Fatalf("Close() error = %v", closeErr)
			}

			// CRC-32 записи проверяется декодером при чтении; сверяем
			// размер с эталоном из тестового набора go-zip-ppmd.
			const wantSize = 218896
			if len(content) != wantSize {
				t.Errorf("PPMd entry content = %d bytes, want %d", len(content), wantSize)
			}
		})
	}
}

// TestOpenZIPPPMdRejectsOversizedModelMemory проверяет, что запись с
// параметрами PPMd, требующими модель больше лимита, отклоняется до
// выделения памяти (защита от вредоносных архивов).
func TestOpenZIPPPMdRejectsOversizedModelMemory(t *testing.T) {
	// Без t.Parallel: переопределяет env процесса.

	// 2-байтовый блок свойств PPMd (как в method 98): order=6,
	// memorySize=256 МБ — максимум формата, сверх лимита по умолчанию.
	props := []byte{0xF5, 0x0F}
	t.Setenv("BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB", "128")
	registerRawPPMdTestCompressor(t)
	archivePath := filepath.Join(t.TempDir(), "ppmd-huge.zip")
	createZIPArchive(t, archivePath, ZipMethodPPMd, append(props, []byte("book content")...))

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	_, err = archive.OpenEntry("book.fb2")
	if !errors.Is(err, zipppmd.ErrModelMemoryLimit) {
		t.Fatalf("OpenEntry() error = %v, want ErrModelMemoryLimit", err)
	}
}

func TestValidateEntryNameRejectsUnsafePaths(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "/absolute", "../escape", "nested/../../escape", `windows\path`} {
		if err := ValidateEntryName(name); err == nil {
			t.Errorf("ValidateEntryName(%q) error = nil, want an error", name)
		}
	}
	for _, name := range []string{"book.fb2", "nested/book.fb2", "nested/./book.fb2"} {
		if err := ValidateEntryName(name); err != nil {
			t.Errorf("ValidateEntryName(%q) error = %v", name, err)
		}
	}
}

func TestOpenRealSevenZip(t *testing.T) {
	archivePath := os.Getenv("BOOK_TEST_7Z_ARCHIVE")
	if archivePath == "" {
		t.Skip("BOOK_TEST_7Z_ARCHIVE is not set")
	}

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	if archive.Format() != FormatSevenZIP {
		t.Errorf("Format() = %q, want %q", archive.Format(), FormatSevenZIP)
	}
	entries := archive.Entries()
	if len(entries) == 0 {
		t.Fatal("archive has no entries")
	}
	entryName := entries[0].Name
	reader, err := archive.OpenEntry(entryName)
	if err != nil {
		t.Fatalf("OpenEntry() error = %v", err)
	}
	defer reader.Close()

	buffer := make([]byte, 16)
	n, err := io.ReadFull(reader, buffer)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		t.Fatalf("ReadFull() error = %v", err)
	}
	if n == 0 {
		t.Fatal("entry is empty")
	}
}

func TestOpenRealZIPPPMd(t *testing.T) {
	archivePath := os.Getenv("BOOK_TEST_PPMD_ZIP")
	if archivePath == "" {
		t.Skip("BOOK_TEST_PPMD_ZIP is not set")
	}

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	if len(archive.Entries()) == 0 {
		t.Fatal("archive has no entries")
	}
	reader, err := archive.OpenEntry(archive.Entries()[0].Name)
	if err != nil {
		t.Fatalf("OpenEntry() error = %v", err)
	}
	defer reader.Close()

	head := make([]byte, 5)
	if _, err := io.ReadFull(reader, head); err != nil {
		t.Fatalf("ReadFull() error = %v", err)
	}
	if string(head) != "<?xml" {
		t.Errorf("PPMd entry head = %q, want XML", head)
	}
}

func createZIPArchive(t *testing.T, archivePath string, method uint16, content []byte) {
	t.Helper()
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	defer file.Close()

	writer := zip.NewWriter(file)
	entryWriter, err := writer.CreateHeader(&zip.FileHeader{Name: "book.fb2", Method: method})
	if err != nil {
		t.Fatalf("CreateHeader() error = %v", err)
	}
	if _, err := entryWriter.Write(content); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip.Close() error = %v", err)
	}
}

// TestOpenRealZIPPPMdCorpus прогоняет каталог с реальными ZIP/PPMd-архивами
// (env BOOK_TEST_PPMD_DIR): каждая запись каждого архива читается целиком,
// CRC-32 проверяется декодером. Не прогоняется в CI — только вручную
// против локальной коллекции.
func TestOpenRealZIPPPMdCorpus(t *testing.T) {
	dir := os.Getenv("BOOK_TEST_PPMD_DIR")
	if dir == "" {
		t.Skip("BOOK_TEST_PPMD_DIR is not set")
	}

	zips, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil || len(zips) == 0 {
		t.Fatalf("no *.zip archives found in %q: %v", dir, err)
	}

	for _, zipPath := range zips {
		t.Run(filepath.Base(zipPath), func(t *testing.T) {
			archive, err := Open(zipPath)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer archive.Close()

			entries := archive.Entries()
			var totalBytes int64
			for _, entry := range entries {
				reader, err := archive.OpenEntry(entry.Name)
				if err != nil {
					t.Fatalf("OpenEntry(%q) error = %v", entry.Name, err)
				}
				n, err := io.Copy(io.Discard, reader)
				closeErr := reader.Close()
				if err != nil {
					t.Fatalf("read %q: %v", entry.Name, err)
				}
				if closeErr != nil {
					t.Fatalf("close %q: %v", entry.Name, closeErr)
				}
				if n != entry.Size {
					t.Errorf("entry %q: read %d bytes, want %d", entry.Name, n, entry.Size)
				}
				totalBytes += n
			}
			t.Logf("%d entries, %d MiB unpacked", len(entries), totalBytes>>20)
		})
	}
}

// rawPPMdTestCompressor пишет данные в ZIP-запись с методом 98 без
// сжатия. Нужен, чтобы скрафтить архивы с управляемым 2-байтовым блоком
// свойств PPMd (реальное PPMd-сжатие в тестах не требуется).
func registerRawPPMdTestCompressor(t *testing.T) {
	t.Helper()
	zip.RegisterCompressor(ZipMethodPPMd, func(writer io.Writer) (io.WriteCloser, error) {
		return rawPPMdWriter{writer: writer}, nil
	})
}

type rawPPMdWriter struct {
	writer io.Writer
}

func (writer rawPPMdWriter) Write(value []byte) (int, error) {
	return writer.writer.Write(value)
}

func (writer rawPPMdWriter) Close() error {
	return nil
}

func TestWalkEntriesZIP(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "books.zip")
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	writer := zip.NewWriter(file)
	contents := map[string]string{
		"one.fb2":   "первый",
		"two.fb2":   "второй",
		"three.txt": "третий",
	}
	order := []string{"one.fb2", "two.fb2", "three.txt"}
	for _, name := range order {
		entryWriter, err := writer.Create(name)
		if err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
		if _, err := entryWriter.Write([]byte(contents[name])); err != nil {
			t.Fatalf("Write(%q) error = %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip.Close() error = %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	var walked []string
	err = archive.WalkEntries(func(entry Entry, reader io.Reader) error {
		walked = append(walked, entry.Name)
		// Первую запись намеренно не читаем: необязательность полного
		// чтения — часть контракта WalkEntries.
		if entry.Name == "one.fb2" {
			return nil
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		if string(content) != contents[entry.Name] {
			t.Errorf("entry %q content = %q, want %q", entry.Name, content, contents[entry.Name])
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkEntries() error = %v", err)
	}
	if len(walked) != len(order) {
		t.Fatalf("WalkEntries() обошёл %v, want %v", walked, order)
	}
	for i, name := range order {
		if walked[i] != name {
			t.Fatalf("WalkEntries() порядок %v, want %v", walked, order)
		}
	}
}

func TestWalkEntriesStopsOnHandlerError(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "books.zip")
	createZIPArchive(t, archivePath, zip.Deflate, []byte("book content"))

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	wantErr := errors.New("stop")
	err = archive.WalkEntries(func(Entry, io.Reader) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("WalkEntries() error = %v, want %v", err, wantErr)
	}
}

func TestWalkEntriesStream(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "book.fb2.gz")
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	if _, err := gzipWriter.Write([]byte("book content")); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(archivePath, buffer.Bytes(), 0o644); err != nil {
		t.Fatalf("write gzip: %v", err)
	}

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	var walked []string
	err = archive.WalkEntries(func(entry Entry, reader io.Reader) error {
		walked = append(walked, entry.Name)
		content, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		if string(content) != "book content" {
			t.Errorf("content = %q", content)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkEntries() error = %v", err)
	}
	if len(walked) != 1 || walked[0] != "book.fb2" {
		t.Fatalf("WalkEntries() обошёл %v, want [book.fb2]", walked)
	}
}

func TestDetectFormatFromMagicBytes(t *testing.T) {
	t.Parallel()

	gzipPath := filepath.Join(t.TempDir(), "book.gz")
	if err := os.WriteFile(gzipPath, append([]byte{0x1f, 0x8b}, bytes.Repeat([]byte{0}, 16)...), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	format, err := DetectFormat(gzipPath)
	if err != nil {
		t.Fatalf("DetectFormat() error = %v", err)
	}
	if format != FormatGzip {
		t.Errorf("DetectFormat() = %q, want %q", format, FormatGzip)
	}
}
