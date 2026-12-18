package content

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/iolimit"
)

// DefaultComicCacheMaxBytes — лимит дискового кэша подготовленных CBZ
// по умолчанию (2 ГБ).
const DefaultComicCacheMaxBytes = 2 << 30

// ComicPreparer — подготовка комикс-архивов RAR/7z к случайному доступу
// через перепаковку в ZIP (CBZ) в дисковом кэше. Исходные файлы библиотеки
// не изменяются. ZIP/CBZ отдаются напрямую без перепаковки.
type ComicPreparer struct {
	dir          string
	maxTotalSize int64
	limits       comics.Limits
	limiter      *iolimit.Limiter
	group        singleflight.Group
	mu           sync.Mutex
}

// NewComicPreparer создаёт кэш подготовленных CBZ. limiter общий с
// обложками и ресурсами (nil — без ограничения параллелизма).
func NewComicPreparer(dir string, maxTotalSize int64, limits comics.Limits, limiter *iolimit.Limiter) *ComicPreparer {
	if maxTotalSize <= 0 {
		maxTotalSize = DefaultComicCacheMaxBytes
	}
	return &ComicPreparer{
		dir:          dir,
		maxTotalSize: maxTotalSize,
		limits:       limits,
		limiter:      limiter,
	}
}

// Prepare возвращает путь к ZIP/CBZ для файла: исходный путь для ZIP,
// либо путь к подготовленному CBZ в кэше (создавая его при необходимости).
// converted=true означает, что возвращённый путь — кэшированная копия.
func (p *ComicPreparer) Prepare(
	ctx context.Context,
	rootPath string,
	mediaFile catalog.MediaFile,
) (resolvedPath string, converted bool, err error) {
	fullPath, err := safeJoin(rootPath, mediaFile.RelativePath)
	if err != nil {
		return "", false, err
	}
	if !comics.IsComicArchiveFormat(mediaFile.Format) {
		return fullPath, false, nil
	}
	format, err := archives.DetectFormat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.RelativePath)
		}
		return "", false, fmt.Errorf("detect comic archive format: %w", err)
	}
	if format != archives.FormatRAR && format != archives.FormatSevenZIP {
		return fullPath, false, nil
	}

	target := p.targetPath(mediaFile)
	if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() && info.Size() > 0 {
		_ = os.Chtimes(target, time.Now(), time.Now())
		return target, true, nil
	}

	result := p.group.DoChan(mediaFile.ID.String(), func() (any, error) {
		// Повторная проверка внутри singleflight закрывает гонку двух
		// одновременных промахов кэша.
		if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() && info.Size() > 0 {
			return target, nil
		}
		if err := p.build(ctx, fullPath, mediaFile, target); err != nil {
			return nil, err
		}
		return target, nil
	})
	select {
	case value := <-result:
		if value.Err != nil {
			return "", false, value.Err
		}
		return value.Val.(string), true, nil
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
}

func (p *ComicPreparer) build(ctx context.Context, fullPath string, mediaFile catalog.MediaFile, target string) error {
	if p.limiter != nil {
		release, err := p.limiter.Acquire(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return fmt.Errorf("create comic cache dir: %w", err)
	}
	archive, err := archives.Open(fullPath)
	if err != nil {
		return fmt.Errorf("open comic archive for conversion: %w", err)
	}
	defer archive.Close()

	startedAt := time.Now()
	tempPath := target + ".part"
	out, err := os.OpenFile(tempPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("create temporary CBZ: %w", err)
	}
	_, convErr := comics.WriteCBZ(ctx, archive, out, p.limits)
	closeErr := out.Close()
	if convErr != nil || closeErr != nil {
		_ = os.Remove(tempPath)
		return errors.Join(convErr, closeErr)
	}
	if err := os.Rename(tempPath, target); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("publish prepared CBZ: %w", err)
	}
	logger().Info("comic archive prepared as CBZ",
		"file_id", mediaFile.ID,
		"path", mediaFile.RelativePath,
		"duration", time.Since(startedAt),
	)
	p.enforceQuota(target)
	return nil
}

func (p *ComicPreparer) targetPath(mediaFile catalog.MediaFile) string {
	name := fmt.Sprintf("%s.%d.%d.cbz", mediaFile.ID.String(), mediaFile.Size, mediaFile.Mtime.UnixNano())
	return filepath.Join(p.dir, name)
}

// enforceQuota удаляет устаревшие версии того же файла и старейшие записи
// кэша (по mtime) при превышении maxTotalSize. Активный только что созданный
// файл keep не удаляется.
func (p *ComicPreparer) enforceQuota(keep string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	matches, err := filepath.Glob(filepath.Join(p.dir, "*.cbz"))
	if err != nil {
		return
	}
	type cacheItem struct {
		path    string
		size    int64
		modTime time.Time
	}
	items := make([]cacheItem, 0, len(matches))
	var total int64
	keepBase := filepath.Base(keep)
	for _, path := range matches {
		base := filepath.Base(path)
		if base != keepBase && strings.HasPrefix(base, strings.SplitN(keepBase, ".", 2)[0]+".") {
			_ = os.Remove(path)
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		items = append(items, cacheItem{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= p.maxTotalSize {
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].modTime.Before(items[j].modTime)
	})
	for _, item := range items {
		if total <= p.maxTotalSize {
			break
		}
		if item.path == keep {
			continue
		}
		if err := os.Remove(item.path); err == nil {
			total -= item.size
		}
	}
}

// CachedPath возвращает путь к уже подготовленному CBZ без запуска
// конвертации (ok=false — кэша нет).
func (p *ComicPreparer) CachedPath(mediaFile catalog.MediaFile) (string, bool) {
	if p == nil {
		return "", false
	}
	target := p.targetPath(mediaFile)
	if info, err := os.Stat(target); err == nil && !info.IsDir() && info.Size() > 0 {
		return target, true
	}
	return "", false
}

// WriteCBZ потоково конвертирует RAR/7z-архив в CBZ без записи в кэш.
func (p *ComicPreparer) WriteCBZ(ctx context.Context, rootPath string, mediaFile catalog.MediaFile, out io.Writer) error {
	fullPath, err := safeJoin(rootPath, mediaFile.RelativePath)
	if err != nil {
		return err
	}
	archive, err := archives.Open(fullPath)
	if err != nil {
		return fmt.Errorf("open comic archive: %w", err)
	}
	defer archive.Close()
	_, err = comics.WriteCBZ(ctx, archive, out, p.limits)
	return err
}
