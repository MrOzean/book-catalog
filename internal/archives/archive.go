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
	"log/slog"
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

// ZipMethodPPMd — метод сжатия PPMd (код 98) в ZIP. Стандартный пакет
// archive/zip его не поддерживает: такие записи отдаются внешнему 7z.
const ZipMethodPPMd uint16 = 98

// ErrUnsupportedCompression — формат/метод сжатия известен, но в Go
// недоступен и внешний архиватор выключен или не найден.
var ErrUnsupportedCompression = errors.New("unsupported compression method")

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "archives") }

// Format — формат архива/потока сжатия, определённый по magic bytes.
type Format string

// Поддерживаемые форматы архивов и потоков сжатия.
const (
	FormatZIP      Format = "zip"
	FormatSevenZIP Format = "7z"
	FormatRAR      Format = "rar"
	FormatGzip     Format = "gzip"
	FormatBzip2    Format = "bzip2"
	FormatXZ       Format = "xz"
	FormatUnknown  Format = "unknown"
)

// Entry — одна запись архива: очищенный путь, размер, признак каталога
// и время модификации.
type Entry struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime time.Time
}

// Archive — абстракция над ZIP/7z/RAR и потоками сжатия (gzip/bzip2/xz).
// Записи читаются по имени; формат определяется DetectFormat при открытии.
type Archive interface {
	Format() Format
	Entries() []Entry
	OpenEntry(name string) (io.ReadCloser, error)
	Close() error
}

// DetectFormat определяет формат файла по magic bytes первых 8 байт.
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

// Open открывает архив по пути: формат определяется по magic bytes,
// затем выбирается реализация. Открытие логгируется на Debug (path,
// format) — это горячий путь выдачи, Info запрещён.
func Open(filePath string) (Archive, error) {
	format, err := DetectFormat(filePath)
	if err != nil {
		return nil, err
	}

	var archive Archive
	switch format {
	case FormatZIP:
		archive, err = openZIP(filePath)
	case FormatSevenZIP:
		archive, err = openSevenZIP(filePath)
	case FormatRAR:
		archive, err = openRAR(filePath)
	case FormatGzip, FormatBzip2, FormatXZ:
		archive, err = openStream(filePath, format)
	default:
		return nil, fmt.Errorf("unsupported archive format: %s", filePath)
	}
	if err != nil {
		return nil, err
	}
	logger().Debug("archive opened", "path", filePath, "format", string(format))
	return archive, nil
}

// ValidateEntryName отклоняет пустые, абсолютные пути, обратные слэши и
// пути, выходящие за пределы архива (traversal-защита).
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

// zipArchive — ZIP-архив через archive/zip: записи индексируются по
// очищенному пути для быстрого OpenEntry.
type zipArchive struct {
	filePath string
	reader   *zip.ReadCloser
	files    map[string]*zip.File
}

// openZIP открывает ZIP-архив и индексирует записи по очищенному пути.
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

// Format возвращает формат архива (zip).
func (archive *zipArchive) Format() Format {
	return FormatZIP
}

// Entries возвращает список записей архива.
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

// OpenEntry открывает поток записи ZIP. Записи с методом сжатия PPMd
// (ZipMethodPPMd), которые стандартный пакет archive/zip не умеет
// распаковывать, отдаются внешнему 7z (см. openExternal7z).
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

// Close закрывает ZIP-архив и его файл.
func (archive *zipArchive) Close() error {
	return archive.reader.Close()
}

// openExternal7z извлекает одну запись через внешний бинарник 7z
// ("7z x -so": распаковка в stdout без запросов и индикатора прогресса).
// Используется для ZIP с PPMd: Go-реализации PPMd в проекте нет, а менять
// сами архивы библиотек нельзя. Можно полностью отключить через env
// BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS=1 — тогда запись вернёт
// ErrUnsupportedCompression.
func openExternal7z(archivePath string, entryName string) (io.ReadCloser, error) {
	if os.Getenv("BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS") == "1" {
		return nil, fmt.Errorf("%w: ZIP PPMd (method %d)", ErrUnsupportedCompression, ZipMethodPPMd)
	}

	commandName, err := lookupExternal7z()
	if err != nil {
		return nil, fmt.Errorf("%w: ZIP PPMd and external 7z is unavailable: %v", ErrUnsupportedCompression, err)
	}

	// Fallback на внешний процесс: логгируем, чтобы при проблемах с
	// производительностью было видно, какие архивы требуют 7z.
	logger().Warn("zip entry uses PPMd, delegating to external 7z", "path", archivePath, "entry", entryName)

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

// lookupExternal7z ищет бинарник 7z в PATH по списку известных имён
// (7z — Windows/Linux, 7zz — macOS Homebrew, 7za — standalone-сборка).
func lookupExternal7z() (string, error) {
	for _, candidate := range []string{"7z", "7zz", "7za"} {
		path, err := exec.LookPath(candidate)
		if err == nil {
			return path, nil
		}
	}
	return "", errors.New("7z, 7zz or 7za not found in PATH")
}

// external7zReadCloser — stdout запущенного 7z; Close дожидается завершения
// процесса и подмешивает stderr в ошибку, чтобы диагностика 7z не терялась.
type external7zReadCloser struct {
	command *exec.Cmd
	stdout  io.ReadCloser
	stderr  *bytes.Buffer
}

// Read читает распакованные данные из stdout процесса 7z.
func (readCloser *external7zReadCloser) Read(buffer []byte) (int, error) {
	return readCloser.stdout.Read(buffer)
}

// Close закрывает stdout и дожидается завершения 7z; ненулевой код выхода
// превращается в ошибку с текстом stderr.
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

// sevenZipArchive — 7z-архив через github.com/bodgit/sevenzip (нативный Go,
// без CGO). Поддерживает в том числе solid-архивы: библиотека сама
// управляет цепочкой зависимых сжатых потоков, поэтому интерфейс не
// отличается от ZIP/RAR.
type sevenZipArchive struct {
	reader *sevenzip.ReadCloser
	files  map[string]*sevenzip.File
}

// openSevenZIP открывает 7z-архив и индексирует записи по очищенному пути.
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

// Format возвращает формат архива (7z).
func (archive *sevenZipArchive) Format() Format {
	return FormatSevenZIP
}

// Entries возвращает список записей архива.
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

// OpenEntry открывает поток записи 7z.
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

// Close закрывает 7z-архив и его файл.
func (archive *sevenZipArchive) Close() error {
	return archive.reader.Close()
}

// rarArchive — RAR-архив через github.com/nwaples/rardecode (только чтение).
// Формат потоковый: записи накапливаются при открытии, а каждый OpenEntry
// заново проходит файл до нужной записи — RAR не даёт произвольного доступа.
type rarArchive struct {
	filePath string
	entries  []Entry
}

// openRAR перечисляет записи RAR-архива одним проходом по заголовкам.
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

// Format возвращает формат архива (rar).
func (archive *rarArchive) Format() Format {
	return FormatRAR
}

// Entries возвращает копию списка записей, собранного при открытии.
func (archive *rarArchive) Entries() []Entry {
	return append([]Entry(nil), archive.entries...)
}

// OpenEntry заново открывает файл и последовательно ищет нужную запись:
// rardecode не позволяет обратиться к записи напрямую.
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

// Close не делает ничего: состояние между вызовами OpenEntry не держится.
func (archive *rarArchive) Close() error {
	return nil
}

// streamArchive — потоковое сжатие (gzip/bzip2/xz) как «архив» из одной
// записи с именем файла без расширения. Size неизвестен без распаковки (-1).
type streamArchive struct {
	filePath string
	format   Format
	entry    Entry
}

// openStream создаёт однозаписный архив для потокового формата.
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

// Format возвращает формат потока (gzip/bzip2/xz).
func (archive *streamArchive) Format() Format {
	return archive.format
}

// Entries возвращает единственную запись потока.
func (archive *streamArchive) Entries() []Entry {
	return []Entry{archive.entry}
}

// OpenEntry открывает поток распаковки; читать можно только запись
// с именем, совпадающим с именем файла.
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

// Close не делает ничего: ресурсы освобождаются закрытием потока записи.
func (archive *streamArchive) Close() error {
	return nil
}

// streamReadCloser связывает файл с потоком распаковки: закрытие записи
// закрывает и исходный файл.
type streamReadCloser struct {
	file   *os.File
	reader io.Reader
}

// Read читает распакованные данные.
func (readCloser *streamReadCloser) Read(buffer []byte) (int, error) {
	return readCloser.reader.Read(buffer)
}

// Close закрывает исходный файл потока.
func (readCloser *streamReadCloser) Close() error {
	return readCloser.file.Close()
}
