package metadata

import (
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strings"

	"golang.org/x/net/html/charset"
)

// Пределы чтения файлов EPUB-дерева: container.xml — маленький служебный
// документ, OPF с большим манифестом — единицы мегабайт; пределы защищают
// от деформации деревьев в коллекциях.
const (
	maxContainerXMLSize = 1 << 20  // 1 MiB
	maxOPFSize          = 32 << 20 // 32 MiB
)

// ParseEPUBTreeAnnotation извлекает аннотацию из EPUB-дерева без
// zip-контейнера — «packed EPUB» коллекций lib.rus.ec, где дерево книги
// лежит внутри вложенного 7z/rar (см. content/nested.go). entries — пути
// файлов дерева, open открывает файл по пути. Корень дерева определяется
// по расположению META-INF/container.xml (может лежать под префиксом
// «NNNNNN/»), full-path rootfile резолвится с учётом URL-encoding.
//
// Возвращается только аннотация (нормализованная, как у ParseEPUB):
// перепаковка дерева в валидный EPUB-zip для разбора метаданных не нужна.
// Пустая строка без ошибки — «аннотации нет»; дерево без container.xml/OPF
// — ошибка.
func ParseEPUBTreeAnnotation(entries []string, open func(name string) (io.ReadCloser, error)) (string, error) {
	containerEntry, root := findTreeContainer(entries)
	if containerEntry == "" {
		return "", fmt.Errorf("EPUB tree has no META-INF/container.xml")
	}

	containerData, err := readTreeFile(open, containerEntry, maxContainerXMLSize)
	if err != nil {
		return "", fmt.Errorf("read EPUB tree container: %w", err)
	}
	var container epubContainer
	decoder := xml.NewDecoder(strings.NewReader(string(containerData)))
	decoder.CharsetReader = charset.NewReaderLabel
	if err := decoder.Decode(&container); err != nil {
		return "", fmt.Errorf("parse EPUB tree container: %w", err)
	}
	if len(container.Rootfiles) == 0 || strings.TrimSpace(container.Rootfiles[0].FullPath) == "" {
		return "", fmt.Errorf("EPUB tree container has no rootfile")
	}

	// full-path — URI от корня контейнера; резолвим относительно корня
	// дерева внутри вложенного архива.
	opfPath := UnescapeEPUBPath(strings.TrimPrefix(strings.TrimSpace(container.Rootfiles[0].FullPath), "/"))
	if root != "" {
		opfPath = root + "/" + opfPath
	}
	if !containsTreeEntry(entries, opfPath) {
		return "", fmt.Errorf("EPUB tree has no OPF %q", opfPath)
	}

	opfData, err := readTreeFile(open, opfPath, maxOPFSize)
	if err != nil {
		return "", fmt.Errorf("read EPUB tree OPF: %w", err)
	}
	var document opfPackage
	opfDecoder := xml.NewDecoder(strings.NewReader(string(opfData)))
	opfDecoder.CharsetReader = charset.NewReaderLabel
	if err := opfDecoder.Decode(&document); err != nil {
		return "", fmt.Errorf("parse EPUB tree OPF %q: %w", opfPath, err)
	}
	return normalizeAnnotation([]string{htmlToText(joinDescriptions(document.Metadata.Description))}), nil
}

// findTreeContainer ищет container.xml в дереве и возвращает его путь и
// корень EPUB (префикс каталога; пустой — дерево в корне архива). Логика
// повторяет detectEPUBRoot в content: признак — «META-INF/container.xml»
// на любом уровне вложенности.
func findTreeContainer(entries []string) (containerEntry string, root string) {
	for _, entry := range entries {
		if path.Base(entry) == "container.xml" && path.Base(path.Dir(entry)) == "META-INF" {
			if dir := path.Dir(path.Dir(entry)); dir != "." {
				return entry, dir
			}
			return entry, ""
		}
	}
	return "", ""
}

// containsTreeEntry проверяет наличие пути в дереве.
func containsTreeEntry(entries []string, name string) bool {
	for _, entry := range entries {
		if entry == name {
			return true
		}
	}
	return false
}

// readTreeFile читает файл дерева с пределом размера.
func readTreeFile(open func(name string) (io.ReadCloser, error), name string, limit int64) ([]byte, error) {
	reader, err := open(name)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%q exceeds %d bytes", name, limit)
	}
	return data, nil
}
