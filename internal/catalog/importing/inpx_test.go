package importing

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bookcatalog/internal/catalog"

	"golang.org/x/text/encoding/charmap"
)

func buildINPX(t *testing.T, files map[string]string) string {
	t.Helper()
	inpxPath := filepath.Join(t.TempDir(), "catalog.inpx")
	archive, err := os.Create(inpxPath)
	if err != nil {
		t.Fatalf("create inpx: %v", err)
	}
	writer := zip.NewWriter(archive)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// Сортировка по именам не обязательна, но делает тесты детерминированными.
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, name := range names {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create inpx entry %q: %v", name, err)
		}
		if _, err := entry.Write([]byte(files[name])); err != nil {
			t.Fatalf("write inpx entry %q: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close inpx writer: %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close inpx file: %v", err)
	}
	return inpxPath
}

type inpxScanResult struct {
	publications []catalog.Publication
	issues       []catalog.ScanIssue
	summary      INPXScanSummary
}

func scanINPX(t *testing.T, catalogPath string, rootPath string) inpxScanResult {
	t.Helper()
	result := inpxScanResult{}
	summary, err := OSINPXScanner{}.Scan(
		context.Background(),
		catalogPath,
		rootPath,
		catalog.DefaultImportOptions(),
		func(publication catalog.Publication) error {
			result.publications = append(result.publications, publication)
			return nil
		},
		func(issue catalog.ScanIssue) error {
			result.issues = append(result.issues, issue)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	result.summary = summary
	return result
}

func findPublication(t *testing.T, publications []catalog.Publication, key string) catalog.Publication {
	t.Helper()
	for _, publication := range publications {
		if publication.SourceItemKey == key {
			return publication
		}
	}
	t.Fatalf("publication %q not found among %d", key, len(publications))
	return catalog.Publication{}
}

const testStructureFlibusta = "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;INSNO;LANG;LIBRATE;KEYWORDS;YEAR;SOURCELIB;"

func TestOSINPXScannerParsesFlibustaStructure(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "fb2-000000-000999.7z"), "archive body is not read")

	inp := "Азимов,Айзек,:Аллен,Роджер,Макбрайд:\x04sf:\x04Валгалла\x04Тайны роботов\x043\x04" +
		"1019\x04574251\x041019\x040\x04fb2\x042008-09-04\x044\x04ru\x045\x04вампиры:киберпанк\x041996\x04flibusta\x04\r\n" +
		"#Без автора,,\x04child_tale:\x04Сказка\x04\x04\x042000\x0412\x042000\x040\x04epub\x042010-01-02\x040\x04ru\x04\x04\x04\x04traum\x04\r\n"
	inpxPath := buildINPX(t, map[string]string{
		"structure.info":             testStructureFlibusta,
		"fb2-000000-000999.inp":      inp,
		"collection.info":            "collection",
		"fb2-000000-000999_lost.inp": "Автор,А,:\x04sf:\x04Потерянная\x04\x04\x042001\x04100\x042001\x040\x04fb2\x042010-01-02\x040\x04ru\x04\x04\x04\x04flibusta\x04\r\n",
	})

	result := scanINPX(t, inpxPath, root)

	// Три записи: две из доступного архива и одна из отсутствующего *_lost.
	if len(result.publications) != 3 {
		t.Fatalf("publications = %d, want 3: %+v", len(result.publications), result.publications)
	}
	if result.summary.Skipped != 0 {
		t.Errorf("skipped = %d, want 0", result.summary.Skipped)
	}
	// Один issue: архив *_lost отсутствует в корне.
	if len(result.issues) != 1 || result.issues[0].Code != string(catalog.ScanIssueCodeArchiveMissing) {
		t.Errorf("issues = %+v, want one archive_missing", result.issues)
	}

	book := findPublication(t, result.publications, "inpx:flibusta:libid=1019:ext=fb2")
	if book.Title != "Валгалла" || book.SeriesName != "Тайны роботов" || book.SeriesNumber != "3" {
		t.Errorf("book metadata = %+v", book)
	}
	if book.Language != "ru" || book.Year != 1996 || book.Rating != 5 {
		t.Errorf("book language/year/rating = %q/%d/%d", book.Language, book.Year, book.Rating)
	}
	if len(book.Genres) != 1 || book.Genres[0] != "sf" {
		t.Errorf("book genres = %v", book.Genres)
	}
	if len(book.Keywords) != 2 || book.Keywords[0] != "вампиры" || book.Keywords[1] != "киберпанк" {
		t.Errorf("book keywords = %v", book.Keywords)
	}
	if len(book.Authors) != 2 {
		t.Fatalf("book authors = %+v", book.Authors)
	}
	if book.Authors[0].Name != "Айзек Азимов" || book.Authors[0].SortName != "азимов айзек" {
		t.Errorf("first author = %+v", book.Authors[0])
	}
	if book.Authors[1].Name != "Роджер Макбрайд Аллен" {
		t.Errorf("second author = %+v", book.Authors[1])
	}

	file := book.File
	if file == nil {
		t.Fatal("book has no media file")
	}
	if file.ArchivePath != "fb2-000000-000999.7z" || file.ContainerKind != "7z" {
		t.Errorf("file archive locator = %q/%q", file.ArchivePath, file.ContainerKind)
	}
	if file.InnerPath != "1019.fb2" || file.Insno != 4 {
		t.Errorf("file inner path/insno = %q/%d", file.InnerPath, file.Insno)
	}
	if file.Size != 574251 || file.Format != "fb2" || file.Availability != "available" {
		t.Errorf("file = %+v", file)
	}
	if want := time.Date(2008, 9, 4, 0, 0, 0, 0, time.UTC); !file.Mtime.Equal(want) {
		t.Errorf("file mtime = %v, want %v", file.Mtime, want)
	}

	epub := findPublication(t, result.publications, "inpx:traum:libid=2000:ext=epub")
	if epub.File.Format != "epub" || epub.File.InnerPath != "2000.epub" {
		t.Errorf("epub file = %+v", epub.File)
	}

	lost := findPublication(t, result.publications, "inpx:flibusta:libid=2001:ext=fb2")
	if lost.File.Availability != "missing" || lost.File.ArchivePath != "" {
		t.Errorf("lost archive publication file = %+v", lost.File)
	}
}

func TestOSINPXScannerSkipsDeletedAndFiltersFormats(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "fb2-000000-000999.zip"), "archive body is not read")

	inp := "Автор,Первый,:\x04sf:\x04Удалённая\x04\x04\x041\x04100\x041\x041\x04fb2\x042010-01-02\x040\x04ru\x04\x04\x04\x04flibusta\x04\r\n" +
		"Автор,Второй,:\x04sf:\x04Живая\x04\x04\x042\x04200\x042\x040\x04fb2\x042010-01-03\x041\x04ru\x04\x04\x04\x04flibusta\x04\r\n" +
		"Автор,Третий,:\x04sf:\x04EPUB-книга\x04\x04\x043\x04300\x043\x040\x04epub\x042010-01-04\x042\x04ru\x04\x04\x04\x04flibusta\x04\r\n" +
		"Автор,Четвёртый,:\x04sf:\x04Текстовая\x04\x04\x044\x04400\x044\x040\x04txt\x042010-01-05\x043\x04ru\x04\x04\x04\x04flibusta\x04\r\n"
	inpxPath := buildINPX(t, map[string]string{
		"structure.info":        testStructureFlibusta,
		"fb2-000000-000999.inp": inp,
	})

	result := scanINPX(t, inpxPath, root)

	// DEL=1 пропущена; fb2, epub и txt входят в дефолтные форматы,
	// поэтому ожидаем 3 записи и один пропуск.
	if len(result.publications) != 3 {
		t.Errorf("publications = %d, want 3", len(result.publications))
	}
	if result.summary.Skipped != 1 {
		t.Errorf("skipped = %d, want 1", result.summary.Skipped)
	}
	book := findPublication(t, result.publications, "inpx:flibusta:libid=2:ext=fb2")
	if book.File.ContainerKind != "zip" || book.File.ArchivePath != "fb2-000000-000999.zip" {
		t.Errorf("book file locator = %+v", book.File)
	}
	// EXT=txt проходит фильтр форматов наравне с fb2/epub.
	txtBook := findPublication(t, result.publications, "inpx:flibusta:libid=4:ext=txt")
	if txtBook.File.Format != "txt" {
		t.Errorf("txt book file locator = %+v", txtBook.File)
	}
}

func TestOSINPXScannerPDFFormatFilter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "fb2-000000-000999.zip"), "archive body is not read")

	inp := "Автор,Пятый,:\x04sf:\x04PDF-книга\x04\x04\x045\x04500\x045\x040\x04pdf\x042010-01-06\x045\x04ru\x04\x04\x04\x04flibusta\x04\r\n"
	inpxPath := buildINPX(t, map[string]string{
		"structure.info":       testStructureFlibusta,
		"fb2-000000-000999.inp": inp,
	})

	// С дефолтными опциями pdf входит в Formats — запись EXT=pdf импортируется.
	defaultResult := scanINPX(t, inpxPath, root)
	if len(defaultResult.publications) != 1 || defaultResult.summary.Skipped != 0 {
		t.Fatalf("default scan: publications = %d, skipped = %d, want 1/0",
			len(defaultResult.publications), defaultResult.summary.Skipped)
	}
	book := findPublication(t, defaultResult.publications, "inpx:flibusta:libid=5:ext=pdf")
	if book.File == nil || book.File.Format != "pdf" || book.File.InnerPath != "5.pdf" {
		t.Errorf("pdf book file = %+v", book.File)
	}

	// Без pdf в Formats запись пропускается фильтром форматов.
	filtered := inpxScanResult{}
	summary, err := OSINPXScanner{}.Scan(
		context.Background(),
		inpxPath,
		root,
		catalog.ImportOptions{Formats: []string{"fb2"}, IncludeSubdirectories: true},
		func(publication catalog.Publication) error {
			filtered.publications = append(filtered.publications, publication)
			return nil
		},
		func(issue catalog.ScanIssue) error {
			filtered.issues = append(filtered.issues, issue)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("filtered Scan() error = %v", err)
	}
	if len(filtered.publications) != 0 || summary.Skipped != 1 {
		t.Errorf("filtered scan: publications = %d, skipped = %d, want 0/1",
			len(filtered.publications), summary.Skipped)
	}
}

func TestOSINPXScannerSupportsOldLibRusEcFormatWithoutStructureInfo(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// ZIP↔7z mismatch: архив на диске .7z, запись исторически ссылается на коллекцию без расширения.
	writeTestFile(t, filepath.Join(root, "fb2-000024-030559.7z"), "archive body is not read")

	// Старый 14-полевой формат MyHomeLib/lib.rus.ec: без INSNO, YEAR и
	// SOURCELIB; после LANG идут LIBRATE и KEYWORDS. Текст в CP1251 без BOM.
	cp1251 := encodeCP1251(t, "Абдуллаев,Шамшад,Маджитович:\x04prose_contemporary:\x04Окраина\x04\x04\x04111\x045969\x04111\x040\x04fb2\x042007-06-20\x04ru\x04\x04\x04\r\n")
	inpxPath := buildINPX(t, map[string]string{
		"collection.info":       "Lib.rus.ec Local [FB2]",
		"fb2-000024-030559.inp": string(cp1251),
	})

	result := scanINPX(t, inpxPath, root)

	if len(result.publications) != 1 {
		t.Fatalf("publications = %d, want 1: %+v", len(result.publications), result.issues)
	}
	book := findPublication(t, result.publications, "inpx:libid=111:ext=fb2")
	if book.Title != "Окраина" {
		t.Errorf("book title = %q", book.Title)
	}
	if len(book.Authors) != 1 || book.Authors[0].Name != "Шамшад Маджитович Абдуллаев" {
		t.Errorf("book authors = %+v", book.Authors)
	}
	if book.File.ArchivePath != "fb2-000024-030559.7z" || book.File.ContainerKind != "7z" {
		t.Errorf("file locator = %+v", book.File)
	}
}

func TestOSINPXScannerSupportsLibRusEcStructureWithSourceLib(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// Архив отсутствует: запись импортируется с availability="missing".
	inp := "Еськов,Кирилл,Юрьевич:\x04sf_history:\x04Евангелие от Афрания\x04\x04\x04125784\x04715323\x04125784\x040\x04fb2\x042008-10-26\x04ru\x04\x04\x042001\x04librusec\x04\r\n"
	inpxPath := buildINPX(t, map[string]string{
		"structure.info":             "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;YEAR;SOURCELIB;",
		"fb2-000007-788888_lost.inp": inp,
	})

	result := scanINPX(t, inpxPath, root)

	if len(result.issues) != 1 || result.issues[0].Code != string(catalog.ScanIssueCodeArchiveMissing) {
		t.Fatalf("issues = %+v, want one archive_missing", result.issues)
	}
	book := findPublication(t, result.publications, "inpx:librusec:libid=125784:ext=fb2")
	if book.Year != 2001 {
		t.Errorf("book year = %d, want 2001", book.Year)
	}
	if book.File.Availability != "missing" || book.File.ArchivePath != "" || book.File.ContainerKind != "" {
		t.Errorf("missing archive file = %+v", book.File)
	}
}

func TestOSINPXScannerReportsMalformedLinesAndContinues(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "fb2-000000-000999.7z"), "archive body is not read")

	inp := "короткая строка\x04всего два поля\r\n" +
		"Автор,А,:\x04sf:\x04\x04\x04\x0442\x04100\x0442\x040\x04fb2\x042010-01-02\x040\x04ru\x04\x04\x04\x04flibusta\x04\r\n" +
		"Автор,Б,:\x04sf:\x04Корректная\x04\x04\x0443\x04100\x0443\x040\x04fb2\x042010-01-02\x041\x04ru\x04\x04\x04\x04flibusta\x04\r\n" +
		"Автор,Б,:\x04sf:\x04Корректная\x04\x04\x0443\x04100\x0443\x040\x04fb2\x042010-01-02\x041\x04ru\x04\x04\x04\x04flibusta\x04\r\n"
	inpxPath := buildINPX(t, map[string]string{
		"structure.info":        testStructureFlibusta,
		"fb2-000000-000999.inp": inp,
	})

	result := scanINPX(t, inpxPath, root)

	if len(result.publications) != 1 {
		t.Errorf("publications = %d, want 1", len(result.publications))
	}
	var parseIssues, duplicates int
	for _, issue := range result.issues {
		switch issue.Code {
		case string(catalog.ScanIssueCodeINPXParse):
			parseIssues++
		case string(catalog.ScanIssueCodeDuplicate):
			duplicates++
		}
	}
	if parseIssues != 2 { // пустой заголовок + строка с двумя полями
		t.Errorf("parse issues = %d, want 2: %+v", parseIssues, result.issues)
	}
	if duplicates != 1 {
		t.Errorf("duplicates = %d, want 1: %+v", duplicates, result.issues)
	}
}

func TestOSINPXScannerFailsOnBrokenCatalog(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	_, err := OSINPXScanner{}.Scan(
		context.Background(),
		filepath.Join(root, "missing.inpx"),
		root,
		catalog.DefaultImportOptions(),
		func(catalog.Publication) error { return nil },
		func(catalog.ScanIssue) error { return nil },
	)
	if err == nil {
		t.Fatal("Scan() error = nil, want error for missing catalog")
	}
}

func encodeCP1251(t *testing.T, value string) []byte {
	t.Helper()
	encoded, err := charmap.Windows1251.NewEncoder().Bytes([]byte(value))
	if err != nil {
		t.Fatalf("encode cp1251: %v", err)
	}
	return encoded
}

// viewLatin1 показывает байты строки как Latin-1 — так в старых сборках
// выглядит двойное кодирование UTF-8/CP1251 → Latin-1. Представления строим
// программно, чтобы не хранить mojibake-литералы в исходниках.
func viewLatin1(value string) string {
	runes := make([]rune, 0, len(value))
	for _, b := range []byte(value) {
		runes = append(runes, rune(b))
	}
	return string(runes)
}

// viewEncoding показывает байты строки в указанной однобайтовой кодировке
// (CP1252/CP1251) — второй вариант двойного кодирования из старых сборок.
func viewEncoding(t *testing.T, encoding *charmap.Charmap, value string) string {
	t.Helper()
	decoded, err := encoding.NewDecoder().Bytes([]byte(value))
	if err != nil {
		t.Fatalf("view %v: %v", encoding, err)
	}
	return string(decoded)
}

func TestRepairMojibake(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value string
		want  string
	}{
		// UTF-8 как CP1252: байт 0x80 («р») виден как «€».
		{"utf8 as cp1252", viewEncoding(t, charmap.Windows1252, "Здоровье"), "Здоровье"},
		// UTF-8 как Latin-1: байты 0x80–0x9F видны как управляющие U+0080–U+009F.
		{"utf8 as latin1", viewLatin1("Современная русская литература"), "Современная русская литература"},
		// CP1251 как Latin-1.
		{"cp1251 as latin1", viewLatin1(string(encodeCP1251(t, "полный параллельный перевод"))), "полный параллельный перевод"},
		{"cp1251 as latin1 capital", viewLatin1(string(encodeCP1251(t, "Ребекка"))), "Ребекка"},
		// UTF-8 как CP1251.
		{"utf8 as cp1251", viewEncoding(t, charmap.Windows1251, "Служба"), "Служба"},
		// Смешанное поле: нормальный текст соседствует с mojibake.
		{"mixed field", "Эльфицид: " + viewEncoding(t, charmap.Windows1251, "Служба"), "Эльфицид: Служба"},
		// Легитимные тексты не трогаем.
		{"spanish untouched", "MI CONFESION CARLOS CASTAÑO revela sus secretos", "MI CONFESION CARLOS CASTAÑO revela sus secretos"},
		{"spanish lower untouched", "señor Niño", "señor Niño"},
		{"french untouched", "Éléonore à la carte", "Éléonore à la carte"},
		{"russian untouched", "Обычный русский текст «с кавычками»", "Обычный русский текст «с кавычками»"},
		{"plain ascii untouched", "network_literature", "network_literature"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := repairMojibake(testCase.value); got != testCase.want {
				t.Errorf("repairMojibake(%q) = %q, want %q", testCase.value, got, testCase.want)
			}
		})
	}
}

// Реальные значения из каталога (старые librusec-сборки): двойное кодирование
// в исходных .inp, а не ошибка парсера.
func TestCleanINPXTextRepairsRealWorldMojibake(t *testing.T) {
	t.Parallel()

	samples := map[string]string{
		"Ð\u0097Ð´Ð¾Ñ\u0080Ð¾Ð²Ñ\u008cÐµ": "Здоровье",
		"ïîëíûé ïàðàëëåëüíûé ïåðåâîä êíèãè \"Ðåáåêêà\" äëÿ ÷òåíèÿ íà ìîáèëüíûõ óñòðîéñòâàõ": "полный параллельный перевод книги \"Ребекка\" для чтения на мобильных устройствах",
		// Эти строки повреждены безвозвратно: байты 0x80–0x9F (U+0080–U+009F)
		// были вырезаны старой чисткой до появления ремонта. Восстановить
		// нельзя — но и превращать в «РЎРѕРІСРµ…» повторным декодированием
		// нельзя, поэтому значения остаются как есть.
		"Ð¡Ð¾Ð²ÑÐµÐ¼ÐµÐ½Ð½Ð°Ñ ÑÑÑÑÐºÐ°Ñ Ð»Ð¸ÑÐµÑÐ°ÑÑÑÐ°":           "Ð¡Ð¾Ð²ÑÐµÐ¼ÐµÐ½Ð½Ð°Ñ ÑÑÑÑÐºÐ°Ñ Ð»Ð¸ÑÐµÑÐ°ÑÑÑÐ°",
		"ÐÐµÐ´Ð¸ÑÐ¸Ð½Ð°, ÐÐ´Ð¾ÑÐ¾Ð²ÑÐµ, ÐÐ±ÑÐ°Ñ Ð¿ÑÐ¸ÑÐ¾Ð»Ð¾Ð³Ð¸Ñ": "ÐÐµÐ´Ð¸ÑÐ¸Ð½Ð°, ÐÐ´Ð¾ÑÐ¾Ð²ÑÐµ, ÐÐ±ÑÐ°Ñ Ð¿ÑÐ¸ÑÐ¾Ð»Ð¾Ð³Ð¸Ñ",
		// Заголовок, прочитанный целиком как CP1251: ремонт собирает
		// «Служба» из «РЎР»СѓР¶Р±Р°».
		"РЎР»СѓР¶Р±Р°": "Служба",
	}
	for input, want := range samples {
		if got := cleanINPXText(input); got != want {
			t.Errorf("cleanINPXText(%q) =\n  %q, want\n  %q", input, got, want)
		}
	}
}

func TestCleanINPXTextRepairsMojibakeBeforeStrippingControls(t *testing.T) {
	t.Parallel()

	// «р» в UTF-8 — байт 0x80; в Latin-1-виде это управляющий U+0080.
	// Если чистка управляющих символов выполнится раньше ремонта,
	// байт потеряется и слово станет невосстановимым.
	if got := cleanINPXText(viewLatin1("Здоровье")); got != "Здоровье" {
		t.Errorf("cleanINPXText(mojibake) = %q, want %q", got, "Здоровье")
	}
}

func TestCleanINPXTextRemovesLegacyArtifacts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"flibusta quotes", "\x1cIf I Forget Thee, Oh Earth...\x1d", "«If I Forget Thee, Oh Earth...»"},
		{"quotes inside", "\x1cГарри Поттер\x1d: Стоп", "«Гарри Поттер»: Стоп"},
		{"bom prefix", "\ufeffСвидание с пантерой", "Свидание с пантерой"},
		{"nbsp", "Война\u00a0и мир", "Война и мир"},
		{"control chars", "Назва\x00ние\x07", "Название"},
		{"plain text untouched", "Обычное название: часть 2", "Обычное название: часть 2"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := cleanINPXText(testCase.value); got != testCase.want {
				t.Errorf("cleanINPXText(%q) = %q, want %q", testCase.value, got, testCase.want)
			}
		})
	}
}
