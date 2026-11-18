package importing

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"

	"bookcatalog/internal/catalog"
)

type OSFolderScanner struct{}

func (OSFolderScanner) Scan(
	ctx context.Context,
	rootPath string,
	options catalog.ImportOptions,
	emit func(publication catalog.Publication) error,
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
			return walkErr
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
		if _, supported := supportedExtensions[strings.ToLower(path.Ext(filePath))]; !supported {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		relativePath := path.Clean(filePath)
		title := titleFromFileName(relativePath)
		now := info.ModTime().UTC()
		publication := catalog.Publication{
			SourceItemKey: relativePath,
			Title:         title,
			SortTitle:     strings.ToLower(title),
			File: &catalog.MediaFile{
				SourceItemKey: relativePath,
				RelativePath:  relativePath,
				Format:        strings.TrimPrefix(strings.ToLower(path.Ext(relativePath)), "."),
				Size:          info.Size(),
				Mtime:         now,
				Availability:  "available",
			},
		}
		return emit(publication)
	})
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
