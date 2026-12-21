package comics

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"bookcatalog/internal/archives"
)

// WriteCBZ потоково перепаковывает открытый комикс-архив (RAR, 7z или ZIP)
// в стандартный ZIP (CBZ) за один последовательный проход WalkEntries.
// Порядок страниц внутри ZIP не важен: читалки сортируют их естественным
// порядком по именам. Уже сжатые форматы (JPEG/PNG/WebP/AVIF/GIF) пишутся
// методом Store без повторного deflate, несжатые BMP — Deflate.
// Возвращает суммарный распакованный объём записанных данных.
func WriteCBZ(ctx context.Context, archive archives.Archive, out io.Writer, limits Limits) (int64, error) {
	limits = limits.withDefaults()
	zipWriter := zip.NewWriter(out)
	if len(archive.Entries()) > limits.MaxEntries {
		return 0, fmt.Errorf("%w: entries %d > %d", ErrArchiveLimitExceeded, len(archive.Entries()), limits.MaxEntries)
	}

	var totalBytes int64
	pages := 0
	walkErr := archive.WalkEntries(func(entry archives.Entry, reader io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir {
			return nil
		}
		name := path.Clean(strings.ReplaceAll(entry.Name, "\\", "/"))
		if isSystemEntry(name) {
			return nil
		}

		if strings.EqualFold(name, "ComicInfo.xml") {
			header := &zip.FileHeader{
				Name:           "ComicInfo.xml",
				Method:         zip.Deflate,
				Modified:       entry.ModTime,
				CreatorVersion: 20,
				ReaderVersion:  20,
				ExternalAttrs:  0o644 << 16,
			}
			writer, err := zipWriter.CreateHeader(header)
			if err != nil {
				return err
			}
			written, err := io.Copy(writer, io.LimitReader(&contextReader{ctx: ctx, r: reader}, MaxComicInfoBytes+1))
			if err != nil {
				return err
			}
			if written > MaxComicInfoBytes {
				return ErrComicInfoTooLarge
			}
			return nil
		}

		if entry.Size > limits.MaxPageBytes {
			return fmt.Errorf("%w: page %q size %d > %d", ErrArchiveLimitExceeded, name, entry.Size, limits.MaxPageBytes)
		}
		headerBytes, err := io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, r: reader}, maxImageHeaderBytes))
		if err != nil {
			return fmt.Errorf("read page header %q: %w", name, err)
		}
		width, height, format, ok, _ := sniffImage(headerBytes)
		if !ok {
			// Посторонние файлы (текст, служебные xml, битые данные) не переносим.
			return nil
		}
		if limits.MaxImagePixels > 0 && width > 0 && height > 0 && int64(width)*int64(height) > limits.MaxImagePixels {
			return fmt.Errorf("%w: page %q pixels %dx%d > %d", ErrArchiveLimitExceeded, name, width, height, limits.MaxImagePixels)
		}
		totalBytes += entry.Size
		if totalBytes > limits.MaxTotalPageBytes {
			return fmt.Errorf("%w: total uncompressed bytes > %d", ErrArchiveLimitExceeded, limits.MaxTotalPageBytes)
		}
		pages++
		if pages > limits.MaxPages {
			return fmt.Errorf("%w: pages > %d", ErrArchiveLimitExceeded, limits.MaxPages)
		}

		method := uint16(zip.Store)
		if format == "bmp" {
			method = zip.Deflate
		}
		header := &zip.FileHeader{
			Name:           name,
			Method:         method,
			Modified:       entry.ModTime,
			CreatorVersion: 20,
			ReaderVersion:  20,
			ExternalAttrs:  0o644 << 16,
		}
		if header.Modified.IsZero() {
			header.Modified = time.Unix(0, 0).UTC()
		}
		writer, err := zipWriter.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := writer.Write(headerBytes); err != nil {
			return err
		}
		if _, err := io.Copy(writer, &contextReader{ctx: ctx, r: reader}); err != nil {
			return fmt.Errorf("copy page %q: %w", name, err)
		}
		return nil
	})
	if walkErr != nil {
		_ = zipWriter.Close()
		return 0, walkErr
	}
	if err := zipWriter.Close(); err != nil {
		return 0, fmt.Errorf("finalize CBZ: %w", err)
	}
	return totalBytes, nil
}

// contextReader прерывает длительное копирование при отмене запроса.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
