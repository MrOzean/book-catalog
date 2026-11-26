package importing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// INPXScanSummary дополняет результат INPX-сканирования счётчиками,
// которые не являются ни импортированными записями, ни проблемами.
type INPXScanSummary struct {
	// Skipped — записи, намеренно пропущенные сканером (DEL=1, фильтр форматов).
	Skipped int
}

// inpxArchiveRef — найденный в корне библиотеки книжный архив (.7z/.zip):
// относительный путь для локатора и характеристики для media-файла.
type inpxArchiveRef struct {
	relativePath  string
	containerKind string
	size          int64
	mtime         time.Time
}

// OSINPXScanner разбирает каталог .inpx и публикует записи через общий
// контракт сканирования. Корень библиотеки индексируется по именам
// архивных файлов (.7z, .zip), поэтому сами архивы во время импорта
// не открываются: записи со ссылками на отсутствующие архивы импортируются
// с availability="missing".
type OSINPXScanner struct{}

// Scan открывает .inpx-архив, определяет структуру полей, индексирует
// книжные архивы корня библиотеки и публикует записи всех .inp. Возвращает
// сводку с числом намеренно пропущенных записей (DEL=1, фильтр форматов).
func (OSINPXScanner) Scan(
	ctx context.Context,
	catalogPath string,
	rootPath string,
	options catalog.ImportOptions,
	emitPublication func(publication catalog.Publication) error,
	emitIssue func(issue catalog.ScanIssue) error,
) (INPXScanSummary, error) {
	var summary INPXScanSummary
	if strings.TrimSpace(catalogPath) == "" {
		return summary, catalog.ValidationError("INPX catalog path is required")
	}
	if strings.TrimSpace(rootPath) == "" {
		return summary, catalog.ValidationError("library root path is required")
	}

	catalogArchive, err := archives.Open(catalogPath)
	if err != nil {
		return summary, fmt.Errorf("open INPX catalog: %w", err)
	}
	defer catalogArchive.Close()

	scanStartedAt := time.Now()
	imported := 0
	// Оборачиваем колбэк счётчиком: итоговые агрегаты пишем одной строкой
	// после цикла, а не per-record.
	emitCounted := func(publication catalog.Publication) error {
		if err := emitPublication(publication); err != nil {
			return err
		}
		imported++
		return nil
	}

	logger().Debug("INPX scan started",
		"catalog_path", catalogPath,
		"path", rootPath,
		"formats", options.Formats,
	)

	archiveIndex, err := indexLibraryArchives(rootPath)
	if err != nil {
		return summary, err
	}
	logger().Debug("INPX library archives indexed",
		"path", rootPath,
		"count", len(archiveIndex),
	)

	entries := catalogArchive.Entries()
	sort.Slice(entries, func(i, j int) bool {
		priorityI, priorityJ := inpPriority(entries[i].Name), inpPriority(entries[j].Name)
		if priorityI != priorityJ {
			return priorityI < priorityJ
		}
		return entries[i].Name < entries[j].Name
	})

	structure, err := resolveINPXStructure(catalogArchive, entries)
	if err != nil {
		return summary, err
	}

	supportedFormats := make(map[string]struct{}, len(options.Formats))
	for _, format := range options.Formats {
		supportedFormats[strings.ToLower(strings.TrimPrefix(format, "."))] = struct{}{}
	}

	seenKeys := make(map[string]struct{})
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if entry.IsDir || !strings.HasSuffix(entry.Name, ".inp") {
			continue
		}

		archiveBase := strings.TrimSuffix(entry.Name, ".inp")
		archiveRef, archiveFound := lookupArchive(archiveIndex, archiveBase)
		if !archiveFound {
			// Запись дублируется в scan_issues; Warn оставляем, потому что
			// потерянный архив — главный симптом битой раздачи.
			logger().Warn("INPX archive not found under library root",
				"path", entry.Name,
				"archive", archiveBase,
			)
			issueErr := emitIssue(catalog.ScanIssue{
				Path:    entry.Name,
				Code:    string(catalog.ScanIssueCodeArchiveMissing),
				Message: "archive " + archiveBase + ".(7z|zip) not found under library root",
			})
			if issueErr != nil {
				return summary, issueErr
			}
		}

		content, err := readArchiveEntry(catalogArchive, entry.Name)
		if err != nil {
			return summary, fmt.Errorf("read %q: %w", entry.Name, err)
		}
		text := decodeINPXText(content)

		stats, err := scanINPEntries(text, inpScanContext{
			entryName:        entry.Name,
			archiveBase:      archiveBase,
			archiveRef:       archiveRef,
			archiveFound:     archiveFound,
			structure:        structure,
			supportedFormats: supportedFormats,
			seenKeys:         seenKeys,
			emitPublication:  emitCounted,
			emitIssue:        emitIssue,
		})
		summary.Skipped += stats.Skipped
		if err != nil {
			return summary, err
		}
	}

	logger().Info("INPX scan finished",
		"catalog_path", catalogPath,
		"imported", imported,
		"skipped", summary.Skipped,
		"duration", time.Since(scanStartedAt),
	)
	return summary, nil
}

// indexLibraryArchives обходит корень библиотеки и индексирует все .7z/.zip
// по нижнему регистру имени файла (INPX ссылается на архивы только по имени,
// без пути). Одинаковые имена в разных подкаталогах неоднозначны — побеждает
// первый по порядку обхода.
func indexLibraryArchives(rootPath string) (map[string]inpxArchiveRef, error) {
	index := make(map[string]inpxArchiveRef)
	err := filepath.WalkDir(rootPath, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".7z" && ext != ".zip" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relativePath, err := filepath.Rel(rootPath, filePath)
		if err != nil {
			return err
		}
		key := strings.ToLower(entry.Name())
		if _, exists := index[key]; exists {
			// Одинаковые имена архивов в разных подкаталогах неоднозначны:
			// сохраняем первый и оставляем запись в отчёте сканера.
			return nil
		}
		index[key] = inpxArchiveRef{
			relativePath:  filepath.ToSlash(relativePath),
			containerKind: strings.TrimPrefix(ext, "."),
			size:          info.Size(),
			mtime:         info.ModTime().UTC(),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("index library archives under %q: %w", rootPath, err)
	}
	return index, nil
}

// lookupArchive находит архив по базовому имени .inp: INPX не фиксирует
// расширение, поэтому проверяем оба поддерживаемых контейнера.
func lookupArchive(index map[string]inpxArchiveRef, archiveBase string) (inpxArchiveRef, bool) {
	for _, ext := range []string{".7z", ".zip"} {
		if ref, found := index[strings.ToLower(archiveBase+ext)]; found {
			return ref, true
		}
	}
	return inpxArchiveRef{}, false
}

// readArchiveEntry читает запись архива целиком в память; .inp-файлы
// коллекций — единицы мегабайт, поэтому полный буфер допустим.
func readArchiveEntry(archive archives.Archive, name string) ([]byte, error) {
	reader, err := archive.OpenEntry(name)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

// decodeINPXText приводит содержимое .inp/.info к UTF-8. Проверенные корпуса —
// UTF-8 с необязательным BOM (EF BB BF); при невалидной UTF-8 последовательности текст
// считается CP1251 (старые коллекции MyHomeLib/lib.rus.ec).
func decodeINPXText(content []byte) string {
	content = []byte(strings.TrimPrefix(string(content), "\ufeff"))
	if utf8.Valid(content) {
		return string(content)
	}
	decoded, err := charmap.Windows1251.NewDecoder().Bytes(content)
	if err != nil {
		// CP1251 декодирует любые байты; сюда попасть не должны.
		logger().Error("INPX CP1251 decode failed", "error", err)
		return string(content)
	}
	// CP1251-файл встречается только у старых коллекций — фиксируем факт
	// перекодировки, чтобы отличать его от массовой порчи данных.
	logger().Debug("INPX entry decoded from CP1251")
	return string(decoded)
}

// inpxStructure описывает порядок полей .inp. Порядок определяется
// structure.info архива либо определяется по числу полей первой записи.
type inpxStructure struct {
	fields []string
}

// Известные диалекты порядка полей .inp. Flibusta добавляет INSNO
// (порядковый номер внутри архива), старые коллекции lib.rus.ec — без
// YEAR/SOURCELIB. Диалект выбирается по числу полей первой записи, когда
// structure.info в архиве отсутствует.
var (
	inpxFieldFlibusta = []string{
		"AUTHOR", "GENRE", "TITLE", "SERIES", "SERNO", "FILE", "SIZE", "LIBID",
		"DEL", "EXT", "DATE", "INSNO", "LANG", "LIBRATE", "KEYWORDS", "YEAR", "SOURCELIB",
	}
	inpxFieldLibRusEc = []string{
		"AUTHOR", "GENRE", "TITLE", "SERIES", "SERNO", "FILE", "SIZE", "LIBID",
		"DEL", "EXT", "DATE", "LANG", "LIBRATE", "KEYWORDS", "YEAR", "SOURCELIB",
	}
	inpxFieldLibRusEcOld = []string{
		"AUTHOR", "GENRE", "TITLE", "SERIES", "SERNO", "FILE", "SIZE", "LIBID",
		"DEL", "EXT", "DATE", "LANG", "LIBRATE", "KEYWORDS",
	}
)

// resolveINPXStructure определяет порядок полей .inp: сначала ищет
// structure.info в архиве, при его отсутствии угадывает диалект по числу
// полей первой непустой строки первого .inp.
func resolveINPXStructure(archive archives.Archive, entries []archives.Entry) (inpxStructure, error) {
	for _, entry := range entries {
		if entry.IsDir || !strings.HasSuffix(entry.Name, "structure.info") {
			continue
		}
		content, err := readArchiveEntry(archive, entry.Name)
		if err != nil {
			return inpxStructure{}, fmt.Errorf("read structure.info: %w", err)
		}
		fields := make([]string, 0, 24)
		for _, field := range strings.Split(decodeINPXText(content), ";") {
			field = strings.TrimSpace(field)
			if field != "" {
				fields = append(fields, field)
			}
		}
		if len(fields) == 0 {
			return inpxStructure{}, errors.New("structure.info does not contain any fields")
		}
		logger().Debug("INPX structure resolved from structure.info", "fields", len(fields))
		return inpxStructure{fields: fields}, nil
	}

	// structure.info отсутствует (старые коллекции): определяем диалект
	// по числу полей первой непустой строки первого .inp.
	for _, entry := range entries {
		if entry.IsDir || !strings.HasSuffix(entry.Name, ".inp") {
			continue
		}
		content, err := readArchiveEntry(archive, entry.Name)
		if err != nil {
			return inpxStructure{}, fmt.Errorf("read %q: %w", entry.Name, err)
		}
		for _, line := range strings.Split(decodeINPXText(content), "\n") {
			fields := splitINPLine(line)
			if len(fields) == 0 {
				continue
			}
			switch len(fields) {
			case len(inpxFieldFlibusta):
				logger().Debug("INPX structure detected as flibusta dialect", "path", entry.Name)
				return inpxStructure{fields: inpxFieldFlibusta}, nil
			case len(inpxFieldLibRusEc):
				logger().Debug("INPX structure detected as lib.rus.ec dialect", "path", entry.Name)
				return inpxStructure{fields: inpxFieldLibRusEc}, nil
			case len(inpxFieldLibRusEcOld):
				logger().Debug("INPX structure detected as old lib.rus.ec dialect", "path", entry.Name)
				return inpxStructure{fields: inpxFieldLibRusEcOld}, nil
			default:
				return inpxStructure{}, fmt.Errorf(
					"cannot detect INPX structure: %q has %d fields", entry.Name, len(fields),
				)
			}
		}
		return inpxStructure{}, fmt.Errorf("cannot detect INPX structure: %q has no records", entry.Name)
	}
	return inpxStructure{}, errors.New("INPX catalog does not contain any .inp entries")
}

// cleanINPXText убирает артефакты старых коллекций из текстовых полей .inp.
// В Flibusta/lib.rus.ec байты \x1C/\x1D исторически обозначают кавычки-ёлочки
// «», а внутри полей встречаются BOM (U+FEFF), NBSP и прочие управляющие
// символы. Без очистки такие названия отображаются в UI с «тофу»-символами.
// Двойное кодирование ремонтируется до удаления управляющих символов:
// байты 0x80–0x9F в Latin-1-представлении — это U+0080–U+009F, и их потеря
// делает ремонт необратимым.
func cleanINPXText(value string) string {
	value = strings.NewReplacer("\x1c", "«", "\x1d", "»").Replace(value)
	value = repairMojibake(value)
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\u00a0':
			return ' '
		case r == '\ufeff' || unicode.IsControl(r):
			return -1
		}
		return r
	}, value)
	return strings.TrimSpace(value)
}

// cp1251ViewMarkers — символы, характерные для UTF-8-байтов, показанных как
// CP1251 (маппинг байтов 0x80–0xBF). Общие с нормальным русским текстом
// символы («»—–•…№ё) не включены: они дают ложные срабатывания фильтра.
const cp1251ViewMarkers = "ЂЃ‚ѓ„†‡‰Љ‹ЊЌЋЏђљ›њќџЎўЈ¤Ґ¦ЄЅѕјЇІі"

// cp1252Specials — обратный маппинг символов CP1252 в байты 0x80–0x9F:
// двойно закодированный текст мог быть показан как CP1252, а не Latin-1.
var cp1252Specials = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85,
	'†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89, 'Š': 0x8a,
	'‹': 0x8b, 'Œ': 0x8c, 'Ž': 0x8e, '‘': 0x91, '’': 0x92,
	'“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'˜': 0x98, '™': 0x99, 'š': 0x9a, '›': 0x9b, 'œ': 0x9c,
	'ž': 0x9e, 'Ÿ': 0x9f,
}

// repairMojibake восстанавливает текст, дважды закодированный в старых
// сборках коллекций (исходные .inp уже содержат mojibake, парсер здесь
// ни при чём): UTF-8 как CP1252/Latin-1 («Ð—Ð´Ð¾Ñ€Ð¾Ð²ÑŒÐµ»), CP1251 как
// Latin-1 («ïîëíûé») и UTF-8 как CP1251 («РЎР»СѓР¶Р±Р°»). Ремонт потокенный,
// потому что в одном поле нормальный текст соседствует с mojibake
// («Эльфицид: РЎР»СѓР¶Р±Р°»). Кандидат принимается только после строгой
// валидации, поэтому легитимные «Ñ»/«Ð» (испанский, исландский) и обычная
// кириллица не затрагиваются.
func repairMojibake(value string) string {
	if !hasMojibakeMarkers(value) {
		return value
	}
	var out strings.Builder
	out.Grow(len(value))
	tokenStart := -1
	flush := func(end int) {
		if tokenStart >= 0 {
			out.WriteString(repairMojibakeToken(value[tokenStart:end]))
			tokenStart = -1
		}
	}
	for index, r := range value {
		if unicode.IsSpace(r) {
			flush(index)
			out.WriteRune(r)
		} else if tokenStart < 0 {
			tokenStart = index
		}
	}
	flush(len(value))
	return out.String()
}

// hasMojibakeMarkers — дешёвый фильтр: есть ли символы из Latin-1
// доп-диапазона или характерные для CP1251-представления UTF-8.
func hasMojibakeMarkers(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool {
		return (r >= 0x80 && r <= 0xff) || strings.ContainsRune(cp1251ViewMarkers, r)
	}) >= 0
}

func hasCP1251ViewMarkers(value string) bool {
	return strings.ContainsAny(value, cp1251ViewMarkers)
}

// repairMojibakeToken пытается три обратимых преобразования и возвращает
// первое прошедшее валидацию; иначе токен остаётся как есть.
func repairMojibakeToken(token string) string {
	// UTF-8 как CP1252/Latin-1: любая кириллица даёт ведущий «Ð»/«Ñ»
	// (байты 0xD0/0xD1). Валидация utf8.Valid отсекает легитимные
	// испанские/исландские слова с Ñ/Ð.
	if strings.ContainsAny(token, "ÐÑ") {
		if raw, ok := latin1ishBytes(token); ok && utf8.Valid(raw) {
			if repaired := string(raw); countCyrillic(repaired) > 0 {
				return repaired
			}
		}
	}
	// UTF-8 как CP1251: «Р»/«С» (байты 0xD0/0xD1) + символы второго байта.
	if strings.ContainsAny(token, "РС") && hasCP1251ViewMarkers(token) {
		if encoded, err := charmap.Windows1251.NewEncoder().String(token); err == nil && utf8.ValidString(encoded) {
			if countCyrillic(encoded) >= 2 {
				return encoded
			}
		}
	}
	// CP1251 как Latin-1: слово целиком из «кириллических» байтов CP1251.
	if isCP1251Latin1Candidate(token) {
		raw := make([]byte, 0, len(token))
		for _, r := range token {
			raw = append(raw, byte(r))
		}
		if decoded, err := charmap.Windows1251.NewDecoder().Bytes(raw); err == nil {
			if repaired := string(decoded); countCyrillic(repaired) >= 2 {
				return repaired
			}
		}
	}
	return token
}

// isCP1251TextByte — байты, из которых состоит русский текст в CP1251:
// буквы А–я (0xC0–0xFF), Ё/ё (0xA8/0xB8), кавычки «» (0xAB/0xBB) и № (0xB9).
// Прочие байты 0x80–0xBF — признак не CP1251-текста, а обрезанного
// UTF-8-как-Latin-1 (ведущие байты 0x80–0xBF там массовые).
func isCP1251TextByte(b byte) bool {
	switch {
	case b >= 0xc0, b == 0xa8, b == 0xb8, b == 0xab, b == 0xbb, b == 0xb9:
		return true
	}
	return false
}

// isCP1251Latin1Candidate — токен похож на CP1251-текст, показанный как
// Latin-1: все не-ASCII символы укладываются в байты CP1251-текста, ASCII-
// букв нет (иначе это европейское слово с диакритикой), а «кириллических»
// байтов ≥2. Строгий фильтр не даёт повторно «чинить» строки UTF-8-как-
// Latin-1 с уже потерянными байтами 0x80–0x9F: они декодировались бы
// в мусор вида «РЎРѕРІСРµ…», а восстановить потерянное всё равно нельзя.
func isCP1251Latin1Candidate(token string) bool {
	letters := 0
	for _, r := range token {
		switch {
		case r < 0x80:
			if unicode.IsLetter(r) {
				return false
			}
		case r <= 0xff:
			if !isCP1251TextByte(byte(r)) {
				return false
			}
			if r >= 0xc0 {
				letters++
			}
		default:
			return false
		}
	}
	return letters >= 2
}

// latin1ishBytes восстанавливает исходные байты из Latin-1/CP1252-вида:
// символы U+0000–U+00FF — это сами байты, спецсимволы CP1252 — по таблице.
func latin1ishBytes(value string) ([]byte, bool) {
	raw := make([]byte, 0, len(value))
	for _, r := range value {
		switch {
		case r < 0x100:
			raw = append(raw, byte(r))
		default:
			b, ok := cp1252Specials[r]
			if !ok {
				return nil, false
			}
			raw = append(raw, b)
		}
	}
	return raw, true
}

func countCyrillic(value string) int {
	count := 0
	for _, r := range value {
		if unicode.Is(unicode.Cyrillic, r) {
			count++
		}
	}
	return count
}



// splitINPLine разбивает запись .inp по разделителю полей \x04. Завершающий
// разделитель воспринимается как терминатор последнего поля.
func splitINPLine(line string) []string {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil
	}
	fields := strings.Split(line, "\x04")
	if len(fields) > 1 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	return fields
}

// inpScanContext — общий контекст разбора одного .inp: привязка к архиву,
// структура полей, фильтр форматов, набор уже встреченных ключей
// (дедупликация между .inp) и emit-колбэки.
type inpScanContext struct {
	entryName        string
	archiveBase      string
	archiveRef       inpxArchiveRef
	archiveFound     bool
	structure        inpxStructure
	supportedFormats map[string]struct{}
	seenKeys         map[string]struct{}
	emitPublication  func(publication catalog.Publication) error
	emitIssue        func(issue catalog.ScanIssue) error
}

// maxIssuesPerEntry ограничивает число детальных записей о проблемах
// разбора одного .inp: при большом числе битых строк детали обрезаются,
// а сводка пишется одной агрегирующей issue "N more lines were skipped".
const maxIssuesPerEntry = 50

// scanINPEntries разбирает текст .inp построчно: сопоставляет поля со
// структурой, отбрасывает удалённые (DEL=1) и отфильтрованные по формату
// записи, дедуплицирует по ключу и публикует публикации. Битые строки не
// прерывают разбор — они накапливаются и уходят в issue-записи.
func scanINPEntries(text string, context inpScanContext) (INPXScanSummary, error) {
	var summary INPXScanSummary
	var parseIssues, duplicates int
	lineNumber := 0
	for _, line := range strings.Split(text, "\n") {
		lineNumber++
		fields := splitINPLine(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != len(context.structure.fields) {
			if parseIssues < maxIssuesPerEntry {
				context.emitIssue(catalog.ScanIssue{
					Path:    context.entryName,
					Code:    string(catalog.ScanIssueCodeINPXParse),
					Message: fmt.Sprintf("line %d: %d fields, expected %d", lineNumber, len(fields), len(context.structure.fields)),
				})
			}
			parseIssues++
			continue
		}

		record := make(map[string]string, len(fields))
		for index, field := range fields {
			record[strings.ToUpper(context.structure.fields[index])] = strings.TrimSpace(field)
		}
		if record["DEL"] == "1" {
			summary.Skipped++
			continue
		}
		format := strings.ToLower(record["EXT"])
		if len(context.supportedFormats) != 0 {
			if _, supported := context.supportedFormats[format]; !supported {
				summary.Skipped++
				continue
			}
		}

		key := inpxSourceItemKey(context.archiveBase, record)
		if _, duplicate := context.seenKeys[key]; duplicate {
			if duplicates < maxIssuesPerEntry {
				context.emitIssue(catalog.ScanIssue{
					Path:    context.entryName,
					Code:    string(catalog.ScanIssueCodeDuplicate),
					Message: fmt.Sprintf("line %d: duplicate record %q", lineNumber, key),
				})
			}
			duplicates++
			continue
		}
		context.seenKeys[key] = struct{}{}

		publication, file, err := inpxRecordToPublication(key, record, context)
		if err != nil {
			if parseIssues < maxIssuesPerEntry {
				context.emitIssue(catalog.ScanIssue{
					Path:    context.entryName,
					Code:    string(catalog.ScanIssueCodeINPXParse),
					Message: fmt.Sprintf("line %d: %s", lineNumber, err),
				})
			}
			parseIssues++
			continue
		}
		publication.File = file
		if err := context.emitPublication(publication); err != nil {
			return summary, err
		}
	}

	overflow := parseIssues + duplicates - maxIssuesPerEntry
	if overflow > 0 {
		context.emitIssue(catalog.ScanIssue{
			Path:    context.entryName,
			Code:    string(catalog.ScanIssueCodeINPXParse),
			Message: fmt.Sprintf("%d more lines were skipped (parse errors and duplicates)", overflow),
		})
	}
	if parseIssues > 0 || duplicates > 0 {
		// Агрегат по всему .inp: детали уже ушли в issue-записи,
		// здесь только сводные счётчики.
		logger().Warn("INPX entry has skipped lines",
			"path", context.entryName,
			"parse_issues", parseIssues,
			"duplicates", duplicates,
		)
	}
	return summary, nil
}

// inpxSourceItemKey строит стабильный ключ записи для повторных импортов.
// LIBID — стабильная идентичность книги внутри коллекции, поэтому ключ
// строится от него (и SOURCELIB, различающего коллекции в объединённых
// INPX), а не от расположения файла: дубликаты LIBID в разных архивах —
// это шум метаданных, а не разные книги. Имя архива используется только
// как запасной идентификатор, когда LIBID отсутствует.
func inpxSourceItemKey(archiveBase string, record map[string]string) string {
	identity := "file=" + archiveBase + "/" + record["FILE"]
	if libID := record["LIBID"]; libID != "" {
		identity = "libid=" + libID
	}
	key := "inpx:"
	if origin := record["SOURCELIB"]; origin != "" {
		key += origin + ":"
	}
	return key + identity + ":ext=" + strings.ToLower(record["EXT"])
}

// inpPriority определяет порядок обработки .inp: записи обычных архивов
// побеждают при коллизиях LIBID, удалённые (d.*), «только flibusta» (f.*)
// и потерянные (_lost) обрабатываются в последнюю очередь.
func inpPriority(name string) int {
	base := strings.TrimSuffix(name, ".inp")
	if strings.HasSuffix(base, "_lost") {
		return 3
	}
	if strings.HasPrefix(base, "d.") {
		return 2
	}
	if strings.HasPrefix(base, "f.") {
		return 1
	}
	return 0
}

// inpxRecordToPublication превращает распарсенные поля .inp в публикацию и
// media-файл со ссылкой на архив. Битые числовые поля (YEAR, LIBRATE, SIZE,
// INSNO) обнуляются, а не роняют запись — метаданные частично
// восстанавливаются из других полей.
func inpxRecordToPublication(
	key string,
	record map[string]string,
	context inpScanContext,
) (catalog.Publication, *catalog.MediaFile, error) {
	title := cleanINPXText(record["TITLE"])
	if title == "" {
		return catalog.Publication{}, nil, errors.New("empty title")
	}

	year, err := strconv.Atoi(record["YEAR"])
	if err != nil {
		year = 0
	}
	// LIBRATE в разных коллекциях использует разные шкалы (0–5, 0–10, 0–100),
	// в каталоге rating ограничен 0–10, поэтому вне диапазона значение не сохраняем.
	rating, err := strconv.Atoi(record["LIBRATE"])
	if err != nil || rating < 0 || rating > 10 {
		rating = 0
	}
	size, err := strconv.ParseInt(record["SIZE"], 10, 64)
	if err != nil {
		size = 0
	}
	insno, err := strconv.ParseInt(record["INSNO"], 10, 64)
	if err != nil {
		insno = 0
	}

	innerPath := record["FILE"]
	if innerPath != "" && record["EXT"] != "" {
		innerPath += "." + strings.ToLower(record["EXT"])
	}
	mtime := parseINPXDate(record["DATE"])
	if mtime.IsZero() {
		mtime = context.archiveRef.mtime
	}

	availability := "missing"
	var archivePath, containerKind string
	if context.archiveFound {
		availability = "available"
		archivePath = context.archiveRef.relativePath
		containerKind = context.archiveRef.containerKind
	}

	return catalog.Publication{
		SourceItemKey: key,
		Title:         title,
		SortTitle:     strings.ToLower(title),
		Authors:       inpxAuthors(record["AUTHOR"]),
		Language:      strings.ToLower(record["LANG"]),
		Genres:        splitINPXList(record["GENRE"]),
		Keywords:      splitINPXList(record["KEYWORDS"]),
		Year:          year,
		Rating:        rating,
		SeriesName:    cleanINPXText(record["SERIES"]),
		SeriesNumber:  strings.TrimSpace(record["SERNO"]),
		LibID:         record["LIBID"],
	}, &catalog.MediaFile{
		SourceItemKey: key,
		RelativePath:  archivePath,
		ArchivePath:   archivePath,
		InnerPath:     innerPath,
		Insno:         insno,
		ContainerKind: containerKind,
		Format:        strings.ToLower(record["EXT"]),
		Size:          size,
		Mtime:         mtime,
		Availability:  availability,
	}, nil
}

// inpxAuthors разбирает список авторов "Фамилия,Имя,Отчество" с разделителем ":".
func inpxAuthors(field string) []catalog.Contributor {
	authors := make([]catalog.Contributor, 0, 2)
	for _, segment := range strings.Split(field, ":") {
		parts := strings.Split(segment, ",")
		if len(parts) == 0 {
			continue
		}
		lastName := cleanINPXText(parts[0])
		firstName, middleName := "", ""
		if len(parts) > 1 {
			firstName = cleanINPXText(parts[1])
		}
		if len(parts) > 2 {
			middleName = cleanINPXText(strings.Join(parts[2:], " "))
		}
		if lastName == "" && firstName == "" && middleName == "" {
			continue
		}

		display := joinNonEmpty([]string{firstName, middleName, lastName}, " ")
		sortName := strings.ToLower(joinNonEmpty([]string{lastName, firstName, middleName}, " "))
		authors = append(authors, catalog.Contributor{
			Name:     display,
			SortName: sortName,
			Role:     "author",
		})
	}
	return authors
}

// joinNonEmpty склеивает непустые части строки разделителем.
func joinNonEmpty(parts []string, separator string) string {
	joined := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			joined = append(joined, part)
		}
	}
	return strings.Join(joined, separator)
}

// splitINPXList разбивает многозначное поле .inp (GENRE, KEYWORDS) по ":":
// значения в одном поле перечислены через двоеточие.
func splitINPXList(field string) []string {
	values := make([]string, 0, 4)
	for _, value := range strings.Split(field, ":") {
		value = cleanINPXText(value)
		if value != "" {
			values = append(values, value)
		}
	}
	return values
}

// parseINPXDate извлекает дату добавления книги в коллекцию. Поле DATE
// содержит "2006-01-01" с возможным хвостом (время), поэтому берём первые
// len("2006-01-02") байт; невалидная дата — нулевое time.Time, вызывающий
// код подставляет mtime архива.
func parseINPXDate(value string) time.Time {
	if len(value) < len("2006-01-02") {
		return time.Time{}
	}
	parsed, err := time.ParseInLocation("2006-01-02", value[:len("2006-01-02")], time.UTC)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}
