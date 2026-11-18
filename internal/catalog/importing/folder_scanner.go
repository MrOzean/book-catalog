package importing

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/metadata"
)

type OSFolderScanner struct{}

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

	libraryFS := os.DirFS(rootPath)
	supportedExtensions := make(map[string]struct{}, len(options.Formats))
	for _, format := range options.Formats {
		supportedExtensions["."+strings.ToLower(format)] = struct{}{}
	}

	return fs.WalkDir(libraryFS, ".", func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if filePath == "." {
				return walkErr
			}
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
		return emitPublication(catalog.Publication{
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
			File: &catalog.MediaFile{
				SourceItemKey: relativePath,
				RelativePath:  relativePath,
				Format:        format,
				Size:          info.Size(),
				Mtime:         now,
				Availability:  "available",
			},
		})
	})
}

func readFileMetadata(filesystem fs.FS, path string, format string, size int64) (metadata.Metadata, error) {
	file, err := filesystem.Open(path)
	if err != nil {
		return metadata.Metadata{}, err
	}
	defer file.Close()

	switch format {
	case "fb2":
		return metadata.ParseFB2(file)
	case "epub":
		if readerAt, ok := file.(io.ReaderAt); ok {
			return metadata.ParseEPUB(readerAt, size)
		}
		// Резервный путь для fs.FS, не поддерживающих ReaderAt. Обычный os.DirFS
		// открывает *os.File, поэтому для реальных folder-источников сюда не попадаем.
		content, err := io.ReadAll(io.LimitReader(file, size))
		if err != nil {
			return metadata.Metadata{}, err
		}
		return metadata.ParseEPUB(bytes.NewReader(content), int64(len(content)))
	default:
		return metadata.Metadata{}, catalog.ValidationError("unsupported book format " + format)
	}
}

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
