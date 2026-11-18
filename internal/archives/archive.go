package archives

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/bodgit/sevenzip"
	rardecode "github.com/nwaples/rardecode/v2"
	"github.com/ulikunitz/xz"
)

const ZipMethodPPMd uint16 = 98

var ErrUnsupportedCompression = errors.New("unsupported compression method")

type Format string

const (
	FormatZIP      Format = "zip"
	FormatSevenZIP Format = "7z"
	FormatRAR      Format = "rar"
	FormatGzip     Format = "gzip"
	FormatBzip2    Format = "bzip2"
	FormatXZ       Format = "xz"
	FormatUnknown  Format = "unknown"
)

type Entry struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime time.Time
}

type Archive interface {
	Format() Format
	Entries() []Entry
	OpenEntry(name string) (io.ReadCloser, error)
	Close() error
}

func DetectFormat(filePath string) (Format, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return FormatUnknown, err
	}
	defer file.Close()

	header := make([]byte, 8)
	if _, err := io.ReadFull(file, header); err != nil {
		return FormatUnknown, err
	}

	switch {
	case len(header) >= 4 && string(header[:4]) == "PK\x03\x04":
		return FormatZIP, nil
	case len(header) >= 4 && string(header[:4]) == "PK\x05\x06":
		return FormatZIP, nil
	case len(header) >= 6 && string(header[:6]) == "7z\xbc\xaf'\x1c":
		return FormatSevenZIP, nil
	case len(header) >= 7 && string(header[:7]) == "Rar!\x1a\x07\x00":
		return FormatRAR, nil
	case len(header) >= 8 && string(header[:8]) == "Rar!\x1a\x07\x01\x00":
		return FormatRAR, nil
	case header[0] == 0x1f && header[1] == 0x8b:
		return FormatGzip, nil
	case len(header) >= 3 && string(header[:3]) == "BZh":
		return FormatBzip2, nil
	case len(header) >= 6 && string(header[:6]) == "\xfd7zXZ\x00":
		return FormatXZ, nil
	default:
		return FormatUnknown, nil
	}
}

func Open(filePath string) (Archive, error) {
	format, err := DetectFormat(filePath)
	if err != nil {
		return nil, err
	}

	switch format {
	case FormatZIP:
		return openZIP(filePath)
	case FormatSevenZIP:
		return openSevenZIP(filePath)
	case FormatRAR:
		return openRAR(filePath)
	case FormatGzip, FormatBzip2, FormatXZ:
		return openStream(filePath, format)
	default:
		return nil, fmt.Errorf("unsupported archive format: %s", filePath)
	}
}

func ValidateEntryName(name string) error {
	if name == "" || path.IsAbs(name) || strings.Contains(name, "\\") {
		return fmt.Errorf("invalid archive entry name %q", name)
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("unsafe archive entry name %q", name)
	}
	return nil
}

type zipArchive struct {
	filePath string
	reader   *zip.ReadCloser
	files    map[string]*zip.File
}

func openZIP(filePath string) (*zipArchive, error) {
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	archive := &zipArchive{
		filePath: filePath,
		reader:   reader,
		files:    make(map[string]*zip.File, len(reader.File)),
	}
	for _, file := range reader.File {
		archive.files[path.Clean(file.Name)] = file
	}
	return archive, nil
}

func (archive *zipArchive) Format() Format {
	return FormatZIP
}

func (archive *zipArchive) Entries() []Entry {
	entries := make([]Entry, 0, len(archive.reader.File))
	for _, file := range archive.reader.File {
		entries = append(entries, Entry{
			Name:    path.Clean(file.Name),
			Size:    int64(file.UncompressedSize64),
			IsDir:   file.FileInfo().IsDir(),
			ModTime: file.Modified,
		})
	}
	return entries
}

func (archive *zipArchive) OpenEntry(name string) (io.ReadCloser, error) {
	if err := ValidateEntryName(name); err != nil {
		return nil, err
	}
	file, ok := archive.files[path.Clean(name)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if file.Method == ZipMethodPPMd {
		return openExternal7z(archive.filePath, file.Name)
	}
	return file.Open()
}

func (archive *zipArchive) Close() error {
	return archive.reader.Close()
}

func openExternal7z(archivePath string, entryName string) (io.ReadCloser, error) {
	if os.Getenv("BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS") == "1" {
		return nil, fmt.Errorf("%w: ZIP PPMd (method %d)", ErrUnsupportedCompression, ZipMethodPPMd)
	}

	commandName, err := lookupExternal7z()
	if err != nil {
		return nil, fmt.Errorf("%w: ZIP PPMd and external 7z is unavailable: %v", ErrUnsupportedCompression, err)
	}

	command := exec.Command(
		commandName,
		"x",
		"-so",
		"-y",
		"-bd",
		"--",
		archivePath,
		entryName,
	)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start external 7z: %w", err)
	}
	return &external7zReadCloser{
		command: command,
		stdout:  stdout,
		stderr:  &stderr,
	}, nil
}

func lookupExternal7z() (string, error) {
	for _, candidate := range []string{"7z", "7zz", "7za"} {
		path, err := exec.LookPath(candidate)
		if err == nil {
			return path, nil
		}
	}
	return "", errors.New("7z, 7zz or 7za not found in PATH")
}

type external7zReadCloser struct {
	command *exec.Cmd
	stdout  io.ReadCloser
	stderr  *bytes.Buffer
}

func (readCloser *external7zReadCloser) Read(buffer []byte) (int, error) {
	return readCloser.stdout.Read(buffer)
}

func (readCloser *external7zReadCloser) Close() error {
	stdoutErr := readCloser.stdout.Close()
	waitErr := readCloser.command.Wait()
	if stdoutErr != nil {
		return stdoutErr
	}
	if waitErr != nil {
		return fmt.Errorf("external 7z: %w: %s", waitErr, strings.TrimSpace(readCloser.stderr.String()))
	}
	return nil
}

type sevenZipArchive struct {
	reader *sevenzip.ReadCloser
	files  map[string]*sevenzip.File
}

func openSevenZIP(filePath string) (*sevenZipArchive, error) {
	reader, err := sevenzip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	archive := &sevenZipArchive{reader: reader, files: make(map[string]*sevenzip.File, len(reader.File))}
	for _, file := range reader.File {
		archive.files[path.Clean(file.Name)] = file
	}
	return archive, nil
}

func (archive *sevenZipArchive) Format() Format {
	return FormatSevenZIP
}

func (archive *sevenZipArchive) Entries() []Entry {
	entries := make([]Entry, 0, len(archive.reader.File))
	for _, file := range archive.reader.File {
		entries = append(entries, Entry{
			Name:    path.Clean(file.Name),
			Size:    int64(file.UncompressedSize),
			IsDir:   file.FileInfo().IsDir(),
			ModTime: file.Modified,
		})
	}
	return entries
}

func (archive *sevenZipArchive) OpenEntry(name string) (io.ReadCloser, error) {
	if err := ValidateEntryName(name); err != nil {
		return nil, err
	}
	file, ok := archive.files[path.Clean(name)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return file.Open()
}

func (archive *sevenZipArchive) Close() error {
	return archive.reader.Close()
}

type rarArchive struct {
	filePath string
	entries  []Entry
}

func openRAR(filePath string) (*rarArchive, error) {
	reader, err := rardecode.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	archive := &rarArchive{filePath: filePath}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		archive.entries = append(archive.entries, Entry{
			Name:    path.Clean(header.Name),
			Size:    header.UnPackedSize,
			IsDir:   header.IsDir,
			ModTime: header.ModificationTime,
		})
	}
	return archive, nil
}

func (archive *rarArchive) Format() Format {
	return FormatRAR
}

func (archive *rarArchive) Entries() []Entry {
	return append([]Entry(nil), archive.entries...)
}

func (archive *rarArchive) OpenEntry(name string) (io.ReadCloser, error) {
	if err := ValidateEntryName(name); err != nil {
		return nil, err
	}
	cleanedName := path.Clean(name)
	reader, err := rardecode.OpenReader(archive.filePath)
	if err != nil {
		return nil, err
	}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			_ = reader.Close()
			return nil, fs.ErrNotExist
		}
		if err != nil {
			_ = reader.Close()
			return nil, err
		}
		if path.Clean(header.Name) == cleanedName {
			return reader, nil
		}
	}
}

func (archive *rarArchive) Close() error {
	return nil
}

type streamArchive struct {
	filePath string
	format   Format
	entry    Entry
}

func openStream(filePath string, format Format) (*streamArchive, error) {
	extension := path.Ext(filepath.ToSlash(filePath))
	name := strings.TrimSuffix(filepath.Base(filePath), extension)
	return &streamArchive{
		filePath: filePath,
		format:   format,
		entry: Entry{
			Name: name,
			Size: -1,
		},
	}, nil
}

func (archive *streamArchive) Format() Format {
	return archive.format
}

func (archive *streamArchive) Entries() []Entry {
	return []Entry{archive.entry}
}

func (archive *streamArchive) OpenEntry(name string) (io.ReadCloser, error) {
	if path.Clean(name) != archive.entry.Name {
		return nil, fs.ErrNotExist
	}
	file, err := os.Open(archive.filePath)
	if err != nil {
		return nil, err
	}

	var reader io.Reader
	switch archive.format {
	case FormatGzip:
		reader, err = gzip.NewReader(file)
	case FormatBzip2:
		reader = bzip2.NewReader(file)
	case FormatXZ:
		reader, err = xz.NewReader(file)
	default:
		err = fmt.Errorf("unsupported stream format %q", archive.format)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &streamReadCloser{file: file, reader: reader}, nil
}

func (archive *streamArchive) Close() error {
	return nil
}

type streamReadCloser struct {
	file   *os.File
	reader io.Reader
}

func (readCloser *streamReadCloser) Read(buffer []byte) (int, error) {
	return readCloser.reader.Read(buffer)
}

func (readCloser *streamReadCloser) Close() error {
	return readCloser.file.Close()
}
