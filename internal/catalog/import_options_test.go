package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestImportOptionsSupportPDF(t *testing.T) {
	t.Parallel()

	defaults := DefaultImportOptions()
	if !slices.Contains(defaults.Formats, "pdf") {
		t.Fatalf("DefaultImportOptions().Formats = %v, want pdf included", defaults.Formats)
	}

	// Пустой запрос берёт дефолтные форматы с pdf.
	options, err := (ImportLibraryRequest{}).NormalizedOptionsForKind(LibraryKindBooks)
	if err != nil {
		t.Fatalf("NormalizedOptionsForKind() default error = %v", err)
	}
	if !slices.Contains(options.Formats, "pdf") {
		t.Errorf("default normalized Formats = %v, want pdf included", options.Formats)
	}

	// Явный pdf (с пробелами/точкой/регистром) нормализуется и принимается.
	options, err = (ImportLibraryRequest{
		Options: ImportLibraryOptions{Formats: []string{" .PDF "}},
	}).NormalizedOptionsForKind(LibraryKindBooks)
	if err != nil {
		t.Fatalf("NormalizedOptionsForKind(pdf) error = %v", err)
	}
	if len(options.Formats) != 1 || options.Formats[0] != "pdf" {
		t.Errorf("explicit pdf Formats = %v, want [pdf]", options.Formats)
	}

	// Неизвестный формат по-прежнему отклоняется с перечнем поддерживаемых.
	_, err = (ImportLibraryRequest{
		Options: ImportLibraryOptions{Formats: []string{"djvu"}},
	}).NormalizedOptionsForKind(LibraryKindBooks)
	if err == nil || !strings.Contains(err.Error(), `"pdf"`) {
		t.Errorf("unknown format error = %v, want message listing pdf", err)
	}

	// Для комиксной библиотеки pdf по-прежнему не входит в разрешённые форматы.
	_, err = (ImportLibraryRequest{
		Options: ImportLibraryOptions{Formats: []string{"pdf"}},
	}).NormalizedOptionsForKind(LibraryKindComics)
	if err == nil {
		t.Error("NormalizedOptionsForKind(pdf, comics) error = nil, want validation error")
	}
}
