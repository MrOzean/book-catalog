package importing

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/metadata"
)

// OSFolderScanner сканирует folder-источник напрямую по файловой системе.
// Метаданные книг читаются из самих файлов (FB2/EPUB/PDF); файлы без метаданных
// не пропускаются — запись импортируется с заголовком из имени файла.
// Поддерживаемые форматы задаются options.Formats (по умолчанию fb2/epub/txt/md/pdf).
// TXT и Markdown индексируются без парсера (встроенных метаданных нет),
// в браузере читаются через серверную конвертацию в FB2 (convert=fb2).
type OSFolderScanner struct{}

// Scan обходит rootPath через os.DirFS и публикует каждый файл поддерживаемого
// формата как публикацию; чтение/разбор каждого файла — проблема сканирования,
// а не ошибка всего обхода, поэтому сбой одного файла не прерывает скан.
func (OSFolderScanner) Scan(
	ctx context.Context,
	rootPath string,
	options catalog.ImportOptions,
	emitPublication func(publication catalog.Publication) error,
	emitIssue func(issue catalog.ScanIssue) error,
) error {
	if strings.TrimSpace(rootPath) == "" {
		return catalog.ValidationError("folder root path is required")
	}

	scanStartedAt := time.Now()
	var scanned, issues int

	libraryFS := os.DirFS(rootPath)
	supportedExtensions := make(map[string]struct{}, len(options.Formats))
	for _, format := range options.Formats {
		supportedExtensions["."+strings.ToLower(format)] = struct{}{}
	}

	logger().Debug("folder scan started",
		"path", rootPath,
		"formats", options.Formats,
		"include_subdirectories", options.IncludeSubdirectories,
	)

	err := fs.WalkDir(libraryFS, ".", func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if filePath == "." {
				return walkErr
			}
			issues++
			return emitIssue(catalog.ScanIssue{
				Path:    filePath,
				Code:    string(catalog.ScanIssueCodeFileRead),
				Message: walkErr.Error(),
			})
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if filePath == "." || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if !options.IncludeSubdirectories {
				return fs.SkipAll
			}
			return nil
		}
		format := strings.TrimPrefix(strings.ToLower(path.Ext(filePath)), ".")
		if _, supported := supportedExtensions["."+format]; !supported {
			return nil
		}

		relativePath := path.Clean(filePath)
		info, err := entry.Info()
		if err != nil {
			issues++
			if issueErr := emitIssue(catalog.ScanIssue{
				Path:    relativePath,
				Code:    string(catalog.ScanIssueCodeFileInfo),
				Message: err.Error(),
			}); issueErr != nil {
				return issueErr
			}
			return nil
		}

		bookMetadata, err := readFileMetadata(libraryFS, relativePath, format, info.Size())
		if err != nil {
			issues++
			if issueErr := emitIssue(catalog.ScanIssue{
				Path:    relativePath,
				Code:    string(catalog.ScanIssueCodeMetadataParse),
				Message: err.Error(),
			}); issueErr != nil {
				return issueErr
			}
			bookMetadata = metadata.Metadata{}
		}

		title := strings.TrimSpace(bookMetadata.Title)
		if title == "" {
			title = titleFromFileName(relativePath)
		}
		now := info.ModTime().UTC()
		if err := emitPublication(catalog.Publication{
			SourceItemKey: relativePath,
			Title:         title,
			SortTitle:     strings.ToLower(title),
			Authors:       contributorsFromNames(bookMetadata.Authors),
			Language:      bookMetadata.Language,
			Genres:        bookMetadata.Genres,
			Keywords:      bookMetadata.Keywords,
			Year:          bookMetadata.Year,
			Rating:        bookMetadata.Rating,
			ISBN:          bookMetadata.ISBN,
			SeriesName:    bookMetadata.SeriesName,
			SeriesNumber:  bookMetadata.SeriesNumber,
			Annotation:    bookMetadata.Annotation,
			// Метаданные файла разобраны (или парсера нет — txt/md):
			// фоновой задаче извлечения аннотаций эта запись не нужна.
			AnnotationChecked: true,
			File: &catalog.MediaFile{
				SourceItemKey: relativePath,
				RelativePath:  relativePath,
				Format:        format,
				Size:          info.Size(),
				Mtime:         now,
				Availability:  "available",
			},
		}); err != nil {
			return err
		}
		scanned++
		return nil
	})

	// Агрегат по всему обходу: per-item логгирование сотен тысяч файлов
	// запрещено, итоги пишем одной строкой.
	if err != nil {
		logger().Error("folder scan failed",
			"path", rootPath,
			"error", err,
			"scanned", scanned,
			"issues", issues,
			"duration", time.Since(scanStartedAt),
		)
		return err
	}
	logger().Info("folder scan finished",
		"path", rootPath,
		"scanned", scanned,
		"issues", issues,
		"duration", time.Since(scanStartedAt),
	)
	return nil
}

// readFileMetadata открывает файл из fs.FS и разбирает метаданные по формату.
// EPUB (zip-контейнер) и PDF требуют io.ReaderAt; для fs.FS без ReaderAt
// файл читается в память целиком (резервный путь).
func readFileMetadata(filesystem fs.FS, path string, format string, size int64) (metadata.Metadata, error) {
	file, err := filesystem.Open(path)
	if err != nil {
		return metadata.Metadata{}, err
	}
	defer file.Close()

	switch format {
	case "fb2":
		return metadata.ParseFB2(file)
	case "txt", "md":
		// У TXT/Markdown нет встроенных метаданных и парсера: заголовок
		// возьмётся из имени файла (fallback в Scan), кодировка и разметка —
		// при конвертации в FB2.
		return metadata.Metadata{}, nil
	case "epub", "pdf":
		if readerAt, ok := file.(io.ReaderAt); ok {
			if format == "pdf" {
				return metadata.ParsePDF(readerAt, size)
			}
			return metadata.ParseEPUB(readerAt, size)
		}
		// Резервный путь для fs.FS, не поддерживающих ReaderAt. Обычный os.DirFS
		// открывает *os.File, поэтому для реальных folder-источников сюда не попадаем.
		content, err := io.ReadAll(io.LimitReader(file, size))
		if err != nil {
			return metadata.Metadata{}, err
		}
		if format == "pdf" {
			return metadata.ParsePDF(bytes.NewReader(content), int64(len(content)))
		}
		return metadata.ParseEPUB(bytes.NewReader(content), int64(len(content)))
	default:
		return metadata.Metadata{}, catalog.ValidationError("unsupported book format " + format)
	}
}

// contributorsFromNames превращает список имён авторов в контрибьюторов
// каталога (роль author); пустые имена отбрасываются.
func contributorsFromNames(names []string) []catalog.Contributor {
	contributors := make([]catalog.Contributor, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		contributors = append(contributors, catalog.Contributor{
			Name:     name,
			SortName: strings.ToLower(name),
			Role:     "author",
		})
	}
	return contributors
}

// titleFromFileName выводит заголовок из имени файла: отбрасывает расширение
// и заменяет подчёркивания пробелами (типичный вид имён в раздачах).
// Пустое имя без расширения возвращает baseName, чтобы заголовок не был пустым.
func titleFromFileName(relativePath string) string {
	baseName := path.Base(relativePath)
	extension := path.Ext(baseName)
	title := strings.TrimSpace(strings.TrimSuffix(baseName, extension))
	title = strings.ReplaceAll(title, "_", " ")
	if title == "" {
		return baseName
	}
	return title
}
