// Package content — файловый слой отдачи книг: по файловому локатору
// открывает физический файл (обычный файл folder-источника или запись
// внутри ZIP/7z-архива INPX-источника) и передаёт его HTTP-слою.
package content

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// ErrFileUnavailable — файл известен каталогу, но физически недоступен
// (архив отсутствует на диске или помечен missing).
var ErrFileUnavailable = errors.New("media file is unavailable")

type MediaFileRepository interface {
	GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, uuid.UUID, error)
}

type LibraryRepository interface {
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

type Service struct {
	files     MediaFileRepository
	libraries LibraryRepository
}

func NewService(files MediaFileRepository, libraries LibraryRepository) *Service {
	return &Service{files: files, libraries: libraries}
}

// File — открытый поток книги. Seeker заполнен только для обычных файлов
// folder-источника; записи архивов читаются последовательно. ReaderAt
// заполнен там же, где Seeker, и нужен форматам со случайным доступом
// (EPUB — zip.Reader).
type File struct {
	Reader   io.ReadCloser
	Seeker   io.ReadSeeker
	ReaderAt io.ReaderAt
	Name     string
	Format   string
	Size     int64
	ModTime  time.Time
}

// Cover — изображение обложки публикации и его MIME-тип.
type Cover struct {
	Data        []byte
	ContentType string
}

func (service *Service) OpenFile(
	ctx context.Context,
	fileID uuid.UUID,
	format string,
) (File, error) {
	mediaFile, libraryID, err := service.files.GetMediaFile(ctx, fileID)
	if err != nil {
		return File{}, err
	}
	if format = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")); format != "" && format != mediaFile.Format {
		return File{}, catalog.ValidationError(fmt.Sprintf(
			"format %q does not match media file format %q", format, mediaFile.Format,
		))
	}
	if mediaFile.Availability == "missing" {
		return File{}, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.SourceItemKey)
	}

	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return File{}, err
	}

	if mediaFile.ContainerKind == "" {
		return openPlainFile(library.RootPath, mediaFile)
	}
	return openArchivedFile(library.RootPath, mediaFile)
}

func openPlainFile(rootPath string, mediaFile catalog.MediaFile) (File, error) {
	fullPath, err := safeJoin(rootPath, mediaFile.RelativePath)
	if err != nil {
		return File{}, err
	}
	handle, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.RelativePath)
		}
		return File{}, fmt.Errorf("open file %q: %w", fullPath, err)
	}
	info, err := handle.Stat()
	if err != nil {
		_ = handle.Close()
		return File{}, fmt.Errorf("stat file %q: %w", fullPath, err)
	}
	return File{
		Reader:   handle,
		Seeker:   handle,
		ReaderAt: handle,
		Name:     path.Base(filepath.ToSlash(mediaFile.RelativePath)),
		Format:   mediaFile.Format,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC(),
	}, nil
}

func openArchivedFile(rootPath string, mediaFile catalog.MediaFile) (File, error) {
	archivePath, err := safeJoin(rootPath, mediaFile.ArchivePath)
	if err != nil {
		return File{}, err
	}
	archive, err := archives.Open(archivePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: archive %s", ErrFileUnavailable, mediaFile.ArchivePath)
		}
		return File{}, fmt.Errorf("open archive %q: %w", archivePath, err)
	}

	reader, err := archive.OpenEntry(mediaFile.InnerPath)
	if err != nil {
		_ = archive.Close()
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: entry %s", ErrFileUnavailable, mediaFile.InnerPath)
		}
		return File{}, fmt.Errorf("open archive entry %q: %w", mediaFile.InnerPath, err)
	}

	// Запись архива читается потоково; закрытие потока закрывает и архив.
	return File{
		Reader:  &archiveEntryReadCloser{Reader: reader, closeArchive: archive.Close},
		Name:    path.Base(mediaFile.InnerPath),
		Format:  mediaFile.Format,
		Size:    mediaFile.Size,
		ModTime: mediaFile.Mtime,
	}, nil
}

type archiveEntryReadCloser struct {
	Reader       io.ReadCloser
	closeArchive func() error
}

func (closer *archiveEntryReadCloser) Read(p []byte) (int, error) {
	return closer.Reader.Read(p)
}

func (closer *archiveEntryReadCloser) Close() error {
	err := closer.Reader.Close()
	if archiveErr := closer.closeArchive(); archiveErr != nil {
		return errors.Join(err, archiveErr)
	}
	return err
}

// safeJoin соединяет корень библиотеки с относительным путём из каталога
// и отклоняет пути, выходящие за пределы корня (traversal-защита).
func safeJoin(rootPath string, relativePath string) (string, error) {
	if relativePath == "" {
		return "", catalog.ValidationError("empty media file path")
	}
	cleaned := filepath.Clean(relativePath)
	if filepath.IsAbs(cleaned) || cleaned == ".." ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", catalog.ValidationError("unsafe media file path " + relativePath)
	}
	return filepath.Join(rootPath, cleaned), nil
}
