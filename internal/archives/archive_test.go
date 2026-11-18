package archives

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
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

func TestZIPPPMdReportsUnsupportedWhenExternalArchiverDisabled(t *testing.T) {
	t.Setenv("BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS", "1")

	archivePath := filepath.Join(t.TempDir(), "ppmd.zip")
	registerPPMdTestCompressor(t)
	createZIPArchive(t, archivePath, ZipMethodPPMd, []byte("book content"))

	archive, err := Open(archivePath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer archive.Close()

	_, err = archive.OpenEntry("book.fb2")
	if !errors.Is(err, ErrUnsupportedCompression) {
		t.Fatalf("OpenEntry() error = %v, want ErrUnsupportedCompression", err)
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

func TestOpenRealZIPPPMdWithExternal7z(t *testing.T) {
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

type nopWriteCloser struct {
	writer io.Writer
}

func (writeCloser nopWriteCloser) Write(value []byte) (int, error) {
	return writeCloser.writer.Write(value)
}

func (writeCloser nopWriteCloser) Close() error {
	return nil
}

func registerPPMdTestCompressor(t *testing.T) {
	t.Helper()
	zip.RegisterCompressor(ZipMethodPPMd, func(writer io.Writer) (io.WriteCloser, error) {
		return nopWriteCloser{writer: writer}, nil
	})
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
