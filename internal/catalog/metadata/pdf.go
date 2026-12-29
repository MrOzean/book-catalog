package metadata

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// Парсер PDF ориентирован на чтение метаданных импорта (document properties
// из Info-словаря и XMP-пакет /Metadata), а не на полный разбор всех страниц.
// Внешние зависимости не нужны: PDF-парсер работает поверх io.ReaderAt и
// читает ограниченные окна файла (начало + хвост), чтобы не загружать в
// память сканы по сотне мегабайт. Метаданные PDF считаются подсказкой:
// пользовательские правки каталога и приоритет каталога поверх файла
// сохраняются внешним контуром импорта.
const (
	// pdfMaxTailWindow — сколько байт с конца файла сканируется на объекты
	// и trailer/xref: Info и Catalog в классических PDF лежат перед xref.
	pdfMaxTailWindow = 16 << 20
	// pdfMaxHeadWindow — окно с начала файла: XMP /Metadata и первый Catalog
	// при линейном (linearized) PDF находятся ближе к началу.
	pdfMaxHeadWindow = 2 << 20
	// pdfMaxStreamBytes — потолок распакованного потока (ObjStm / XMP):
	// защита от decompression bomb в метаданных.
	pdfMaxObjStmDecoded = 32 << 20
	pdfMaxXMPDecoded    = 8 << 20
	pdfMaxTotalObjStm   = 64 << 20
	pdfMaxObjectStreams = 128
	// pdfMaxStringRunes — предел длины одного поля, чтобы мусорная строка
	// на мегабайты не попала в индекс каталога.
	pdfMaxStringRunes = 8000
)

// pdfNS — XML namespace-ы стандартного XMP-пакета (PDF 32000-1, Annex F).
var pdfNS = map[string]string{
	"dc":    "http://purl.org/dc/elements/1.1/",
	"pdf":   "http://ns.adobe.com/pdf/1.3/",
	"xmp":   "http://ns.adobe.com/xap/1.0/",
	"rdf":   "http://www.w3.org/1999/02/22-rdf-syntax-ns#",
	"prism": "http://prismstandard.org/namespaces/basic/2.0/",
}

var (
	rePDFHeader   = []byte("%PDF-")
	rePDFObject   = regexp.MustCompile(`(\d{1,10})[ \t\r\n]+(\d{1,10})[ \t\r\n]+obj`)
	rePDFRef      = regexp.MustCompile(`^\s*(\d{1,10})[ \t\r\n]+(\d{1,10})[ \t\r\n]+R\b`)
	rePDFInt      = regexp.MustCompile(`^\s*([+-]?\d{1,12})\b`)
	rePDFDateYear = regexp.MustCompile(`^D:(\d{4})`)
	rePDFISBN     = regexp.MustCompile(`(?:ISBN[-\s:]*(?:-1[03])?:?\s*)?((?:97[89][-\s]?)?(?:\d[-\s]?){9}[\dXx])`)
)

type pdfObject struct {
	num    int
	gen    int
	body   []byte
	stream []byte
}

type pdfXMP struct {
	Title       string
	Creators    []string
	Description string
	Keywords    string
	Author      string
	CreateDate  string
	Identifiers []string
}

// ParsePDF извлекает метаданные PDF из Info-словаря и XMP-пакета.
// Файл обязан начинаться с сигнатуры %PDF- в первых 1024 байтах (ISO 32000).
// Если структура xref/ObjStm нечитаема, но сигнатура верна, возвращается
// лучшее из найденного (пустые поля добираются заголовком из имени файла).
func ParsePDF(reader io.ReaderAt, size int64) (Metadata, error) {
	if size <= 0 {
		return Metadata{}, errors.New("empty PDF file")
	}
	headerLen := min64(size, 1024)
	header := make([]byte, headerLen)
	if _, err := reader.ReadAt(header, 0); err != nil && !errors.Is(err, io.EOF) {
		return Metadata{}, fmt.Errorf("read PDF header: %w", err)
	}
	if !bytes.Contains(header, rePDFHeader) {
		return Metadata{}, errors.New("PDF header %PDF- not found")
	}

	headLen := min64(size, pdfMaxHeadWindow)
	head := make([]byte, headLen)
	if _, err := reader.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return Metadata{}, fmt.Errorf("read PDF head window: %w", err)
	}
	var tail []byte
	tailOffset := headLen
	if size > headLen {
		tailOffset = max64(0, size-pdfMaxTailWindow)
		tailLen := size - tailOffset
		tail = make([]byte, tailLen)
		if _, err := reader.ReadAt(tail, tailOffset); err != nil && !errors.Is(err, io.EOF) {
			return Metadata{}, fmt.Errorf("read PDF tail window: %w", err)
		}
	}

	objects := make(map[int]*pdfObject)
	collectPDFObjects(head, objects)
	if len(tail) > 0 {
		collectPDFObjects(tail, objects)
	}
	expandPDFObjectStreams(objects)

	// Trailer /Info и /Root ищем по последнему вхождению в хвосте (с учётом
	// incremental updates: свежие объекты дописываются в конец файла).
	searchTail := tail
	if len(searchTail) == 0 {
		searchTail = head
	}
	infoRef, rootRef, encrypted, encryptMetadata := findPDFTrailerRefs(searchTail, objects)

	var result Metadata
	var catalogBody []byte
	if obj, ok := objects[rootRef]; ok {
		catalogBody = obj.body
	} else {
		// Нет прямого Root (линейный/битый trailer) — ищем /Type /Catalog.
		for _, obj := range objects {
			if rePDFCatalog.Match(obj.body) {
				catalogBody = obj.body
				break
			}
		}
	}
	if catalogBody != nil {
		if lang, ok := pdfDictString(catalogBody, "Lang"); ok {
			result.Language = normalizeLanguageTag(lang)
		}
	}

	if !encrypted && infoRef != 0 {
		if infoObj, ok := objects[infoRef]; ok {
			fillMetadataFromInfo(&result, infoObj.body)
		}
	}

	// XMP добирает поля, которых нет в Info (и списки авторов чище через dc:creator).
	if xmpData := extractPDFXMP(catalogBody, objects, !encrypted || !encryptMetadata); len(xmpData) > 0 {
		mergePDFXMP(&result, parseXMPPacket(xmpData))
	}

	if result.Title == "" {
		logger().Warn("PDF has no title metadata")
	}
	result.normalize()
	return result, nil
}

var rePDFCatalog = regexp.MustCompile(`/Type\s*/Catalog\b`)

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// collectPDFObjects сканирует инкрементные объекты `N G obj ... endobj`.
// При совпадении позже встреченный объект перезаписывает прежний (порядок
// incremental update в PDF — от старого к новому). Объекты внутри бинарных
// потоков пропускаются за счёт прыжка курсора за endobj.
func collectPDFObjects(buf []byte, dst map[int]*pdfObject) {
	pos := 0
	for pos < len(buf) {
		match := rePDFObject.FindSubmatchIndex(buf[pos:])
		if match == nil {
			return
		}
		start := pos + match[0]
		// Гарантия, что номер объекта не склеен с предыдущей цифрой.
		if start > 0 && buf[start-1] >= '0' && buf[start-1] <= '9' {
			pos = start + 1
			continue
		}
		num, err1 := strconv.Atoi(string(buf[pos+match[2] : pos+match[3]]))
		gen, err2 := strconv.Atoi(string(buf[pos+match[4] : pos+match[5]]))
		bodyStart := pos + match[1]
		if err1 != nil || err2 != nil || num <= 0 {
			pos = bodyStart
			continue
		}

		obj, nextPos, ok := readPDFObjectAt(buf, num, gen, bodyStart)
		if ok {
			dst[obj.num] = obj
			pos = nextPos
		} else {
			pos = bodyStart
		}
	}
}

// readPDFObjectAt разбирает одно тело объекта, отделяя словарь от потока.
func readPDFObjectAt(buf []byte, num, gen int, bodyStart int) (*pdfObject, int, bool) {
	const maxHeaderScan = 1 << 20
	searchLimit := min64(int64(len(buf)-bodyStart), maxHeaderScan)
	region := buf[bodyStart : bodyStart+int(searchLimit)]

	endObjRel := bytes.Index(region, []byte("endobj"))
	streamRel := indexPDFStreamKeyword(region)

	if streamRel >= 0 && (endObjRel < 0 || streamRel < endObjRel) {
		// Словарь заканчивается перед ключевым словом stream.
		dictEnd := streamRel
		rest := buf[bodyStart+streamRel+len("stream"):]
		// После stream идёт CRLF или LF (одиночный CR по спеке не допускается,
		// но встречается — обрабатываем и его).
		dataStartRel := 0
		for dataStartRel < len(rest) && dataStartRel < 4 && (rest[dataStartRel] == ' ' || rest[dataStartRel] == '\t') {
			dataStartRel++
		}
		if dataStartRel < len(rest) && rest[dataStartRel] == '\r' {
			dataStartRel++
			if dataStartRel < len(rest) && rest[dataStartRel] == '\n' {
				dataStartRel++
			}
		} else if dataStartRel < len(rest) && rest[dataStartRel] == '\n' {
			dataStartRel++
		} else {
			// Нет корректного окончания строки после stream — считаем поток пустым.
			dataStartRel = 0
		}
		dataStart := bodyStart + streamRel + len("stream") + dataStartRel
		dataEnd := -1
		if length, ok := pdfDictInt(buf[bodyStart:bodyStart+dictEnd], "Length"); ok && length >= 0 && length <= pdfMaxObjStmDecoded*4 {
			candidate := dataStart + length
			if candidate <= len(buf) {
				dataEnd = candidate
			}
		}
		if dataEnd < 0 {
			tailRegion := buf[dataStart:min64(int64(len(buf)), int64(dataStart)+pdfMaxObjStmDecoded+64)]
			idx := bytes.Index(tailRegion, []byte("endstream"))
			if idx < 0 {
				return nil, bodyStart + 1, false
			}
			dataEnd = dataStart + idx
		}
		obj := &pdfObject{
			num:    num,
			gen:    gen,
			body:   bytes.TrimSpace(buf[bodyStart : bodyStart+dictEnd]),
			stream: buf[dataStart:dataEnd],
		}
		// Ищем endobj после конца данных (перескакивая endstream).
		afterData := buf[dataEnd:min64(int64(len(buf)), int64(dataEnd)+64)]
		if idx := bytes.Index(afterData, []byte("endobj")); idx >= 0 {
			return obj, dataEnd + idx + len("endobj"), true
		}
		return obj, dataEnd, true
	}

	if endObjRel < 0 {
		return nil, bodyStart + 1, false
	}
	return &pdfObject{
		num:  num,
		gen:  gen,
		body: bytes.TrimSpace(buf[bodyStart : bodyStart+endObjRel]),
	}, bodyStart + endObjRel + len("endobj"), true
}

// indexPDFStreamKeyword находит отдельное слово stream до endobj (не stream внутри строки/комментария).
func indexPDFStreamKeyword(region []byte) int {
	for from := 0; from < len(region); {
		rel := bytes.Index(region[from:], []byte("stream"))
		if rel < 0 {
			return -1
		}
		idx := from + rel
		// Проверяем, что перед stream не имя-ключ вроде /Datastream.
		beforeOK := idx == 0 || isPDFDelimiter(region[idx-1]) || isPDFSpace(region[idx-1])
		after := idx + len("stream")
		afterOK := after < len(region) && (isPDFDelimiter(region[after]) || isPDFSpace(region[after]))
		if beforeOK && afterOK {
			return idx
		}
		from = idx + len("stream")
	}
	return -1
}

func isPDFSpace(b byte) bool {
	return b == 0x00 || b == 0x09 || b == 0x0A || b == 0x0C || b == 0x0D || b == 0x20
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isPDFRegularChar(b byte) bool {
	return !isPDFSpace(b) && !isPDFDelimiter(b)
}

// expandPDFObjectStreams распаковывает /ObjStm (PDF 1.5+): словари Info и Catalog
// в современных PDF часто сжаты внутри контейнеров объектов и не видны как
// отдельные `N G obj`.
func expandPDFObjectStreams(objects map[int]*pdfObject) {
	streamIDs := make([]int, 0)
	for id, obj := range objects {
		if len(obj.stream) > 0 && len(pdfDictName(obj.body, "Type")) > 0 &&
			pdfDictNameEquals(obj.body, "Type", "ObjStm") {
			streamIDs = append(streamIDs, id)
		}
	}
	if len(streamIDs) > pdfMaxObjectStreams {
		streamIDs = streamIDs[:pdfMaxObjectStreams]
	}
	totalDecoded := 0
	for _, id := range streamIDs {
		if totalDecoded >= pdfMaxTotalObjStm {
			return
		}
		obj := objects[id]
		n, okN := pdfDictInt(obj.body, "N")
		first, okFirst := pdfDictInt(obj.body, "First")
		if !okN || !okFirst || n <= 0 || n > 100000 || first <= 0 {
			continue
		}
		decoded, ok := decodePDFStream(obj, pdfMaxObjStmDecoded)
		if !ok {
			continue
		}
		totalDecoded += len(decoded)
		if first >= len(decoded) {
			continue
		}
		headerNums := parsePDFIntList(decoded[:first], 2*n)
		if len(headerNums) < 2*n {
			continue
		}
		pairs := make([][2]int, n)
		validCount := 0
		for i := 0; i < n; i++ {
			objNum, off := headerNums[2*i], headerNums[2*i+1]
			if objNum <= 0 || off < 0 || first+off > len(decoded) {
				pairs[i] = [2]int{-1, 0}
				continue
			}
			pairs[i] = [2]int{objNum, first + off}
			validCount++
		}
		if validCount == 0 {
			continue
		}
		// Границы вложенных объектов — позиции следующего валидного элемента.
		positions := make([]int, 0, n)
		for i := 0; i < n; i++ {
			if pairs[i][0] > 0 {
				positions = append(positions, pairs[i][1])
			}
		}
		sort.Ints(positions)
		for i := 0; i < n; i++ {
			objNum, start := pairs[i][0], pairs[i][1]
			if objNum <= 0 {
				continue
			}
			nextIdx := sort.SearchInts(positions, start+1)
			end := len(decoded)
			if nextIdx < len(positions) {
				end = positions[nextIdx]
			}
			body := bytes.TrimSpace(decoded[start:end])
			// В ObjStm лежат только словари и примитивы, без stream-слов.
			dst := &pdfObject{num: objNum, gen: 0, body: body}
			objects[objNum] = dst
		}
	}
}

func parsePDFIntList(data []byte, limit int) []int {
	out := make([]int, 0, limit)
	i := 0
	for i < len(data) && len(out) < limit {
		for i < len(data) && (isPDFSpace(data[i]) || data[i] == '\n' || data[i] == '\r') {
			i++
		}
		start := i
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
		if start == i {
			// Нецифровой токен в заголовке ObjStm — пропускаем его до пробела.
			for i < len(data) && !isPDFSpace(data[i]) {
				i++
			}
			if len(out) > 0 {
				return out
			}
			continue
		}
		v, err := strconv.Atoi(string(data[start:i]))
		if err != nil {
			return out
		}
		out = append(out, v)
	}
	return out
}

// decodePDFStream применяет фильтры потока из /Filter (FlateDecode, ASCII85Decode,
// ASCIIHexDecode, по цепочке в указанном порядке) с жёстким потолком выхода.
func decodePDFStream(obj *pdfObject, maxBytes int64) ([]byte, bool) {
	if len(obj.stream) == 0 {
		return nil, false
	}
	data := obj.stream
	filters := pdfDictFilterNames(obj.body)
	for _, name := range filters {
		switch name {
		case "FlateDecode":
			out, ok := inflatePDFBytes(data, maxBytes)
			if !ok {
				return nil, false
			}
			data = out
		case "ASCII85Decode", "A85":
			trimmed := bytes.TrimSpace(data)
			trimmed = bytes.TrimPrefix(trimmed, []byte("<~"))
			trimmed = bytes.TrimSuffix(trimmed, []byte("~>"))
			capLen := int(min64(maxBytes, int64(len(trimmed))*2+64))
			out := make([]byte, capLen)
			n, _, err := ascii85.Decode(out, trimmed, true)
			if err != nil || n > int(maxBytes) {
				return nil, false
			}
			data = out[:n]
		case "ASCIIHexDecode", "AHx":
			trimmed := bytes.TrimSpace(data)
			if idx := bytes.IndexByte(trimmed, '>'); idx >= 0 {
				trimmed = trimmed[:idx]
			}
			trimmed = bytes.Map(func(r rune) rune {
				if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
					return -1
				}
				return r
			}, trimmed)
			if len(trimmed)%2 == 1 {
				trimmed = append(trimmed, '0')
			}
			if int64(len(trimmed)/2) > maxBytes {
				return nil, false
			}
			out := make([]byte, hex.DecodedLen(len(trimmed)))
			n, err := hex.Decode(out, trimmed)
			if err != nil {
				return nil, false
			}
			data = out[:n]
		default:
			// Неизвестная или не поддерживаемая цепочка (LZW/DCT/JPX/CCITT) —
			// не притворяемся, что распаковали её корректно.
			return nil, false
		}
	}
	return data, true
}

func inflatePDFBytes(data []byte, maxBytes int64) ([]byte, bool) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, maxBytes+1))
	if err != nil || int64(len(out)) > maxBytes {
		return nil, false
	}
	return out, true
}

func pdfDictFilterNames(body []byte) []string {
	raw := pdfDictRawValue(body, "Filter")
	if len(raw) == 0 {
		return nil
	}
	trimmed := skipPDFSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var names []string
		for i := 1; i < len(trimmed); i++ {
			if trimmed[i] == ']' {
				break
			}
			if trimmed[i] == '/' {
				name, next := pdfNameToken(trimmed[i:])
				names = append(names, name)
				i += next - 1
			}
		}
		return names
	}
	if trimmed[0] == '/' {
		name, _ := pdfNameToken(trimmed)
		return []string{name}
	}
	return nil
}

func pdfNameToken(s []byte) (string, int) {
	// s[0] == '/'
	end := 1
	for end < len(s) && isPDFRegularChar(s[end]) {
		end++
	}
	return decodePDFNameEscapes(string(s[1:end])), end
}

// decodePDFNameEscapes превращает #XX-эскейпы в байты PDF-имени.
func decodePDFNameEscapes(name string) string {
	if !strings.ContainsRune(name, '#') {
		return name
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] == '#' && i+2 < len(name) {
			if v, err := strconv.ParseUint(name[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(name[i])
	}
	return b.String()
}

// pdfDictRawValue возвращает срез начала значения ключа словаря, пропуская
// совпадения внутри литеральных/hex-строк, вложенных словарей и массивов.
func pdfDictRawValue(dict []byte, key string) []byte {
	i := 0
	dictDepth := 0
	arrayDepth := 0
	for i < len(dict) {
		c := dict[i]
		switch {
		case c == '%':
			for i < len(dict) && dict[i] != '\n' && dict[i] != '\r' {
				i++
			}
		case c == '(':
			_, next := parsePDFLiteralBytes(dict[i:])
			i += maxInt(next, 1)
			continue
		case c == '<' && i+1 < len(dict) && dict[i+1] != '<':
			_, next := parsePDFHexBytes(dict[i:])
			i += maxInt(next, 1)
			continue
		case c == '<' && i+1 < len(dict) && dict[i+1] == '<':
			dictDepth++
			i += 2
			continue
		case c == '>' && i+1 < len(dict) && dict[i+1] == '>':
			dictDepth--
			if dictDepth < 0 {
				return nil
			}
			i += 2
			continue
		case c == '[':
			arrayDepth++
		case c == ']' && arrayDepth > 0:
			arrayDepth--
		case c == '/' && dictDepth == 1 && arrayDepth == 0:
			name, next := pdfNameToken(dict[i:])
			if name == key {
				return dict[i+next:]
			}
			i += next
			continue
		}
		i++
	}
	return nil
}

func pdfDictInt(dict []byte, key string) (int, bool) {
	raw := pdfDictRawValue(dict, key)
	match := rePDFInt.FindSubmatch(skipPDFSpace(raw))
	if match == nil {
		return 0, false
	}
	v, err := strconv.Atoi(string(match[1]))
	return v, err == nil
}

func pdfDictRef(dict []byte, key string) int {
	raw := pdfDictRawValue(dict, key)
	match := rePDFRef.FindSubmatch(raw)
	if match == nil {
		return 0
	}
	v, err := strconv.Atoi(string(match[1]))
	if err != nil {
		return 0
	}
	return v
}

func pdfDictName(dict []byte, key string) string {
	raw := skipPDFSpace(pdfDictRawValue(dict, key))
	if len(raw) == 0 || raw[0] != '/' {
		return ""
	}
	name, _ := pdfNameToken(raw)
	return name
}

func pdfDictNameEquals(dict []byte, key, want string) bool {
	return pdfDictName(dict, key) == want
}

func pdfDictString(dict []byte, key string) (string, bool) {
	raw := skipPDFSpace(pdfDictRawValue(dict, key))
	if len(raw) == 0 {
		return "", false
	}
	var bytesVal []byte
	switch {
	case raw[0] == '(':
		bytesVal, _ = parsePDFLiteralBytes(raw)
	case raw[0] == '<' && (len(raw) < 2 || raw[1] != '<'):
		bytesVal, _ = parsePDFHexBytes(raw)
	default:
		return "", false
	}
	text := decodePDFDocString(bytesVal)
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	return text, true
}

func skipPDFSpace(s []byte) []byte {
	for len(s) > 0 {
		if isPDFSpace(s[0]) {
			s = s[1:]
			continue
		}
		if s[0] == '%' {
			i := 0
			for i < len(s) && s[i] != '\n' && s[i] != '\r' {
				i++
			}
			s = s[i:]
			continue
		}
		break
	}
	return s
}

// parsePDFLiteralBytes разбирает `(...)` с учётом вложенных скобок, escapes и
// octal-кодов. Возвращает байты до интерпретации кодировки и число потреблённых байт.
func parsePDFLiteralBytes(s []byte) ([]byte, int) {
	if len(s) == 0 || s[0] != '(' {
		return nil, 0
	}
	out := make([]byte, 0, minInt(len(s), 1024))
	depth := 1
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			if i+1 >= len(s) {
				break
			}
			next := s[i+1]
			switch next {
			case 'n':
				out = append(out, '\n')
				i++
			case 'r':
				out = append(out, '\r')
				i++
			case 't':
				out = append(out, '\t')
				i++
			case 'b':
				out = append(out, '\b')
				i++
			case 'f':
				out = append(out, '\f')
				i++
			case '(', ')', '\\':
				out = append(out, next)
				i++
			case '\r':
				// Перевод строки через обратный слэш не входит в строку.
				i++
				if i+1 < len(s) && s[i+1] == '\n' {
					i++
				}
			case '\n':
				i++
			default:
				if next >= '0' && next <= '7' {
					val := int(next - '0')
					used := 1
					for used < 3 && i+1+used < len(s) && s[i+1+used] >= '0' && s[i+1+used] <= '7' {
						val = val*8 + int(s[i+1+used]-'0')
						used++
					}
					out = append(out, byte(val))
					i += used
				} else {
					out = append(out, next)
					i++
				}
			}
			continue
		}
		if c == '(' {
			depth++
			out = append(out, c)
			continue
		}
		if c == ')' {
			depth--
			if depth == 0 {
				return out, i + 1
			}
			out = append(out, c)
			continue
		}
		out = append(out, c)
	}
	return out, len(s)
}

func parsePDFHexBytes(s []byte) ([]byte, int) {
	// s[0] == '<' и не '<<'
	var hexChars []byte
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '>' {
			if len(hexChars)%2 == 1 {
				hexChars = append(hexChars, '0')
			}
			out := make([]byte, hex.DecodedLen(len(hexChars)))
			n, err := hex.Decode(out, hexChars)
			if err != nil {
				return nil, i + 1
			}
			return out[:n], i + 1
		}
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexChars = append(hexChars, c)
		}
	}
	return nil, len(s)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// PDFDocEncoding по таблице ISO 32000-1 Annex D (нулевые элементы ниже означают,
// что байт остаётся сам собой — ASCII/Latin-1; в 0x80..0x9E заполнены отличия).
var pdfDocEncodingHigh = [32]rune{
	0x2022, 0x2020, 0x2021, 0x2026, 0x2014, 0x2013, 0x0192, 0x2044,
	0x2039, 0x203A, 0x2212, 0x2030, 0x201E, 0x201C, 0x201D, 0x2018,
	0x2019, 0x201A, 0x2122, 0xFB01, 0xFB02, 0x0141, 0x0152, 0x0160,
	0x0178, 0x017D, 0x0131, 0x0142, 0x0153, 0x0161, 0x017E, 0x20AC,
}

var pdfDocEncodingLow = [8]rune{0x2D8, 0x2C7, 0x2C6, 0x2D9, 0x2DD, 0x2DB, 0x2DA, 0x2DC}

// decodePDFDocString декодирует PDF text string: UTF-16BE (FE FF), UTF-16LE
// (FF FE), UTF-8 BOM (EF BB BF, PDF 2.0) либо PDFDocEncoding.
func decodePDFDocString(b []byte) string {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		if s, ok := decodeUTF8Clean(b[3:]); ok {
			return s
		}
	}
	if len(b) >= 2 && ((b[0] == 0xFE && b[1] == 0xFF) || (b[0] == 0xFF && b[1] == 0xFE)) {
		bigEndian := b[0] == 0xFE
		payload := b[2:]
		payload = payload[:len(payload)&^1]
		u16 := make([]uint16, len(payload)/2)
		for i := 0; i < len(u16); i++ {
			if bigEndian {
				u16[i] = uint16(payload[2*i])<<8 | uint16(payload[2*i+1])
			} else {
				u16[i] = uint16(payload[2*i+1])<<8 | uint16(payload[2*i])
			}
		}
		s := string(utf16.Decode(u16))
		return strings.ToValidUTF8(s, "")
	}
	var sb strings.Builder
	for i := 0; i < len(b); i++ {
		c := b[i]
		// Как и pdf.js, пропускаем непечатаемые ESC-блоки (^[(B и др.) из шрифтов/принтеров.
		if c == 0x1B {
			for i+1 < len(b) && b[i+1] != 0x1B {
				i++
			}
			if i+1 < len(b) {
				i++
			}
			continue
		}
		switch {
		case c >= 0x80 && c <= 0x9F && pdfDocEncodingHigh[c-0x80] != 0:
			sb.WriteRune(pdfDocEncodingHigh[c-0x80])
		case c >= 0x18 && c <= 0x1F:
			sb.WriteRune(pdfDocEncodingLow[c-0x18])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return strings.ToValidUTF8(sb.String(), "")
}

func decodeUTF8Clean(b []byte) (string, bool) {
	if utf8.Valid(b) {
		return string(b), true
	}
	return strings.ToValidUTF8(string(b), " "), true
}

// findPDFTrailerRefs ищет /Info, /Root и /Encrypt по классическому trailer
// (от последнего к первому) и по словарям xref-потоков /Type /XRef.
func findPDFTrailerRefs(tail []byte, objects map[int]*pdfObject) (infoRef, rootRef int, encrypted, encryptMetadata bool) {
	encryptMetadata = true // По умолчанию /EncryptMetadata true (ISO 32000-1 7.6.3).
	var foundInfo, foundRoot bool
	encryptDictRef := 0

	// Классические trailer-дикты снизу вверх по позиции в хвосте.
	var trailerDicts [][]byte
	for searchFrom := 0; searchFrom < len(tail); {
		idx := bytes.Index(tail[searchFrom:], []byte("trailer"))
		if idx < 0 {
			break
		}
		abs := searchFrom + idx
		beforeOK := abs == 0 || !isPDFRegularChar(tail[abs-1])
		after := abs + len("trailer")
		rest := skipPDFSpace(tail[after:])
		if beforeOK && len(rest) >= 2 && rest[0] == '<' && rest[1] == '<' {
			dictStart := after + (len(tail[after:]) - len(rest))
			if dict := extractBalancedPDFDict(tail, dictStart); dict != nil {
				trailerDicts = append(trailerDicts, dict)
			}
		}
		searchFrom = abs + len("trailer")
	}

	applyTrailerDict := func(dict []byte) {
		if !foundInfo {
			if ref := pdfDictRef(dict, "Info"); ref > 0 {
				infoRef = ref
				foundInfo = true
			}
		}
		if !foundRoot {
			if ref := pdfDictRef(dict, "Root"); ref > 0 {
				rootRef = ref
				foundRoot = true
			}
		}
		if encryptDictRef == 0 {
			if ref := pdfDictRef(dict, "Encrypt"); ref > 0 {
				encryptDictRef = ref
				encrypted = true
			}
		}
	}
	for i := len(trailerDicts) - 1; i >= 0; i-- {
		applyTrailerDict(trailerDicts[i])
	}

	// XRef-потоки PDF 1.5+: берём словари /Type /XRef.
	for _, obj := range objects {
		if (!foundRoot || !foundInfo || encryptDictRef == 0) && pdfDictNameEquals(obj.body, "Type", "XRef") {
			applyTrailerDict(obj.body)
		}
	}

	// /EncryptMetadata false из словаря шифрования означает незашифрованный XMP.
	if encrypted {
		if encObj, ok := objects[encryptDictRef]; ok {
			raw := skipPDFSpace(pdfDictRawValue(encObj.body, "EncryptMetadata"))
			if bytes.HasPrefix(raw, []byte("false")) {
				encryptMetadata = false
			}
		}
	}
	return infoRef, rootRef, encrypted, encryptMetadata
}

// extractBalancedPDFDict вырезает сбалансированный `<< ... >>` словарь с учётом строк и hex-строк.
func extractBalancedPDFDict(buf []byte, start int) []byte {
	if start < 0 || start+1 >= len(buf) || buf[start] != '<' || buf[start+1] != '<' {
		return nil
	}
	depth := 0
	for i := start; i < len(buf)-1; {
		switch {
		case buf[i] == '%':
			for i < len(buf) && buf[i] != '\n' && buf[i] != '\r' {
				i++
			}
		case buf[i] == '(':
			_, n := parsePDFLiteralBytes(buf[i:])
			i += maxInt(n, 1)
		case buf[i] == '<' && buf[i+1] != '<':
			_, n := parsePDFHexBytes(buf[i:])
			i += maxInt(n, 1)
		case buf[i] == '<' && buf[i+1] == '<':
			depth++
			if depth > 64 {
				return nil
			}
			i += 2
		case buf[i] == '>' && buf[i+1] == '>':
			depth--
			i += 2
			if depth == 0 {
				return buf[start:i]
			}
		default:
			i++
		}
	}
	return nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func fillMetadataFromInfo(result *Metadata, dict []byte) {
	if title, ok := pdfDictString(dict, "Title"); ok {
		clean := cleanPDFText(title, 500)
		// «Печать в PDF» из браузеров часто пишет в Title URL страницы вместо
		// заголовка (http://..., data:text/html;base64,...). Такой URL —
		// не название книги: оставляем пустым, сработает fallback из имени файла.
		if !looksLikeURL(clean) {
			result.Title = clean
		}
	}
	if author, ok := pdfDictString(dict, "Author"); ok {
		result.Authors = splitPDFAuthors(author)
	}
	keywordsRaw, _ := pdfDictString(dict, "Keywords")
	subjectRaw, _ := pdfDictString(dict, "Subject")
	if subjectRaw != "" {
		clean := htmlToText(strings.TrimSpace(subjectRaw))
		result.Annotation = normalizeAnnotation([]string{clean})
	}
	if keywordsRaw != "" {
		result.Keywords = splitPDFKeywords(keywordsRaw)
	}
	creationDate := ""
	if date, ok := pdfDictString(dict, "CreationDate"); ok {
		creationDate = date
	}
	result.Year = yearFromPDFDate(creationDate)
	if isbn, ok := pdfDictString(dict, "ISBN"); ok {
		if norm := normalizeISBN(isbn); validISBNChecksum(norm) {
			result.ISBN = norm
		}
	}
	// ISBN нередко записан в Keywords или Subject технических изданий.
	if result.ISBN == "" {
		for _, src := range []string{keywordsRaw, subjectRaw} {
			if isbn := findISBNInText(src); isbn != "" {
				result.ISBN = isbn
				break
			}
		}
	}
}

func yearFromPDFDate(value string) int {
	value = strings.TrimSpace(value)
	if m := rePDFDateYear.FindStringSubmatch(value); m != nil {
		y, _ := strconv.Atoi(m[1])
		if y >= 1000 && y <= 2200 {
			return y
		}
		return 0
	}
	// ISO-подобная дата XMP (2005-06-01T...).
	if len(value) >= 4 && value[4] == '-' {
		y, _ := strconv.Atoi(value[:4])
		if y >= 1000 && y <= 2200 {
			return y
		}
	}
	return 0
}

func looksLikeURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.Contains(lower, "://") || strings.HasPrefix(lower, "data:")
}

func cleanPDFText(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > maxRunes {
		s = string(runes[:maxRunes])
	}
	// Одиночные «битые» PDF-названия-заглушки из экспортёров не затирают fallback.
	if strings.EqualFold(s, "untitled") || strings.EqualFold(s, "no title") {
		return ""
	}
	return s
}

func splitPDFAuthors(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ';' || r == '\n' || r == '\r'
	})
	authors := make([]string, 0, len(fields))
	for _, f := range fields {
		name := cleanPDFText(f, 200)
		if name != "" && !strings.EqualFold(name, "unknown") {
			authors = append(authors, name)
			if len(authors) >= 50 {
				break
			}
		}
	}
	return authors
}

func splitPDFKeywords(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		key := cleanPDFText(f, 100)
		if key != "" {
			keys = append(keys, key)
			if len(keys) >= 50 {
				break
			}
		}
	}
	return keys
}

func normalizeLanguageTag(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	lang = strings.ReplaceAll(lang, "_", "-")
	primary := lang
	if idx := strings.IndexByte(lang, '-'); idx > 0 {
		primary = lang[:idx]
	}
	if len(primary) < 2 || len(primary) > 3 {
		return ""
	}
	for i := 0; i < len(primary); i++ {
		if primary[i] < 'a' || primary[i] > 'z' {
			return ""
		}
	}
	return primary
}

// findISBNInText ищет первый ISBN с валидной контрольной суммой, чтобы
// случайные десятизначные числа из темы PDF не становились ISBN.
func findISBNInText(text string) string {
	for _, match := range rePDFISBN.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		norm := normalizeISBN(match[1])
		if validISBNChecksum(norm) {
			return norm
		}
	}
	return ""
}

func validISBNChecksum(s string) bool {
	switch len(s) {
	case 10:
		sum := 0
		for i := 0; i < 10; i++ {
			var v int
			if s[i] == 'X' {
				if i != 9 {
					return false
				}
				v = 10
			} else if s[i] >= '0' && s[i] <= '9' {
				v = int(s[i] - '0')
			} else {
				return false
			}
			sum += (10 - i) * v
		}
		return sum%11 == 0
	case 13:
		if s[:3] != "978" && s[:3] != "979" {
			return false
		}
		sum := 0
		for i := 0; i < 13; i++ {
			c := s[i]
			if c < '0' || c > '9' {
				return false
			}
			w := 1
			if i%2 == 1 {
				w = 3
			}
			sum += w * int(c-'0')
		}
		return sum%10 == 0
	}
	return false
}

// extractPDFXMP выбирает XMP-метаданные объекта /Metadata из Catalog либо
// первый подходящий XML-поток /Type /Metadata /Subtype /XML. Потоки могут быть
// не сжаты или FlateDecode.
func extractPDFXMP(catalogBody []byte, objects map[int]*pdfObject, allowXMLStream bool) []byte {
	if !allowXMLStream {
		return nil
	}
	if metaRef := pdfDictRef(catalogBody, "Metadata"); metaRef > 0 {
		if obj, ok := objects[metaRef]; ok && len(obj.stream) > 0 {
			if data, ok := decodePDFStream(obj, pdfMaxXMPDecoded); ok {
				return data
			}
		}
	}
	for _, obj := range objects {
		if !pdfDictNameEquals(obj.body, "Type", "Metadata") || len(obj.stream) == 0 {
			continue
		}
		if len(pdfDictName(obj.body, "Subtype")) > 0 && !pdfDictNameEquals(obj.body, "Subtype", "XML") {
			continue
		}
		if data, ok := decodePDFStream(obj, pdfMaxXMPDecoded); ok && bytes.Contains(data, []byte("xmpmeta")) {
			return data
		}
	}
	return nil
}

func mergePDFXMP(result *Metadata, xmp pdfXMP) {
	if result.Title == "" && xmp.Title != "" {
		clean := cleanPDFText(xmp.Title, 500)
		if !looksLikeURL(clean) {
			result.Title = clean
		}
	}
	if len(result.Authors) == 0 && len(xmp.Creators) > 0 {
		result.Authors = xmp.Creators
	} else if len(result.Authors) == 0 && xmp.Author != "" {
		result.Authors = splitPDFAuthors(xmp.Author)
	}
	if result.Annotation == "" && xmp.Description != "" {
		clean := htmlToText(strings.TrimSpace(xmp.Description))
		result.Annotation = normalizeAnnotation([]string{clean})
	}
	if len(result.Keywords) == 0 && xmp.Keywords != "" {
		result.Keywords = splitPDFKeywords(xmp.Keywords)
	}
	if result.Year == 0 && xmp.CreateDate != "" {
		result.Year = yearFromPDFDate(xmp.CreateDate)
	}
	if result.ISBN == "" {
		for _, id := range xmp.Identifiers {
			if isbn := findISBNInText(id); isbn != "" {
				result.ISBN = isbn
				break
			}
			if norm := normalizeISBN(id); validISBNChecksum(norm) {
				result.ISBN = norm
				break
			}
		}
	}
}

type xmpFrame struct {
	space  string
	local  string
	lang   string
	buf    strings.Builder
	lis    []xmpListItem
	isProp bool
}

type xmpListItem struct {
	lang string
	text string
}

func propRoleOf(space, local string) string {
	inNS := func(prefix string) bool { return space == "" || space == pdfNS[prefix] }
	switch {
	case local == "title" && inNS("dc"):
		return "dc:title"
	case local == "creator" && inNS("dc"):
		return "dc:creator"
	case local == "description" && inNS("dc"):
		return "dc:description"
	case local == "Keywords" && inNS("pdf"):
		return "pdf:Keywords"
	case local == "Author" && inNS("pdf"):
		return "pdf:Author"
	case local == "CreateDate" && inNS("xmp"):
		return "xmp:CreateDate"
	case (local == "identifier" && inNS("dc")) || (local == "ean13" && inNS("prism")):
		return "identifier"
	}
	return ""
}

func cleanXMPText(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// parseXMPPacket разбирает XMP-пакет XML-токенами: переживает произвольные
// префиксы rdf/dc/pdf, недочётные entities (Strict=false) и оба варианта
// записи — property-элементы и атрибуты на rdf:Description.
func parseXMPPacket(data []byte) pdfXMP {
	var out pdfXMP
	var titleByLang []xmpListItem
	creatorSeen := false
	descSeen := false
	keywordSeen := false

	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.CharsetReader = charset.NewReaderLabel

	var stack []*xmpFrame
	appendText := func(s string) {
		if len(stack) > 0 && strings.TrimSpace(s) != "" {
			stack[len(stack)-1].buf.WriteString(s)
			stack[len(stack)-1].buf.WriteByte(' ')
		}
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			frame := &xmpFrame{
				space:  t.Name.Space,
				local:  t.Name.Local,
				isProp: propRoleOf(t.Name.Space, t.Name.Local) != "",
			}
			for _, a := range t.Attr {
				if a.Name.Local == "lang" {
					frame.lang = a.Value
					continue
				}
				// Атрибутная форма свойств на rdf:Description (pdf:Keywords="...", xmp:CreateDate="...").
				switch propRoleOf(a.Name.Space, a.Name.Local) {
				case "pdf:Keywords":
					if !keywordSeen {
						out.Keywords = cleanXMPText(a.Value)
						keywordSeen = out.Keywords != ""
					}
				case "pdf:Author":
					if out.Author == "" {
						out.Author = cleanXMPText(a.Value)
					}
				case "xmp:CreateDate":
					if out.CreateDate == "" {
						out.CreateDate = strings.TrimSpace(a.Value)
					}
				case "identifier":
					out.Identifiers = append(out.Identifiers, cleanXMPText(a.Value))
				}
			}
			stack = append(stack, frame)
		case xml.CharData:
			appendText(string(t))
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			text := cleanXMPText(top.buf.String())
			role := propRoleOf(top.space, top.local)

			if top.local == "li" && role == "" {
				// Привязываем rdf:li к ближайшему родительскому property-элементу.
				for p := len(stack) - 1; p >= 0; p-- {
					if parentRole := propRoleOf(stack[p].space, stack[p].local); parentRole != "" {
						stack[p].lis = append(stack[p].lis, xmpListItem{lang: top.lang, text: text})
						break
					}
				}
				continue
			}
			if !top.isProp || role == "" {
				// Собираем накопленный текст родителю (для rdf:Alt/Seq обёрток — нет,
				// у них свои li, но direct text вложенных description допустим).
				continue
			}
			pick := pickXMPItems(top.lis, text)
			switch role {
			case "dc:title":
				titleByLang = append(titleByLang, pick...)
			case "dc:creator":
				if !creatorSeen {
					for _, item := range pick {
						if name := cleanPDFText(item.text, 200); name != "" {
							out.Creators = append(out.Creators, name)
							if len(out.Creators) >= 50 {
								break
							}
						}
					}
					creatorSeen = len(out.Creators) > 0
				}
			case "dc:description":
				if !descSeen {
					out.Description = firstXMPText(pick)
					descSeen = out.Description != ""
				}
			case "pdf:Keywords":
				if !keywordSeen {
					out.Keywords = firstXMPText(pick)
					keywordSeen = out.Keywords != ""
				}
			case "pdf:Author":
				if out.Author == "" {
					out.Author = firstXMPText(pick)
				}
			case "xmp:CreateDate":
				if out.CreateDate == "" {
					out.CreateDate = firstXMPText(pick)
				}
			case "identifier":
				for _, item := range pick {
					if item.text != "" {
						out.Identifiers = append(out.Identifiers, item.text)
					}
				}
			}
		}
	}

	if len(titleByLang) > 0 {
		// Предпочитаем x-default (если задан), иначе первую непустую альтернативу.
		preferred := ""
		for _, item := range titleByLang {
			if item.lang == "x-default" && item.text != "" {
				preferred = item.text
				break
			}
		}
		if preferred == "" {
			for _, item := range titleByLang {
				if item.text != "" {
					preferred = item.text
					break
				}
			}
		}
		out.Title = cleanPDFText(preferred, 500)
	}
	return out
}

func pickXMPItems(lis []xmpListItem, direct string) []xmpListItem {
	if len(lis) > 0 {
		var clean []xmpListItem
		for _, item := range lis {
			if item.text != "" {
				clean = append(clean, item)
			}
		}
		if len(clean) > 0 {
			return clean
		}
	}
	if direct != "" {
		return []xmpListItem{{text: direct}}
	}
	return nil
}

func firstXMPText(items []xmpListItem) string {
	if len(items) == 0 {
		return ""
	}
	return items[0].text
}
