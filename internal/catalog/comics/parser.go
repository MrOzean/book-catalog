package comics

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"bookcatalog/internal/catalog"
)

// FileMatch — результат разбора пути и имени одного комикс-архива.
type FileMatch struct {
	SeriesName    string
	LocalizedName string
	SeriesSort    string
	SeriesKey     string
	Publisher     string
	Imprint       string
	FolderPath    string
	Volume        string
	VolumeSort    *float64
	Number        string
	NumberSort    *float64
	// FileVolume и FileNumber — сырые значения тома и номера из имени файла
	// (до подстановки ComicInfo и нормализации ведущих нулей). Нужны сканеру
	// для сравнения имени файла с метаданными ComicInfo.
	FileVolume  string
	FileNumber  string
	Chapter     string
	ChapterSort *float64
	Version     int
	// FileSeries — название серии/арки, извлечённое из имени файла до
	// привязки к папке. Используется для различения спин-оффов в одной папке
	// ('68 #1 vs '68 - Scars #1) при детекции дубликатов.
	FileSeries string
	// Subtitle — первое скобочное уточнение имени файла ("Moon Knight 008
	// (Devil's Reign)"), не являющееся годом, ревизией или маркером
	// спецвыпуска. Различает варианты одного номера (переиздания, альтернативные
	// сканы, tie-in-арки) при детекции дубликатов и служит tiebreak в
	// порядке чтения.
	Subtitle   string
	IssueKind  catalog.ComicIssueKind
	IsSpecial  bool
	Title      string
	Year       int
	Unparsed   bool
	ReadingDir catalog.ComicReadingDirection
	Medium     catalog.ComicMedium
}

var (
	reYearPrefix    = regexp.MustCompile(`^\s*\((\d{4})(?:\s*[-–—]\s*(\d{4}|\.\.\.))?\)\s*`)
	reYearSuffix    = regexp.MustCompile(`\s*\((\d{4})(?:\s*[-–—]\s*(\d{4}|\.\.\.))?\)\s*$`)
	reBracketTag    = regexp.MustCompile(`\[([^\]]*)\]`)
	reParenBlock    = regexp.MustCompile(`\(([^)]*)\)`)
	reVolMarker     = regexp.MustCompile(`(?i)(?:^|[\s._\-])(?:vol(?:ume)?[\s._\-]*|v|T)(\d+(?:\.\d+)?)(?:$|[\s._\-])`)
	reTomMarker     = regexp.MustCompile(`(?i)Том\s*(\d+(?:\.\d+)?)`)
	reYearWord      = regexp.MustCompile(`(?i)\bYear\s+(\d+)\b`)
	reChapterMarker = regexp.MustCompile(`(?i)(?:^|[\s._\-(])(?:ch(?:apter)?[\s._\-]*|c)\(?(\d+(?:\.\d+)?|(?-i:[A-Z]+\d+))\)?(?:$|[\s._\-)])`)
	reChapterRu     = regexp.MustCompile(`(?i)Глава\s*(\d+(?:\.\d+)?)`)
	reIssueHash     = regexp.MustCompile(`#\s*(\d+(?:\.\d+)?[a-z]?(?:\s*[-–—]\s*\d+(?:\.\d+)?)?)`)
	reSPMarker      = regexp.MustCompile(`(?i)\bSP(\d+)\b`)
	reTrailingNum   = regexp.MustCompile(`(?i)(?:^|[\s._\-])(\d+(?:\.\d+)?[a-z]?(?:\s*[-–—]\s*\d+(?:\.\d+)?)?)(?:\s*\([^)]*\))*\s*$`)
	reSpecialWord   = regexp.MustCompile(`(?i)\b(special|annual|extra|one[\s._\-]?shot|oneshot|tpb|omnibus|artbook|preview|double\s+shot)\b`)
	reSeparators    = regexp.MustCompile(`[_\s./\\]+`)
	// Маркеры ревизии выпуска: "(v1)", "(V2)", "(ver 2)" в скобках и
	// суффикс после номера ("Series 001 v2", "Series Ch10 v1"). В отличие
	// от "Series v2 001" (том 2), ревизия идёт строго после номера выпуска.
	reParenVersion     = regexp.MustCompile(`(?i)^v(?:er(?:sion)?)?[\s._\-]*(\d+)$`)
	reTrailingVersion  = regexp.MustCompile(`(?i)^(.+?\d(?:\.\d+)?[a-z]?)\s+v(?:er)?[\s._\-]*(\d+)$`)
	reUnknownVolFolder = regexp.MustCompile(`(?i)(?:^|[\s._\-])(?:vol(?:ume)?|том)[\s._\-]*(?:x+|v?x+|\?+)(?:$|[\s._\-])`)
)

var specialWords = map[string]catalog.ComicIssueKind{
	"special":     catalog.ComicIssueSpecial,
	"annual":      catalog.ComicIssueAnnual,
	"extra":       catalog.ComicIssueExtra,
	"one shot":    catalog.ComicIssueOneShot,
	"one-shot":    catalog.ComicIssueOneShot,
	"oneshot":     catalog.ComicIssueOneShot,
	"tpb":         catalog.ComicIssueTPB,
	"omnibus":     catalog.ComicIssueOmnibus,
	"artbook":     catalog.ComicIssueArtbook,
	"preview":     catalog.ComicIssueSpecial,
	"double shot": catalog.ComicIssueSpecial,
}

// ParseFile разбирает относительный путь архива согласно профилю библиотеки.
// ComicInfo (если есть) учитывается с приоритетом, зависящим от профиля.
func ParseFile(profile catalog.ParserProfile, relativePath string, info *ComicInfo) FileMatch {
	rel := path.Clean(strings.ReplaceAll(relativePath, "\\", "/"))
	dir := path.Dir(rel)
	base := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	publisher := detectPublisher(profile, dir)

	folderVol, _, isVolumeFolder := parseVolumeFolder(path.Base(dir))
	seriesDir := dir
	if isVolumeFolder && dir != "." {
		seriesDir = path.Dir(dir)
	}
	if isSpecialContainer(path.Base(seriesDir)) && seriesDir != "." {
		// Проверяем именно seriesDir: внутри "!LS & OS" могла лежать папка
		// тома ("(1995-1996) amazing fantasy v1"), иначе все такие папки
		// схлопывались бы в фиктивную серию "!LS & OS".
		seriesDir = path.Dir(seriesDir)
	}

	match := FileMatch{
		IssueKind:  catalog.ComicIssueRegular,
		ReadingDir: defaultReadingDirection(profile, info),
		FolderPath: seriesDir,
		Publisher:  publisher,
	}
	if info != nil {
		match.Medium = catalog.ResolveComicMedium(profile, info.Manga, match.ReadingDir)
	} else {
		match.Medium = catalog.ResolveComicMedium(profile, "", match.ReadingDir)
	}
	if info != nil {
		match.Publisher = firstNonEmpty(info.Publisher, publisher)
		match.Imprint = info.Imprint
	}

	// Разбор имени файла: скобки, маркеры тома/главы/выпуска, остаток — серия.
	stem := base
	subtitle := ""
	for _, m := range reBracketTag.FindAllStringSubmatch(stem, -1) {
		if kind, ok := matchSpecialKind(m[1]); ok {
			match.IssueKind = kind
			match.IsSpecial = true
		}
	}
	stem = reBracketTag.ReplaceAllString(stem, " ")

	// Суффикс ревизии после номера ("Series 001 v2") снимаем до разбора
	// тома/главы, чтобы "v2" не был ошибочно принят за том.
	if m := reTrailingVersion.FindStringSubmatch(stem); m != nil {
		if v, err := strconv.Atoi(m[2]); err == nil && v > 0 {
			match.Version = v
			stem = m[1]
		}
	}

	// Маркеры главы, тома и номера извлекаем ДО очистки круглых скобок:
	// буквенная глава манги может быть записана как "Chapter (O0)".
	fileChapter, fileChapterSort, stem := extractChapter(stem)
	fileVolume, fileVolumeSort, stem := extractVolume(stem)
	match.FileVolume = fileVolume
	stem = reYearPrefix.ReplaceAllString(stem, " ")
	stem = reYearSuffix.ReplaceAllString(stem, " ")

	parenBlocks := reParenBlock.FindAllStringSubmatch(stem, -1)
	stem = reParenBlock.ReplaceAllString(stem, " ")
	for _, block := range parenBlocks {
		content := strings.TrimSpace(block[1])
		if isYearString(content) {
			if y, ok := parseLeadingYear(content); ok && match.Year == 0 {
				match.Year = y
			}
			continue
		}
		if kind, ok := matchSpecialKind(content); ok {
			match.IssueKind = kind
			match.IsSpecial = true
		}
		if v, ok := matchVersionString(content); ok {
			match.Version = v
			continue
		}
		if subtitle == "" {
			subtitle = content
		}
	}
	match.Subtitle = subtitle
	if y, ok := parseLeadingYear(base); ok && match.Year == 0 {
		match.Year = y
	}
	if y, ok := parseTrailingYear(base); ok && match.Year == 0 {
		match.Year = y
	}
	if match.Year == 0 && info != nil {
		match.Year = info.Year
	}
	if match.Year == 0 {
		match.Year = folderVol.year
	}

	issueNumber, stem := extractIssueNumber(stem)
	match.FileNumber = issueNumber.raw

	if spNum, ok := extractSpecialNumber(stem); ok {
		match.IsSpecial = true
		if match.IssueKind == catalog.ComicIssueRegular {
			match.IssueKind = catalog.ComicIssueSpecial
		}
		if issueNumber.raw == "" {
			issueNumber = spNum
		}
	}
	if m := reSpecialWord.FindStringSubmatch(stem); m != nil {
		if kind, ok := matchSpecialKind(m[1]); ok {
			match.IssueKind = kind
			match.IsSpecial = true
		}
	}

	// Оставшийся префикс — название серии из имени файла.
	fileSeries := cleanSeriesName(stem)
	match.FileSeries = fileSeries
	if match.IssueKind == catalog.ComicIssueOneShot || (match.IsSpecial && issueNumber.raw == "" && fileSeries != "") {
		// Самостоятельный one-shot без номера: название файла без служебных
		// слов является названием выпуска.
		match.Title = firstNonEmpty(subtitle, fileSeries)
	}

	// Выбор серии и иерархии по профилю.
	folderSeries := cleanSeriesName(path.Base(seriesDir))
	if folderSeries == "" {
		folderSeries = "Unknown Series"
	}
	switch profile {
	case catalog.ParserProfileComicVine:
		// ComicInfo.Series + Volume приоритетнее пути.
		if info != nil && info.Series != "" {
			match.SeriesName = info.Series
			if folderSeries != "" && !strings.EqualFold(folderSeries, info.Series) {
				match.SeriesKey = normalizeSeriesKey(seriesDir)
			} else {
				match.SeriesKey = "comicinfo:" + normalizeSeriesKey(info.Series) + ":" + firstNonEmpty(info.Volume, "0")
			}
		} else {
			match.SeriesName = folderSeries
			match.SeriesKey = normalizeSeriesKey(seriesDir)
		}
	case catalog.ParserProfileManga:
		match.SeriesName = folderSeries
		match.SeriesKey = normalizeSeriesKey(seriesDir)
		if fileSeries != "" && !strings.EqualFold(fileSeries, folderSeries) &&
			!strings.Contains(strings.ToLower(folderSeries), strings.ToLower(fileSeries)) &&
			!strings.Contains(strings.ToLower(fileSeries), strings.ToLower(folderSeries)) {
			// В папке серии лежат файлы с другим названием — не сливаем молча.
			match.Unparsed = true
		}
	default: // comic
		match.SeriesName = folderSeries
		match.SeriesKey = normalizeSeriesKey(seriesDir)
	}

	if match.SeriesKey == "" {
		match.SeriesKey = normalizeSeriesKey(seriesDir)
	}
	if info != nil {
		match.LocalizedName = info.LocalizedSeries
		match.SeriesSort = info.SeriesSort
		if match.Title == "" {
			match.Title = info.Title
		}
	}
	if match.Title == "" {
		match.Title = subtitle
	}
	if match.SeriesSort == "" {
		match.SeriesSort = strings.ToLower(match.SeriesName)
	}

	// Приоритет номеров: ComicInfo > файл > папка тома.
	switch {
	case info != nil && info.Volume != "":
		match.Volume = info.Volume
		match.VolumeSort = parseDecimalSort(info.Volume)
	case fileVolume != "":
		match.Volume = fileVolume
		match.VolumeSort = fileVolumeSort
	case folderVol.volume != "":
		match.Volume = folderVol.volume
		match.VolumeSort = folderVol.volumeSort
	}

	switch {
	case info != nil && info.Number != "":
		match.Number = info.Number
		match.NumberSort = parseDecimalSort(info.Number)
	case fileChapter != "":
		match.Chapter = fileChapter
		match.ChapterSort = fileChapterSort
	case issueNumber.raw != "":
		match.Number = issueNumber.raw
		match.NumberSort = issueNumber.sort
	case folderVol.number != "":
		match.Number = folderVol.number
		match.NumberSort = folderVol.numberSort
	case fileChapter == "" && reYearWord.MatchString(base):
		// "Injustice Year 1.cbr": годовой том является самостоятельным выпуском.
		match.Number = fileVolume
		match.NumberSort = fileVolumeSort
	}
	if match.Chapter != "" && match.Number == "" {
		// В манге глава одновременно выступает номером выпуска в каталоге.
		match.Number = match.Chapter
		match.NumberSort = match.ChapterSort
	}
	match.Volume = normalizeIssueNumber(match.Volume)
	match.Number = normalizeIssueNumber(match.Number)
	match.Chapter = normalizeIssueNumber(match.Chapter)

	if match.IssueKind == catalog.ComicIssueRegular && info != nil {
		if kind, ok := matchSpecialKind(info.Format); ok {
			match.IssueKind = kind
			match.IsSpecial = true
		}
	}

	if match.Number == "" && match.IssueKind == catalog.ComicIssueRegular && !match.Unparsed {
		// Файл без номера внутри папки серии — самостоятельный графический
		// роман/one-shot/сборник ('68 (2007).cbz, '68 - Hardship.cbr, Afar.cbr).
		// Это штатный выпуск вне основной нумерации, а не ошибка разбора.
		match.IssueKind = catalog.ComicIssueOneShot
		match.IsSpecial = true
		match.Title = firstNonEmpty(match.Title, fileSeries, match.SeriesName)
	}
	match.Unparsed = match.Unparsed || (match.Number == "" && match.IssueKind == catalog.ComicIssueRegular)
	if seriesDir == "." {
		match.FolderPath = ""
	}
	return match
}

type volumeFolderInfo struct {
	volume     string
	volumeSort *float64
	number     string
	numberSort *float64
	year       int
}

func parseVolumeFolder(name string) (volumeFolderInfo, bool, bool) {
	var out volumeFolderInfo
	if y, ok := parseLeadingYear(name); ok {
		out.year = y
	}
	rest := reYearPrefix.ReplaceAllString(name, "")
	if v, sortVal, ok := matchVolString(rest); ok {
		out.volume = v
		out.volumeSort = sortVal
		return out, false, true
	}
	if reUnknownVolFolder.MatchString(" " + rest + " ") {
		// "Onepunchman_VolXX" — папка глав без выходных томов той же серии,
		// а не самостоятельная серия "Onepunchman VolXX".
		return out, false, true
	}
	if strings.EqualFold(strings.TrimSpace(rest), "Specials") || strings.EqualFold(strings.TrimSpace(rest), "!LS & OS") {
		return out, true, false
	}
	return out, false, false
}

func matchVolString(value string) (string, *float64, bool) {
	value = strings.TrimSpace(value)
	if m := reYearWord.FindStringSubmatch(value); m != nil {
		return m[1], floatPtr(m[1]), true
	}
	if m := reTomMarker.FindStringSubmatch(value); m != nil {
		return m[1], floatPtr(m[1]), true
	}
	if m := reVolMarker.FindStringSubmatch(" " + value + " "); m != nil {
		return m[1], floatPtr(m[1]), true
	}
	return "", nil, false
}

func extractVolume(stem string) (string, *float64, string) {
	for _, re := range []*regexp.Regexp{reYearWord, reTomMarker, reVolMarker} {
		if loc := re.FindStringSubmatchIndex(stem); loc != nil {
			raw := stem[loc[2]:loc[3]]
			// reVolMarker содержит служебные пробелы по краям группы.
			rest := strings.TrimSpace(stem[:loc[0]] + " " + stem[loc[1]:])
			return raw, floatPtr(raw), rest
		}
	}
	return "", nil, stem
}

func extractChapter(stem string) (string, *float64, string) {
	for _, re := range []*regexp.Regexp{reChapterRu, reChapterMarker} {
		if loc := re.FindStringSubmatchIndex(stem); loc != nil {
			raw := strings.TrimSpace(stem[loc[2]:loc[3]])
			if raw == "" {
				continue
			}
			if isLetterChapter(raw) {
				// Буквенные главы (Berserk Chapter A0..C0) сохраняются как главы,
				// но числового ключа сортировки не имеют — идут после цифровых.
				rest := strings.TrimSpace(stem[:loc[0]] + " " + stem[loc[1]:])
				return raw, nil, rest
			}
			if _, ok := parseNumberPrefix(raw); ok {
				rest := strings.TrimSpace(stem[:loc[0]] + " " + stem[loc[1]:])
				return raw, parseDecimalSort(raw), rest
			}
		}
	}
	return "", nil, stem
}

type issueNumberMatch struct {
	raw  string
	sort *float64
}

func extractIssueNumber(stem string) (issueNumberMatch, string) {
	if loc := reIssueHash.FindStringSubmatchIndex(stem); loc != nil {
		raw := normalizeRange(stem[loc[2]:loc[3]])
		if _, ok := parseNumberPrefix(raw); ok {
			return issueNumberMatch{raw: raw, sort: parseDecimalSort(raw)}, stem[:loc[0]] + stem[loc[1]:]
		}
	}
	if loc := reTrailingNum.FindStringSubmatchIndex(stem); loc != nil {
		raw := normalizeRange(stem[loc[2]:loc[3]])
		if _, ok := parseNumberPrefix(raw); ok {
			return issueNumberMatch{raw: raw, sort: parseDecimalSort(raw)}, stem[:loc[0]] + stem[loc[1]:]
		}
	}
	return issueNumberMatch{}, stem
}

func extractSpecialNumber(stem string) (issueNumberMatch, bool) {
	if m := reSPMarker.FindStringSubmatch(stem); m != nil {
		return issueNumberMatch{raw: m[1], sort: floatPtr(m[1])}, true
	}
	return issueNumberMatch{}, false
}

func detectPublisher(profile catalog.ParserProfile, dir string) string {
	if dir == "." || profile != catalog.ParserProfileComic {
		return ""
	}
	first := strings.Split(dir, "/")[0]
	if _, _, isVol := parseVolumeFolder(first); isVol || isSpecialContainer(first) {
		return ""
	}
	// Верхнеуровневая папка считается издателем только если глубина >= 2.
	if len(strings.Split(dir, "/")) >= 2 {
		return first
	}
	return ""
}

func isSpecialContainer(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "specials" || lower == "!ls & os" || lower == "special" || lower == "extras"
}

func defaultReadingDirection(profile catalog.ParserProfile, info *ComicInfo) catalog.ComicReadingDirection {
	if info != nil {
		switch strings.ToLower(info.Manga) {
		case "yesandrighttoleft":
			return catalog.ComicReadingRTL
		case "yes", "no":
			return catalog.ComicReadingLTR
		}
	}
	if profile == catalog.ParserProfileManga {
		return catalog.ComicReadingRTL
	}
	return catalog.ComicReadingLTR
}

func matchSpecialKind(text string) (catalog.ComicIssueKind, bool) {
	m := reSpecialWord.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	kind, ok := specialWords[strings.ToLower(m[1])]
	return kind, ok
}

func matchVersionString(text string) (int, bool) {
	m := reParenVersion.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return 0, false
	}
	v, err := strconv.Atoi(m[1])
	return v, err == nil && v > 0
}

func cleanSeriesName(value string) string {
	value = reYearPrefix.ReplaceAllString(value, "")
	value = reYearSuffix.ReplaceAllString(value, "")
	value = reSeparators.ReplaceAllString(value, " ")
	value = strings.Trim(value, " .-")
	return strings.Join(strings.Fields(value), " ")
}

// normalizeVariantQualifier приводит скобочное уточнение имени файла
// ("(Devil's Reign)", "(recolor)") к каноническому виду для сравнения
// вариантов одного выпуска: lowercase, единичные пробелы.
func normalizeVariantQualifier(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(value)), " "))
}

// normalizeIssueNumber убирает ведущие нули у числовой части номера
// ("001" → "1", "011a" → "11a", "01-06" → "1-6"), сохраняя дробную
// часть и суффиксы.
func normalizeIssueNumber(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, "-", 2)
	for i, part := range parts {
		part = strings.TrimSpace(part)
		j := 0
		for j < len(part) && part[j] == '0' && j+1 < len(part) && part[j+1] >= '0' && part[j+1] <= '9' {
			j++
		}
		parts[i] = part[j:]
	}
	return strings.Join(parts, "-")
}

func isLetterChapter(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 'A' && value[i] <= 'Z' || value[i] >= 'a' && value[i] <= 'z' {
			return true
		}
	}
	return false
}

func isYearString(value string) bool {
	_, ok := parseLeadingYear(value)
	return ok && len(strings.TrimSpace(value)) <= 11
}

func parseLeadingYear(value string) (int, bool) {
	m := reYearPrefix.FindStringSubmatch(value)
	if m == nil {
		return 0, false
	}
	y, err := strconv.Atoi(m[1])
	return y, err == nil
}

func parseTrailingYear(value string) (int, bool) {
	m := reYearSuffix.FindStringSubmatch(value)
	if m == nil {
		return 0, false
	}
	y, err := strconv.Atoi(m[1])
	return y, err == nil
}

// parseNumberPrefix разбирает числовой префикс номера ("25.5", "11a",
// "1-6") в дробное float-значение для сортировки. Диапазон "1-6"
// сортируется по началу диапазона, суффикс-буква добавляет 0.001..0.026.
func parseNumberPrefix(raw string) (float64, bool) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexAny(raw, "-–—"); i > 0 {
		raw = strings.TrimSpace(raw[:i])
	}
	letterOffset := 0.0
	if len(raw) > 1 {
		last := raw[len(raw)-1]
		if last >= 'a' && last <= 'z' {
			letterOffset = float64(last-'a'+1) / 1000.0
			raw = raw[:len(raw)-1]
		}
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	return value + letterOffset, true
}

func parseDecimalSort(raw string) *float64 {
	if value, ok := parseNumberPrefix(raw); ok {
		return &value
	}
	return nil
}

func floatPtr(raw string) *float64 {
	return parseDecimalSort(raw)
}

func normalizeRange(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, sep := range []string{"–", "—"} {
		raw = strings.ReplaceAll(raw, sep, "-")
	}
	if i := strings.Index(raw, "-"); i > 0 {
		return strings.TrimSpace(raw[:i]) + "-" + strings.TrimSpace(raw[i+1:])
	}
	return raw
}

func normalizeSeriesKey(folderPath string) string {
	return strings.ToLower(strings.ReplaceAll(path.Clean(folderPath), "\\", "/"))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// BuildSortKey формирует детерминированный ключ порядка чтения внутри
// серии: обычные выпуски по тому/номеру, затем спецвыпуски по году/номеру.
func BuildSortKey(match FileMatch) string {
	kindRank := 0
	if match.IsSpecial {
		kindRank = 1
	}
	// Выпуски без номера тома (например, не вышедшие в томах главы из папки
	// VolXX или одиночные файлы глав вне папок томов) должны идти после
	// пронумерованных томов, а не перед томом 1. Внутри общей для них
	// «бестомной» зоны они сортируются по номеру главы/выпуска. Явный Vol 0
	// (VolumeSort != nil) по-прежнему остаётся в начале.
	vol := 1e10 // vol*10000 = 100000000000000 — 15 знаков, строго больше реальных томов
	if match.VolumeSort != nil {
		vol = *match.VolumeSort
	}
	num := 1e9
	if match.NumberSort != nil {
		num = *match.NumberSort
	} else if match.ChapterSort != nil {
		num = *match.ChapterSort
	} else if match.IsSpecial {
		num = 0
	}
	return fmt.Sprintf("%d:%015d:%015d:%04d:%s:%s:%s",
		kindRank,
		int64(vol*10000+0.5),
		int64(num*10000+0.5),
		match.Version,
		normalizeVariantQualifier(match.Subtitle),
		match.Number,
		match.Title,
	)
}
