package metadata

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func pdfHexUTF16BE(s string) string {
	u := utf16.Encode([]rune(s))
	var b strings.Builder
	b.WriteString("FEFF")
	for _, v := range u {
		fmt.Fprintf(&b, "%04X", v)
	}
	return "<" + b.String() + ">"
}

func zlibCompressTest(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

type rawObj struct {
	dict   string
	stream []byte
}

func assemblePDF(objects []rawObj, trailerExtra string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objects))
	for i, obj := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", i+1)
		if obj.stream != nil {
			fmt.Fprintf(&buf, "%s /Length %d\nstream\n", obj.dict, len(obj.stream))
			buf.Write(obj.stream)
			buf.WriteString("\nendstream\n")
		} else {
			buf.WriteString(obj.dict)
			buf.WriteByte('\n')
		}
		buf.WriteString("endobj\n")
	}
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, trailerExtra, xrefPos)
	return buf.Bytes()
}

func TestParsePDFClassicInfoAndCatalog(t *testing.T) {
	t.Parallel()

	info := fmt.Sprintf("<< /Title %s /Author (Ivanov, I. I.; Petrov A. B.) /CreationDate (D:20190304120000+03'00') /Keywords (Linux, C++, programming) >>", pdfHexUTF16BE("Системное программирование (2-е изд.)"))
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:description><rdf:Alt><rdf:li xml:lang="x-default">Руководство программиста по системному программированию и операционным системам.</rdf:li></rdf:Alt></dc:description>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`
	pdf := assemblePDF([]rawObj{
		{dict: "<< /Type /Catalog /Pages 3 0 R /Lang (ru-RU) /Metadata 5 0 R >>"},
		{dict: info},
		{dict: "<< /Type /Pages /Kids [4 0 R] /Count 1 >>"},
		{dict: "<< /Type /Page /Parent 3 0 R >>"},
		{dict: "<< /Type /Metadata /Subtype /XML /Filter /FlateDecode", stream: zlibCompressTest(t, []byte(xmp))},
	}, "/Info 2 0 R /Root 1 0 R")

	got, err := ParsePDF(bytes.NewReader(pdf), int64(len(pdf)))
	if err != nil {
		t.Fatalf("ParsePDF error = %v", err)
	}
	if got.Title != "Системное программирование (2-е изд.)" {
		t.Errorf("Title = %q", got.Title)
	}
	if strings.Join(got.Authors, "|") != "Ivanov, I. I.|Petrov A. B." {
		t.Errorf("Authors = %+v", got.Authors)
	}
	if got.Language != "ru" {
		t.Errorf("Language = %q, want ru", got.Language)
	}
	if got.Year != 2019 {
		t.Errorf("Year = %d, want 2019", got.Year)
	}
	if !strings.Contains(got.Annotation, "Руководство программиста") {
		t.Errorf("Annotation = %q (XMP description должен дополнить отсутствующий Subject)", got.Annotation)
	}
	if strings.Join(got.Keywords, "|") != "Linux|C++|programming" {
		t.Errorf("Keywords = %+v", got.Keywords)
	}
}

func TestParsePDFMetadataFromObjStreamAndXRefStream(t *testing.T) {
	t.Parallel()

	// PDF 1.5: Info (num 2) и Catalog (num 1) в сжатом /ObjStm; ссылки на них в /XRef потоке.
	obj1 := `<< /Type /Catalog /Pages 7 0 R /Metadata 5 0 R /Lang (en-US) >>`
	obj2 := `<< /Title (Mastering Go) /Author (Mihalis Tsoukalos) /Keywords (ISBN: 978-1-78728-604-7, Go) /CreationDate (D:20210810) >>`
	header := fmt.Sprintf("1 0 2 %d ", len(obj1)+1)
	compressed := zlibCompressTest(t, []byte(header+obj1+" "+obj2))

	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:description><rdf:Alt><rdf:li xml:lang="x-default">Hands-on systems programming with Go language.</rdf:li></rdf:Alt></dc:description></rdf:Description></rdf:RDF></x:xmpmeta>`

	// Индексы среза соответствуют номерам объектов 1..6: объекты 1 и 2
	// объявлены заглушками снаружи, но реальные словари лежат внутри ObjStm.
	pdf := assemblePDF([]rawObj{
		{dict: "<< /Type /Pages >>"},         // id 1 — перекрывается ObjStm
		{dict: "<< /Title (Placeholder) >>"}, // id 2 — перекрывается ObjStm
		{dict: "<< /Type /Pages >>"},
		{dict: fmt.Sprintf("<< /Type /ObjStm /N 2 /First %d /Filter /FlateDecode", len(header)), stream: compressed},
		{dict: "<< /Type /Metadata /Subtype /XML /Filter /FlateDecode", stream: zlibCompressTest(t, []byte(xmp))},
		{dict: "<< /Type /XRef /Size 8 /Root 1 0 R /Info 2 0 R /Filter /FlateDecode", stream: zlibCompressTest(t, make([]byte, 32))},
	}, "")
	got, err := ParsePDF(bytes.NewReader(pdf), int64(len(pdf)))
	if err != nil {
		t.Fatalf("ParsePDF error = %v", err)
	}
	if got.Title != "Mastering Go" {
		t.Errorf("Title = %q, want Mastering Go (из ObjStm)", got.Title)
	}
	if len(got.Authors) != 1 || got.Authors[0] != "Mihalis Tsoukalos" {
		t.Errorf("Authors = %+v", got.Authors)
	}
	if got.Language != "en" {
		t.Errorf("Language = %q, want en", got.Language)
	}
	if got.Year != 2021 {
		t.Errorf("Year = %d, want 2021", got.Year)
	}
	if got.ISBN != "9781787286047" {
		t.Errorf("ISBN = %q, want 9781787286047 (из Keywords с проверкой checksum)", got.ISBN)
	}
	if !strings.Contains(got.Annotation, "systems programming with Go") {
		t.Errorf("Annotation = %q (ожидаем dc:description из сжатого XMP)", got.Annotation)
	}
}

func TestParsePDFXMPAuthorListAndISBNChecksum(t *testing.T) {
	t.Parallel()

	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" dc:identifier="0-306-40615-2"><dc:creator><rdf:Seq><rdf:li>A. First</rdf:li><rdf:li>B. Second</rdf:li></rdf:Seq></dc:creator><xmp:CreateDate xmlns:xmp="http://ns.adobe.com/xap/1.0/">2017-05-12T08:00:00Z</xmp:CreateDate></rdf:Description></rdf:RDF></x:xmpmeta>`
	pdf := assemblePDF([]rawObj{
		{dict: "<< /Type /Catalog /Pages 3 0 R /Metadata 5 0 R >>"},
		{dict: "<< /CreationDate (D:20010101) /Keywords (1234567890) >>"},
		{dict: "<< /Type /Pages >>"},
		{dict: "<< /Type /Page >>"},
		{dict: "<< /Type /Metadata /Subtype /XML", stream: []byte(xmp)},
	}, "/Info 2 0 R /Root 1 0 R")

	got, err := ParsePDF(bytes.NewReader(pdf), int64(len(pdf)))
	if err != nil {
		t.Fatalf("ParsePDF error = %v", err)
	}
	if got.ISBN != "0306406152" {
		t.Errorf("ISBN = %q, want 0306406152 (из XMP dc:identifier с checksum; 1234567890 отброшен)", got.ISBN)
	}
	if strings.Join(got.Authors, "|") != "A. First|B. Second" {
		t.Errorf("Authors из XMP dc:creator = %+v", got.Authors)
	}
	// Info CreationDate (2001) приоритетнее XMP CreateDate, но Title пустой.
	if got.Year != 2001 {
		t.Errorf("Year = %d, want 2001", got.Year)
	}
}

func TestParsePDFRejectsBadHeaderAndHandlesEncrypted(t *testing.T) {
	t.Parallel()

	if _, err := ParsePDF(bytes.NewReader([]byte("not a pdf at all")), 14); err == nil {
		t.Fatal("ParsePDF без %PDF- обязан вернуть ошибку")
	}

	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title><rdf:Alt><rdf:li xml:lang="x-default">Unencrypted XMP Title</rdf:li></rdf:Alt></dc:title></rdf:Description></rdf:RDF></x:xmpmeta>`
	pdf := assemblePDF([]rawObj{
		{dict: "<< /Type /Catalog /Pages 3 0 R /Metadata 5 0 R >>"},
		{dict: "<< /Title (\\026\\001\fbad-encrypted) /Author (Cipher) >>"},
		{dict: "<< /Type /Pages >>"},
		{dict: "<< /Filter /Standard /EncryptMetadata false >>"},
		{dict: "<< /Type /Metadata /Subtype /XML", stream: []byte(xmp)},
	}, "/Info 2 0 R /Root 1 0 R /Encrypt 4 0 R")

	got, err := ParsePDF(bytes.NewReader(pdf), int64(len(pdf)))
	if err != nil {
		t.Fatalf("ParsePDF encrypted error = %v", err)
	}
	if strings.Contains(got.Title, "bad-encrypted") || strings.Contains(strings.Join(got.Authors, ""), "Cipher") {
		t.Errorf("Зашифрованный Info не должен попадать в метаданные: %+v", got)
	}
	if got.Title != "Unencrypted XMP Title" {
		t.Errorf("Title = %q, want XMP при EncryptMetadata=false", got.Title)
	}
}

func TestParsePDFIgnoresURLLikeTitle(t *testing.T) {
	t.Parallel()

	for _, badTitle := range []string{
		"(data:text/html;base64,PCFkb2N0eXBlIGh0bWw+)",
		"(https://example.com/page.html)",
		"(file:///C:/docs/book.pdf)",
	} {
		pdf := assemblePDF([]rawObj{
			{dict: "<< /Type /Catalog /Pages 3 0 R >>"},
			{dict: "<< /Title " + badTitle + " /Author (Real Author) >>"},
			{dict: "<< /Type /Pages >>"},
		}, "/Info 2 0 R /Root 1 0 R")
		got, err := ParsePDF(bytes.NewReader(pdf), int64(len(pdf)))
		if err != nil {
			t.Fatalf("ParsePDF error = %v", err)
		}
		if got.Title != "" {
			t.Errorf("URL-подобный Title %s не должен попадать в заголовок, получено %q", badTitle, got.Title)
		}
		if len(got.Authors) != 1 || got.Authors[0] != "Real Author" {
			t.Errorf("Authors = %+v", got.Authors)
		}
	}
}

func TestPDFStringLiteralEscapesAndDocEncoding(t *testing.T) {
	t.Parallel()

	raw, _ := parsePDFLiteralBytes([]byte("(Line1\\nLine2 \\(a\\) \\101\\102\\103 \\\nnext)"))
	if string(raw) != "Line1\nLine2 (a) ABC next" {
		t.Errorf("literal = %q", string(raw))
	}
	// PDFDocEncoding 0x80 = • (bullet) 0x84 = —
	if got := decodePDFDocString([]byte{0x80, ' ', 0x84}); got != "• —" {
		t.Errorf("PDFDocEncoding = %q", got)
	}
	// Вложенный словарь: ключи внутри не должны перекрывать верхний уровень.
	outer := []byte("<< /Nested << /Title (inner) >> /Title (outer) >>")
	if got, _ := pdfDictString(outer, "Title"); got != "outer" {
		t.Errorf("pdfDictString nested = %q, want outer", got)
	}
}
