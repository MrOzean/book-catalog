package content

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/imgconvert"
)

// nested.go — распознавание «двойной упаковки» книг. Коллекции lib.rus.ec
// хранят epub-записи внутри больших 7z как вложенные 7z-архивы с уже
// распакованным деревом EPUB (экономия на solid-сжатии), из-за чего
// формально запись «NNNNNN.epub» не является валидным EPUB — по спецификации
// OCF контейнер EPUB обязан быть ZIP-архивом. Картинки при этом часто лежат
// отдельно от дерева — по FLibrary-конвенции в sidecar-архивах рядом с
// книжными: covers/<архив>.zip#<FILE> и images/<архив>.zip#<FILE>/<n>, а
// маппинг «путь в EPUB → номер записи» дан в FLibraryImageIndex.json в корне
// вложенного архива. normalizeBookFile сниффит заголовок потока и прозрачно
// возвращает настоящее содержимое книги:
//
//   - потоки gzip/bzip2/xz — декодируются во временный файл;
//   - zip/7z/rar с единственной книжной записью (.fb2/.epub) внутри —
//     она извлекается во временный файл;
//   - 7z/rar с деревом EPUB внутри — перепаковывается во валидный
//     EPUB-zip (mimetype первой записью без сжатия, см. repackEPUBTree),
//     недостающие картинки подтягиваются из sidecar-архивов.
//
// Обычные книги (и настоящие EPUB-zip) проходят без изменений: прочитанные
// для сниффинга байты возвращаются в поток через io.MultiReader, временные
// файлы не создаются. Все временные файлы удаляются закрытием потока
// (tempFileHandle).

// sniffLen — сколько первых байт читается для определения формата
// (см. archives.DetectFormatHeader).
const sniffLen = 8

// maxSidecarImageBytes ограничивает размер одной картинки, подтягиваемой
// из sidecar-архива при перепаковке EPUB (защита от деформации архивов).
const maxSidecarImageBytes = 64 << 20

// bookLocation — где лежит книга: корень библиотеки и локатор записи.
// Нужен для поиска sidecar-архивов covers/images при перепаковке.
type bookLocation struct {
	rootPath    string
	coversPath  string // настройка библиотеки; пусто — конвенция covers/ рядом с архивами
	archivePath string // путь книжного архива относительно rootPath; "" для plain файлов
	innerPath   string // путь записи внутри архива
}

// normalizeBookFile раскрывает вложенную упаковку книги. format — формат
// media-файла из каталога ("fb2"/"epub"); иные форматы не трогаем. Долгие
// операции (распаковка по сети, перепаковка, транскодинг) привязаны к
// контексту запроса: при обрыве соединения работа прекращается, чтобы
// быстрая навигация по каталогу не копила фоновую распаковку.
func normalizeBookFile(ctx context.Context, opened File, format string, loc bookLocation) (File, error) {
	if format != "fb2" && format != "epub" {
		return opened, nil
	}
	head, fromStream, err := peekHead(opened)
	if err != nil {
		// Поток не читается — оставляем как есть; ошибка всплывёт
		// у вызывающего кода с исходным контекстом.
		logger().Debug("book head sniff failed", "name", opened.Name, "error", err)
		return opened, nil
	}
	kind := archives.DetectFormatHeader(head)
	nested := false
	switch kind {
	case archives.FormatSevenZIP, archives.FormatRAR:
		nested = true
	case archives.FormatGzip, archives.FormatBzip2, archives.FormatXZ:
		nested = true
	case archives.FormatZIP:
		// EPUB сам является zip-контейнером; вложенность возможна только
		// для fb2, завёрнутого в zip-обёртку с книжной записью внутри.
		nested = format == "fb2"
	}
	if !nested {
		if fromStream {
			// Возвращаем прочитанные байты в поток; закрытие обязано
			// дойти до исходного ReadCloser (он держит архив открытым).
			opened.Reader = &restoredHeadReader{
				Reader: io.MultiReader(bytes.NewReader(head), opened.Reader),
				closer: opened.Reader,
			}
		}
		return opened, nil
	}

	logger().Debug("nested book container detected, unpacking",
		"name", opened.Name, "format", format, "container", string(kind))

	spool, err := spoolBook(ctx, opened, head, fromStream)
	if err != nil {
		return File{}, err
	}
	temps := []string{spool.Name()}

	nestedArchive, err := archives.Open(spool.Name())
	if err != nil {
		cleanupTemps(temps)
		return File{}, fmt.Errorf("open nested container of %q: %w", opened.Name, err)
	}
	defer nestedArchive.Close()

	// 1) Обёртка с единственной книжной записью подходящего формата.
	if entry, ok := singleBookEntry(nestedArchive.Entries(), format); ok {
		return extractNestedEntry(ctx, opened, nestedArchive, entry, temps)
	}

	// 2) Дерево EPUB внутри 7z/rar — перепаковка в валидный EPUB-zip.
	if format == "epub" && (kind == archives.FormatSevenZIP || kind == archives.FormatRAR) {
		return repackEPUBTree(ctx, opened, nestedArchive, temps, loc)
	}

	// 3) Потоковое сжатие (gzip/bzip2/xz) — единственная запись-распаковка.
	if kind == archives.FormatGzip || kind == archives.FormatBzip2 || kind == archives.FormatXZ {
		entries := nestedArchive.Entries()
		if len(entries) == 1 {
			return extractNestedEntry(ctx, opened, nestedArchive, entries[0], temps)
		}
	}

	// Книгу во вложенном контейнере не нашли: отдаём исходные байты
	// (spool-файл — seekable-замена потоку), дальнейшие ошибки остаются
	// на вызывающем коде.
	result, err := os.Open(spool.Name())
	if err != nil {
		cleanupTemps(temps)
		return File{}, err
	}
	return tempResultFile(opened, result, temps)
}

// peekHead читает первые sniffLen байт потока книги. Для обычных файлов
// (ReaderAt) читает мимо потока через ReadAt, иначе — из потока, и тогда
// возвращает fromStream=true (прочитанные байты нужно вернуть вызывающему
// через io.MultiReader).
func peekHead(opened File) (head []byte, fromStream bool, err error) {
	buffer := make([]byte, sniffLen)
	if opened.ReaderAt != nil {
		n, err := opened.ReaderAt.ReadAt(buffer, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		return buffer[:n], false, nil
	}
	n, err := io.ReadFull(opened.Reader, buffer)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false, err
	}
	return buffer[:n], true, nil
}

// spoolBook сбрасывает поток книги во временный файл (вложенный контейнер
// требует произвольного доступа). Исходный поток закрывается. Чтение
// привязано к контексту: обрыв соединения останавливает распаковку.
func spoolBook(ctx context.Context, opened File, head []byte, fromStream bool) (*os.File, error) {
	temp, err := os.CreateTemp("", "bookcatalog-nested-*")
	if err != nil {
		return nil, err
	}
	var source io.Reader = opened.Reader
	if fromStream {
		source = io.MultiReader(bytes.NewReader(head), opened.Reader)
	}
	if _, err := io.Copy(temp, &ctxReader{ctx: ctx, reader: source}); err != nil {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
		_ = opened.Reader.Close()
		return nil, fmt.Errorf("spool nested container %q: %w", opened.Name, err)
	}
	_ = opened.Reader.Close()
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
		return nil, err
	}
	return temp, nil
}

// ctxReader обрывает чтение, когда контекст запроса отменён.
type ctxReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read читает из исходного потока, пока контекст жив.
func (reader *ctxReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

// singleBookEntry ищет ровно одну файловую запись с расширением формата
// (.fb2/.epub) — признак обёртки «архив с одной книгой внутри».
func singleBookEntry(entries []archives.Entry, format string) (archives.Entry, bool) {
	var found archives.Entry
	count := 0
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		if strings.EqualFold(strings.TrimPrefix(path.Ext(entry.Name), "."), format) {
			found = entry
			count++
		}
	}
	return found, count == 1
}

// extractNestedEntry копирует запись вложенного контейнера во временный
// файл и возвращает его как поток книги.
func extractNestedEntry(
	ctx context.Context,
	opened File,
	nestedArchive archives.Archive,
	entry archives.Entry,
	temps []string,
) (File, error) {
	reader, err := nestedArchive.OpenEntry(entry.Name)
	if err != nil {
		cleanupTemps(temps)
		return File{}, fmt.Errorf("open nested entry %q of %q: %w", entry.Name, opened.Name, err)
	}
	result, err := os.CreateTemp("", "bookcatalog-book-*")
	if err != nil {
		_ = reader.Close()
		cleanupTemps(temps)
		return File{}, err
	}
	if _, err := io.Copy(result, &ctxReader{ctx: ctx, reader: reader}); err != nil {
		_ = reader.Close()
		_ = result.Close()
		cleanupTemps(temps)
		_ = os.Remove(result.Name())
		return File{}, fmt.Errorf("extract nested entry %q of %q: %w", entry.Name, opened.Name, err)
	}
	_ = reader.Close()
	if _, err := result.Seek(0, io.SeekStart); err != nil {
		_ = result.Close()
		cleanupTemps(temps)
		_ = os.Remove(result.Name())
		return File{}, err
	}
	return tempResultFile(opened, result, append(temps, result.Name()))
}

// epubMediaType — содержимое обязательной записи mimetype валидного EPUB.
const epubMediaType = "application/epub+zip"

// repackEPUBTree собирает валидный EPUB-zip из дерева EPUB внутри вложенного
// 7z/rar (коллекции lib.rus.ec). Корнем EPUB считается директория записи
// mimetype (типично «NNNNNN/»); посторонние файлы вне корня (например
// FLibraryImageIndex.json) не попадают в zip. Запись mimetype идёт первой
// без сжатия — так требует спецификация OCF. Картинки, отсутствующие
// в дереве, но перечисленные в FLibraryImageIndex.json, подтягиваются
// из sidecar-архивов библиотеки (см. sidecarSource).
func repackEPUBTree(
	ctx context.Context,
	opened File,
	nestedArchive archives.Archive,
	temps []string,
	loc bookLocation,
) (File, error) {
	entries := nestedArchive.Entries()
	if err := ctx.Err(); err != nil {
		cleanupTemps(temps)
		return File{}, err
	}
	epubRoot := detectEPUBRoot(entries)

	result, err := os.CreateTemp("", "bookcatalog-epub-*")
	if err != nil {
		cleanupTemps(temps)
		return File{}, err
	}
	zipWriter := zip.NewWriter(result)
	written := make(map[string]bool)

	fail := func(err error) (File, error) {
		_ = zipWriter.Close()
		finishFailedRepack(result, temps)
		return File{}, err
	}

	// mimetype — первая запись, без сжатия.
	mimetypePath := "mimetype"
	if epubRoot != "" {
		mimetypePath = epubRoot + "/mimetype"
	}
	mimetypeWritten := false
	for _, entry := range entries {
		if entry.IsDir || entry.Name != mimetypePath {
			continue
		}
		data, err := readNestedEntry(nestedArchive, entry.Name, opened.Name)
		if err != nil {
			return fail(err)
		}
		if strings.TrimSpace(string(data)) != epubMediaType {
			logger().Debug("unexpected EPUB mimetype content, replacing",
				"name", opened.Name, "content", strings.TrimSpace(string(data)))
			data = []byte(epubMediaType)
		}
		if err := writeZipEntry(zipWriter, "mimetype", entry.ModTime, zip.Store, data); err != nil {
			return fail(err)
		}
		mimetypeWritten = true
		written["mimetype"] = true
		break
	}
	if !mimetypeWritten {
		// Дерево без mimetype — синтезируем обязательную запись.
		if err := writeZipEntry(zipWriter, "mimetype", timeZero(), zip.Store, []byte(epubMediaType)); err != nil {
			return fail(err)
		}
		written["mimetype"] = true
	}

	// Остальные файлы дерева — со сжатием. Изображения буферизуем целиком:
	// внутри дерева epub встречается и сам JPEG XL (под именами .jpg), его
	// транскодируем в JPEG. Имя записи сохраняем неизменным — на него
	// ссылается OPF-манифест. Изображения крупнее лимита пропускаются
	// (книга без картинки лучше обрезанной).
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		// Быстрая навигация: клиент ушёл — не тащим остаток дерева
		// по сети и не перекодируем впустую.
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		relative := entry.Name
		if epubRoot != "" {
			if !strings.HasPrefix(entry.Name, epubRoot+"/") {
				continue
			}
			relative = strings.TrimPrefix(entry.Name, epubRoot+"/")
		}
		if relative == "mimetype" || !safeEPUBRelativePath(relative) {
			continue
		}
		reader, err := nestedArchive.OpenEntry(entry.Name)
		if err != nil {
			return fail(fmt.Errorf("open nested entry %q of %q: %w", entry.Name, opened.Name, err))
		}
		err = copyTreeEntry(ctx, zipWriter, relative, entry.ModTime, reader)
		_ = reader.Close()
		if err != nil {
			return fail(fmt.Errorf("repack nested entry %q of %q: %w", relative, opened.Name, err))
		}
		written[relative] = true
	}

	// Картинки из sidecar-архивов (covers/images) — то, что выдрано
	// из дерева коллекцией и лежит отдельно.
	if err := attachSidecarImages(ctx, zipWriter, nestedArchive, written, loc, opened.Name); err != nil {
		return fail(err)
	}

	if err := zipWriter.Close(); err != nil {
		finishFailedRepack(result, temps)
		return File{}, err
	}
	if _, err := result.Seek(0, io.SeekStart); err != nil {
		finishFailedRepack(result, temps)
		return File{}, err
	}
	return tempResultFile(opened, result, append(temps, result.Name()))
}

// detectEPUBRoot определяет корень EPUB-дерева внутри вложенного архива.
// Надёжный признак OCF — расположение META-INF/container.xml; если его нет,
// fallback на каталог записи mimetype. Ориентироваться только на mimetype
// нельзя: в коллекции Traum mimetype лежит в корне архива, а сам EPUB —
// в подпапке, и перепаковка с корнем "" давала невалидный EPUB.
func detectEPUBRoot(entries []archives.Entry) string {
	mimetypeDir := ""
	mimetypeFound := false
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		if path.Base(entry.Name) == "container.xml" && path.Base(path.Dir(entry.Name)) == "META-INF" {
			if root := path.Dir(path.Dir(entry.Name)); root != "." {
				return root
			}
			return ""
		}
		if !mimetypeFound && path.Base(entry.Name) == "mimetype" {
			mimetypeFound = true
			mimetypeDir = path.Dir(entry.Name)
		}
	}
	if mimetypeDir == "." {
		return ""
	}
	return mimetypeDir
}

// timeZero возвращает нулевое время для синтезированных записей:
// детерминированный вывод независимо от часового пояса процесса.
func timeZero() (zero time.Time) { return zero }

// safeEPUBRelativePath проверяет, что относительный путь записи EPUB
// безопасен: не пуст, не выходит за пределы корня.
func safeEPUBRelativePath(relative string) bool {
	return relative != "" && relative != "." && relative != ".." &&
		!strings.HasPrefix(relative, "../")
}

// writeZipEntry пишет в zipWriter запись с уже готовыми данными.
func writeZipEntry(
	zipWriter *zip.Writer,
	name string,
	modified time.Time,
	method uint16,
	data []byte,
) error {
	header := &zip.FileHeader{Name: name, Method: method, Modified: modified}
	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = writer.Write(data)
	return err
}

// imageLikeExtensions — расширения записей, которые буферизуются при
// перепаковке дерева ради sniffing'а (транскодинг JXL внутри epub).
var imageLikeExtensions = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".gif":  true,
	".webp": true,
	".bmp":  true,
	".avif": true,
	".heic": true,
	".jxl":  true,
	".svg":  true,
}

// copyTreeEntry копирует запись дерева в перепаковываемый EPUB. Изображения
// читаются целиком: JPEG XL/HEIC транскодируются в JPEG (под именами .jpg
// они лежат и внутри дерева), иные форматы проходят без изменений.
// Неизображения и записи крупнее лимита копируются потоково как есть.
// Чтение привязано к контексту запроса.
func copyTreeEntry(ctx context.Context, zipWriter *zip.Writer, name string, modified time.Time, reader io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !imageLikeExtensions[strings.ToLower(path.Ext(name))] {
		return copyZipEntry(zipWriter, name, modified, &ctxReader{ctx: ctx, reader: reader})
	}
	data, err := io.ReadAll(io.LimitReader(&ctxReader{ctx: ctx, reader: reader}, maxSidecarImageBytes+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > maxSidecarImageBytes {
		// Крупная запись: байты уже прочитаны частично, потоковый откат
		// невозможен. Пропускаем изображение: книга без картинки лучше,
		// чем обрезанная.
		logger().Debug("tree image exceeds limit, skipping", "entry", name)
		return nil
	}
	if imgconvert.NeedsTranscode(data) {
		converted, err := imgconvert.TranscodeToJPEG(data)
		if err != nil {
			logger().Debug("tree image transcode failed, keeping original",
				"entry", name, "error", err)
		} else {
			data = converted
		}
	}
	return writeZipEntry(zipWriter, name, modified, zip.Deflate, data)
}

// copyZipEntry потоково копирует запись вложенного архива в zipWriter.
func copyZipEntry(zipWriter *zip.Writer, name string, modified time.Time, reader io.Reader) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified}
	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, reader)
	return err
}

// readNestedEntry читает запись вложенного контейнера целиком (только для
// мелких служебных файлов вроде mimetype и индексов).
func readNestedEntry(nestedArchive archives.Archive, name, bookName string) ([]byte, error) {
	reader, err := nestedArchive.OpenEntry(name)
	if err != nil {
		return nil, fmt.Errorf("open nested entry %q of %q: %w", name, bookName, err)
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, 1<<20))
}

// finishFailedRepack закрывает и удаляет результат неудачной перепаковки
// вместе с исходным spool-файлом.
func finishFailedRepack(result *os.File, temps []string) {
	_ = result.Close()
	temps = append(temps, result.Name())
	cleanupTemps(temps)
}

// tempResultFile оформляет временный файл с раскрытой книгой как File:
// seekable/ReaderAt, размер из stat, закрытие удаляет все temporaries.
func tempResultFile(opened File, result *os.File, temps []string) (File, error) {
	info, err := result.Stat()
	if err != nil {
		_ = result.Close()
		cleanupTemps(temps)
		return File{}, err
	}
	handle := &tempFileHandle{File: result, temps: temps}
	return File{
		Reader:   handle,
		Seeker:   result,
		ReaderAt: result,
		Name:     opened.Name,
		Format:   opened.Format,
		Size:     info.Size(),
		ModTime:  opened.ModTime,
	}, nil
}

// tempFileHandle — временный файл книги, удаляемый при закрытии вместе
// со всеми промежуточными temporaries (spool исходного потока).
type tempFileHandle struct {
	*os.File
	temps []string
}

// Close закрывает файл и удаляет временные файлы распаковки.
func (handle *tempFileHandle) Close() error {
	err := handle.File.Close()
	cleanupTemps(handle.temps)
	return err
}

// restoredHeadReader возвращает в поток байты, прочитанные сниффингом
// заголовка; Close проксируется исходному ReadCloser (запись архива),
// чтобы его ресурсы освобождались штатно.
type restoredHeadReader struct {
	io.Reader
	closer io.Closer
}

// Close закрывает исходный поток книги.
func (reader *restoredHeadReader) Close() error { return reader.closer.Close() }

// cleanupTemps удаляет временные файлы; вызывается на всех путях выхода.
func cleanupTemps(temps []string) {
	for _, name := range temps {
		_ = os.Remove(name)
	}
}

// sidecarIndexName — файл маппинга «путь в EPUB → запись sidecar-архива»
// в корне вложенного архива коллекции.
const sidecarIndexName = "FLibraryImageIndex.json"

// imageIndexRef — одна запись FLibraryImageIndex.json: id — путь картинки
// относительно корня EPUB, num — номер записи в sidecar (—1 — обложка
// в covers/, иначе images/<FILE>/<num>).
type imageIndexRef struct {
	ID  string `json:"id"`
	Num int    `json:"num"`
}

// attachSidecarImages дописывает в перепаковываемый EPUB картинки, которых
// нет в дереве, но которые перечислены в FLibraryImageIndex.json. Ошибки
// чтения sidecar-архивов не прерывают перепаковку: книга остаётся читаемой,
// проблема уходит в лог.
func attachSidecarImages(
	ctx context.Context,
	zipWriter *zip.Writer,
	nestedArchive archives.Archive,
	written map[string]bool,
	loc bookLocation,
	bookName string,
) error {
	if loc.archivePath == "" || loc.innerPath == "" {
		return nil
	}
	data, err := readNestedEntry(nestedArchive, sidecarIndexName, bookName)
	if err != nil {
		// Индекса нет — sidecar не подключён, дерево самодостаточно.
		return nil
	}
	var refs []imageIndexRef
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &refs); err != nil {
		logger().Debug("invalid sidecar image index, skipping",
			"name", bookName, "error", err)
		return nil
	}
	source := &sidecarSource{loc: loc}
	defer source.Close()
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, ok := cleanSidecarID(ref.ID)
		if !ok || written[relative] {
			continue
		}
		image, err := source.read(ref.Num)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				logger().Debug("sidecar image missing, skipping",
					"name", bookName, "id", ref.ID, "num", ref.Num)
			} else {
				logger().Debug("sidecar image unreadable, skipping",
					"name", bookName, "id", ref.ID, "num", ref.Num, "error", err)
			}
			continue
		}
		// Зеркала пережимают иллюстрации в JPEG XL/HEIC под именами .jpg:
		// перекодируем, иначе скачанный EPUB получит картинки, которые
		// не откроет ни один ридер.
		if imgconvert.NeedsTranscode(image) {
			converted, err := imgconvert.TranscodeToJPEG(image)
			if err != nil {
				logger().Debug("sidecar image transcode failed, skipping",
					"name", bookName, "id", ref.ID, "error", err)
				continue
			}
			image = converted
		}
		if err := writeZipEntry(zipWriter, relative, timeZero(), zip.Deflate, image); err != nil {
			return err
		}
		written[relative] = true
	}
	return nil
}

// cleanSidecarID нормализует id картинки из индекса в безопасный путь
// записи EPUB (относительный, без выхода за пределы корня).
func cleanSidecarID(id string) (string, bool) {
	id = strings.TrimSpace(strings.ReplaceAll(id, "\\", "/"))
	if id == "" || strings.HasPrefix(id, "/") {
		return "", false
	}
	cleaned := path.Clean(id)
	if !safeEPUBRelativePath(cleaned) {
		return "", false
	}
	return cleaned, true
}

// sidecarSource — ленивый доступ к FLibrary sidecar-архивам библиотеки:
// covers/<база архива>.zip (запись <FILE>) и images/<база архива>.zip
// (запись <FILE>/<num>). Папка covers берётся из настройки библиотеки,
// при её отсутствии — конвенция «covers» рядом с книжными архивами;
// images — соседняя папка с covers.
type sidecarSource struct {
	loc         bookLocation
	covers      archives.Archive
	images      archives.Archive
	coversErr   error
	imagesErr   error
	coversTried bool
	imagesTried bool
}

// read возвращает данные картинки: num < 0 — обложка из covers/, иначе
// иллюстрация images/<FILE>/<num>.
func (source *sidecarSource) read(num int) ([]byte, error) {
	if num < 0 {
		archive, err := source.coversArchive()
		if err != nil {
			return nil, err
		}
		return readSidecarEntry(archive, source.fileKey())
	}
	archive, err := source.imagesArchive()
	if err != nil {
		return nil, err
	}
	return readSidecarEntry(archive, source.fileKey()+"/"+strconv.Itoa(num))
}

// fileKey — ключ записи sidecar: внутренний путь книги без расширения.
func (source *sidecarSource) fileKey() string {
	base := path.Base(filepath.ToSlash(source.loc.innerPath))
	return strings.TrimSuffix(base, path.Ext(base))
}

// archiveBase — база имени книжного архива без расширения.
func (source *sidecarSource) archiveBase() string {
	base := path.Base(filepath.ToSlash(source.loc.archivePath))
	return strings.TrimSuffix(base, path.Ext(base))
}

// coversDir возвращает абсолютный путь к папке sidecar-обложек.
func (source *sidecarSource) coversDir() (string, error) {
	if source.loc.coversPath == "" {
		return filepath.Join(source.loc.rootPath, "covers"), nil
	}
	joined, err := safeJoin(source.loc.rootPath, source.loc.coversPath)
	if err != nil {
		return "", err
	}
	return joined, nil
}

// imagesDir — папка иллюстраций: соседка папки covers (конвенция FLibrary).
func (source *sidecarSource) imagesDir() (string, error) {
	coversDir, err := source.coversDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(coversDir), "images"), nil
}

// coversArchive лениво открывает covers/<база>.zip (попытка одна,
// неудача запоминается, чтобы не дёргать диск на каждую картинку).
func (source *sidecarSource) coversArchive() (archives.Archive, error) {
	if source.coversTried {
		return source.covers, source.coversErr
	}
	source.coversTried = true
	dir, err := source.coversDir()
	if err != nil {
		source.coversErr = err
		return nil, err
	}
	source.covers, source.coversErr = archives.Open(filepath.Join(dir, source.archiveBase()+".zip"))
	if source.coversErr != nil {
		source.coversErr = os.ErrNotExist
		return nil, source.coversErr
	}
	return source.covers, nil
}

// imagesArchive лениво открывает images/<база>.zip.
func (source *sidecarSource) imagesArchive() (archives.Archive, error) {
	if source.imagesTried {
		return source.images, source.imagesErr
	}
	source.imagesTried = true
	dir, err := source.imagesDir()
	if err != nil {
		source.imagesErr = err
		return nil, err
	}
	source.images, source.imagesErr = archives.Open(filepath.Join(dir, source.archiveBase()+".zip"))
	if source.imagesErr != nil {
		source.imagesErr = os.ErrNotExist
		return nil, source.imagesErr
	}
	return source.images, nil
}

// Close закрывает открытые sidecar-архивы.
func (source *sidecarSource) Close() {
	if source.covers != nil {
		_ = source.covers.Close()
	}
	if source.images != nil {
		_ = source.images.Close()
	}
}

// readSidecarEntry читает запись sidecar-архива с лимитом размера.
func readSidecarEntry(archive archives.Archive, name string) ([]byte, error) {
	reader, err := archive.OpenEntry(name)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxSidecarImageBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSidecarImageBytes {
		return nil, fmt.Errorf("sidecar entry %q exceeds %d bytes", name, maxSidecarImageBytes)
	}
	return data, nil
}
