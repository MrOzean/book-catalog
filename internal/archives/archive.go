package archives

import (
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MrOzean/go-zip-ppmd"
	"github.com/bodgit/sevenzip"
	rardecode "github.com/nwaples/rardecode/v2"
	"github.com/ulikunitz/xz"
)

// ZipMethodPPMd — метод сжатия PPMd (код 98) в ZIP. Стандартный пакет
// archive/zip его не поддерживает: такие записи распаковываются нативным
// декодером github.com/MrOzean/go-zip-ppmd (см. openZIPPPMD).
const ZipMethodPPMd uint16 = 98

// maxPPMdModelMemory — лимит памяти модели PPMd на одну открытую запись
// по умолчанию (128 МБ). Реальные архивы FLibrary/Traum запрашивают
// 128 МБ на запись; размер модели диктуется 2-байтовым блоком свойств
// архива (до 256 МБ), а записи могут открываться конкурентно (HTTP-слой),
// поэтому лимит обязателен. Переопределяется env
// BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB (см. ppmdModelMemoryLimit).
const maxPPMdModelMemory = 128 << 20

// ppmdModelMemoryLimit возвращает лимит памяти модели PPMd в байтах:
// BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB, если задан и валиден, иначе
// maxPPMdModelMemory. Читается на каждый вызов — стоимость одного
// os.Getenv на открытие записи, зато переопределение через env в тестах
// и долгоживущих процессах работает без сюрпризов.
func ppmdModelMemoryLimit() int64 {
	if value := os.Getenv("BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB"); value != "" {
		if megabytes, err := strconv.ParseInt(value, 10, 64); err == nil && megabytes > 0 {
			return megabytes << 20
		}
		logger().Warn("invalid BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB, using default",
			"value", value, "default_mb", maxPPMdModelMemory>>20)
	}
	return maxPPMdModelMemory
}

// ErrUnsupportedCompression — формат/метод сжатия известен, но недоступен
// (например, PPMd restore method 2/freeze, шифрованные записи).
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
	// WalkEntries последовательно обходит записи в порядке хранения,
	// передавая обработчику поток каждой записи. Поток валиден только до
	// возврата обработчика, закрывать его не нужно; необязательно читать
	// поток до конца (остаток будет пропущен). Ошибка обработчика
	// прерывает обход. Для потоковых форматов (RAR) это единственный
	// дешёвый способ прочитать много записей: OpenEntry на каждую запись
	// заново проходит архив с начала, и обход N записей превращается в
	// N полных проходов. Фоновые задачи (enrich) обязаны использовать
	// WalkEntries вместо цикла по OpenEntry.
	WalkEntries(fn func(entry Entry, reader io.Reader) error) error
	// EntrySize возвращает распакованный размер записи и признак того,
	// что он известен (у потоков сжатия без распаковки неизвестен).
	// Имя нормализуется так же, как в OpenEntry.
	EntrySize(name string) (int64, bool)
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
	return DetectFormatHeader(header), nil
}

// DetectFormatHeader определяет формат по первым байтам заголовка
// (минимум 4, типично 8). Используется и для сниффинга потоков, где путь
// к файлу недоступен (см. normalizeBookFile в content).
func DetectFormatHeader(header []byte) Format {
	switch {
	case len(header) >= 4 && string(header[:4]) == "PK\x03\x04":
		return FormatZIP
	case len(header) >= 4 && string(header[:4]) == "PK\x05\x06":
		return FormatZIP
	case len(header) >= 6 && string(header[:6]) == "7z\xbc\xaf'\x1c":
		return FormatSevenZIP
	case len(header) >= 7 && string(header[:7]) == "Rar!\x1a\x07\x00":
		return FormatRAR
	case len(header) >= 8 && string(header[:8]) == "Rar!\x1a\x07\x01\x00":
		return FormatRAR
	case header[0] == 0x1f && header[1] == 0x8b:
		return FormatGzip
	case len(header) >= 3 && string(header[:3]) == "BZh":
		return FormatBzip2
	case len(header) >= 6 && string(header[:6]) == "\xfd7zXZ\x00":
		return FormatXZ
	default:
		return FormatUnknown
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
// очищенному пути для быстрого OpenEntry. Для записей PPMd лениво
// открывается второй хэндл файла с go-zip-ppmd reader — один на архив,
// чтобы не парсить central directory заново на каждую запись.
type zipArchive struct {
	filePath string
	reader   *zip.ReadCloser
	files    map[string]*zip.File

	ppmdOnce   sync.Once
	ppmdFile   *os.File
	ppmdReader *zipppmd.Reader
	ppmdFiles  map[string]*zipppmd.File
	ppmdErr    error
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
		archive.files[normalizeEntryName(file.Name)] = file
	}
	return archive, nil
}

// openPPMdReader лениво открывает go-zip-ppmd reader на отдельном хэндле
// файла и индексирует его записи по имени. Результат кэшируется на время
// жизни архива; хэндл закрывается в Close.
func (archive *zipArchive) openPPMdReader() (*zipppmd.Reader, error) {
	archive.ppmdOnce.Do(func() {
		file, err := os.Open(archive.filePath)
		if err != nil {
			archive.ppmdErr = err
			return
		}
		stat, err := file.Stat()
		if err != nil {
			archive.ppmdErr = err
			_ = file.Close()
			return
		}
		reader, err := zipppmd.NewReader(file, stat.Size(), zipppmd.WithMaxModelMemory(ppmdModelMemoryLimit()))
		if err != nil {
			archive.ppmdErr = fmt.Errorf("open ZIP PPMd reader: %w", err)
			_ = file.Close()
			return
		}
		archive.ppmdFile = file
		archive.ppmdReader = reader
		archive.ppmdFiles = make(map[string]*zipppmd.File, len(reader.File))
		for _, entry := range reader.File {
			archive.ppmdFiles[normalizeEntryName(entry.Name)] = entry
		}
	})
	return archive.ppmdReader, archive.ppmdErr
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
			Name:    normalizeEntryName(file.Name),
			Size:    int64(file.UncompressedSize64),
			IsDir:   file.FileInfo().IsDir(),
			ModTime: file.Modified,
		})
	}
	return entries
}

// OpenEntry открывает поток записи ZIP. Записи с методом сжатия PPMd
// (ZipMethodPPMd), которые стандартный пакет archive/zip не умеет
// распаковывать, читаются нативным Go-декодером go-zip-ppmd (см.
// openZIPPPMD).
func (archive *zipArchive) OpenEntry(name string) (io.ReadCloser, error) {
	name = normalizeEntryName(name)
	if err := ValidateEntryName(name); err != nil {
		return nil, err
	}
	file, ok := archive.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if file.Method == ZipMethodPPMd {
		return archive.openZIPPPMD(file.Name)
	}
	return file.Open()
}

// WalkEntries обходит записи ZIP в порядке central directory, открывая
// и закрывая каждую (записи ZIP независимы, порядок обхода на стоимость
// не влияет; PPMd-записи идут через кэшированный go-zip-ppmd reader).
func (archive *zipArchive) WalkEntries(fn func(entry Entry, reader io.Reader) error) error {
	for _, file := range archive.reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		reader, err := archive.OpenEntry(file.Name)
		if err != nil {
			return err
		}
		walkErr := fn(Entry{
			Name:    normalizeEntryName(file.Name),
			Size:    int64(file.UncompressedSize64),
			IsDir:   false,
			ModTime: file.Modified,
		}, reader)
		closeErr := reader.Close()
		if walkErr != nil {
			return walkErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// EntrySize возвращает распакованный размер записи ZIP по центральному
// каталогу архива.
func (archive *zipArchive) EntrySize(name string) (int64, bool) {
	file, ok := archive.files[normalizeEntryName(name)]
	if !ok {
		return 0, false
	}
	return int64(file.UncompressedSize64), true
}

// Close закрывает ZIP-архив и его файл; go-zip-ppmd reader, если
// открывался, закрывается вместе со своим хэндлом.
func (archive *zipArchive) Close() error {
	if archive.ppmdFile != nil {
		_ = archive.ppmdFile.Close()
	}
	return archive.reader.Close()
}

// openZIPPPMD открывает поток записи ZIP с методом PPMd (98) через
// кэшированный go-zip-ppmd reader (см. openPPMdReader). Ошибки декодера
// (битые свойства PPMd, restore method 2, шифрование, CRC) прокидываются
// как есть; неподдерживаемые методы маппятся вызывающим кодом через
// ErrUnsupportedCompression.
func (archive *zipArchive) openZIPPPMD(entryName string) (io.ReadCloser, error) {
	if _, err := archive.openPPMdReader(); err != nil {
		return nil, err
	}
	entry, ok := archive.ppmdFiles[normalizeEntryName(entryName)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	entryReader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	logger().Debug("zip entry uses PPMd, decoded by go-zip-ppmd", "path", archive.filePath, "entry", entryName)
	return entryReader, nil
}

// sevenZipArchive — 7z-архив через github.com/bodgit/sevenzip (нативный Go,
// без CGO). Поддерживает в том числе solid-архивы: библиотека сама
// управляет цепочкой зависимых сжатых потоков, поэтому интерфейс не
// отличается от ZIP/RAR.
type sevenZipArchive struct {
	reader *sevenzip.ReadCloser
	files  map[string]*sevenzip.File
}

// normalizeEntryName приводит имя записи к каноническому виду: Windows-
// упаковщики (реальные коллекции lib.rus.ec) пишут в 7z пути с обратными
// слэшами, поэтому перед индексацией и поиском они заменяются на "/",
// после чего путь очищается.
func normalizeEntryName(name string) string {
	return path.Clean(strings.ReplaceAll(name, "\\", "/"))
}

// openSevenZIP открывает 7z-архив и индексирует записи по очищенному пути.
func openSevenZIP(filePath string) (*sevenZipArchive, error) {
	reader, err := sevenzip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	archive := &sevenZipArchive{reader: reader, files: make(map[string]*sevenzip.File, len(reader.File))}
	for _, file := range reader.File {
		archive.files[normalizeEntryName(file.Name)] = file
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
			Name:    normalizeEntryName(file.Name),
			Size:    int64(file.UncompressedSize),
			IsDir:   file.FileInfo().IsDir(),
			ModTime: file.Modified,
		})
	}
	return entries
}

// OpenEntry открывает поток записи 7z.
func (archive *sevenZipArchive) OpenEntry(name string) (io.ReadCloser, error) {
	name = normalizeEntryName(name)
	if err := ValidateEntryName(name); err != nil {
		return nil, err
	}
	file, ok := archive.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return file.Open()
}

// WalkEntries обходит записи 7z в порядке архива. Для solid-архивов
// последовательный обход — дешёвый: пул bodgit/sevenzip переиспользует
// недочитанный поток папки, и следующая запись открывается с позиции
// предыдущей без повторной распаковки.
func (archive *sevenZipArchive) WalkEntries(fn func(entry Entry, reader io.Reader) error) error {
	for _, file := range archive.reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		reader, err := archive.OpenEntry(file.Name)
		if err != nil {
			return err
		}
		walkErr := fn(Entry{
			Name:    normalizeEntryName(file.Name),
			Size:    int64(file.UncompressedSize),
			IsDir:   false,
			ModTime: file.Modified,
		}, reader)
		closeErr := reader.Close()
		if walkErr != nil {
			return walkErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// EntrySize возвращает распакованный размер записи 7z по заголовкам архива.
func (archive *sevenZipArchive) EntrySize(name string) (int64, bool) {
	file, ok := archive.files[normalizeEntryName(name)]
	if !ok {
		return 0, false
	}
	return int64(file.UncompressedSize), true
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
			Name:    normalizeEntryName(header.Name),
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
	name = normalizeEntryName(name)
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
		if normalizeEntryName(header.Name) == cleanedName {
			return reader, nil
		}
	}
}

// WalkEntries — один последовательный проход по RAR: записи читаются прямо
// из общего потока rardecode, без повторного открытия файла на каждую
// запись (см. OpenEntry). Непрочитанный обработчиком остаток записи
// rardecode пропускает при переходе к следующей: для обычных архивов это
// seek, для solid — неизбежная распаковка, но однократная на весь обход.
func (archive *rarArchive) WalkEntries(fn func(entry Entry, reader io.Reader) error) error {
	reader, err := rardecode.OpenReader(archive.filePath)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		entry := Entry{
			Name:    normalizeEntryName(header.Name),
			Size:    header.UnPackedSize,
			IsDir:   header.IsDir,
			ModTime: header.ModificationTime,
		}
		if entry.IsDir {
			continue
		}
		if err := fn(entry, reader); err != nil {
			return err
		}
	}
}

// EntrySize ищет запись в списке, собранном при открытии архива.
func (archive *rarArchive) EntrySize(name string) (int64, bool) {
	name = normalizeEntryName(name)
	for _, entry := range archive.entries {
		if entry.Name == name {
			return entry.Size, true
		}
	}
	return 0, false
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

// WalkEntries обходит единственную запись потока сжатия.
func (archive *streamArchive) WalkEntries(fn func(entry Entry, reader io.Reader) error) error {
	reader, err := archive.OpenEntry(archive.entry.Name)
	if err != nil {
		return err
	}
	walkErr := fn(archive.entry, reader)
	closeErr := reader.Close()
	if walkErr != nil {
		return walkErr
	}
	return closeErr
}

// EntrySize потока сжатия без распаковки неизвестен.
func (archive *streamArchive) EntrySize(string) (int64, bool) {
	return 0, false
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
