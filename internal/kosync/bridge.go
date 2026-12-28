package kosync

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

// CatalogDigestIndex — каталожный резолв дайджестов KOSync в файлы
// (реализация — catalogsqlite.PublicationStore).
type CatalogDigestIndex interface {
	FindMediaFileByDigest(ctx context.Context, digest string) (catalog.MediaFile, uuid.UUID, error)
	MediaFileDigestValues(ctx context.Context, fileID uuid.UUID) ([]string, error)
	RecordMediaFileDigests(ctx context.Context, fileID uuid.UUID, items []catalog.MediaFileDigestItem) error
}

// RecordServedFileAsync сохраняет дайджест, вычисленный прямо с потока
// скачанных клиенту байтов (горячий индекс при отдаче файла). Запись идёт в
// фоне с собственным контекстом, чтобы не задерживать и не падать от уже
// закрытого HTTP-запроса.
func (b *Bridge) RecordServedFileAsync(fileID uuid.UUID, kind, digest string) {
	if b.catalog == nil || fileID == uuid.Nil || digest == "" {
		return
	}
	items := []catalog.MediaFileDigestItem{{Kind: kind, Digest: digest}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.catalog.RecordMediaFileDigests(ctx, fileID, items); err != nil {
			b.logger.DebugContext(ctx, "record served file digest failed", "file_id", fileID, "error", err)
		}
	}()
}

// ReadingBridge — часть reading.Service, используемая мостом KOSync.
type ReadingBridge interface {
	PutProgress(ctx context.Context, userID uuid.UUID, input reading.ProgressInput) (reading.Progress, bool, error)
	SaveKOSyncProgress(ctx context.Context, userID uuid.UUID, entry reading.KOSyncProgress) (reading.KOSyncProgress, error)
}

// PushInput — нормализованный вход PUT /syncs/progress протокола KOSync.
type PushInput struct {
	Document   string
	Progress   string
	Percentage float64
	Device     string
	DeviceID   string
}

// Bridge — связка протокола KOSync v1 с общим веб-прогрессом чтения
// (ARCHITECTURE §19.7, ROADMAP M3/M5):
//   - KOReader → web: percentage приходит долей книги, xpointer CRe в CFI
//     не переводится (и наоборот). В reading_progress пишется локатор
//     {"type":"fraction","fraction":...} с долей книги, что срабатывает и
//     для текстовых читалок, и для постраничных (через fraction). Запись идёт
//     через reading.PutProgress — с LWW, автостатусами, sync_journal и SSE.
//   - web → KOSync: только для постраничного локатора {"type":"page",...},
//     где страница KOReader записывается точно (десятичной строкой, 1-based).
//     Для CFI-книг progress (xpointer) в KOSync не затирается — клиент KOReader
//     при pull прыгает по progress, игнорируя percentage.
type Bridge struct {
	catalog CatalogDigestIndex
	reading ReadingBridge
	logger  *slog.Logger
}

// NewBridge создаёт мост KOSync ↔ общий прогресс чтения.
func NewBridge(catalogIndex CatalogDigestIndex, readingService ReadingBridge, logger *slog.Logger) *Bridge {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bridge{catalog: catalogIndex, reading: readingService, logger: logger}
}

// PushFromKOSync сохраняет позицию протокола в нативную таблицу KOSync и
// best-effort переносит её в общий веб-прогресс, если документ найден в
// каталоге по дайджесту. Ошибка веб-стороны НЕ валит KOSync PUT: нативная
// позиция уже сохранена, а синхронизация между KOReader-устройствами обязана
// работать независимо от наличия файла в каталоге.
func (b *Bridge) PushFromKOSync(ctx context.Context, userID uuid.UUID, input PushInput) (reading.KOSyncProgress, error) {
	stored, err := b.reading.SaveKOSyncProgress(ctx, userID, reading.KOSyncProgress{
		Document:   input.Document,
		Progress:   input.Progress,
		Percentage: input.Percentage,
		Device:     input.Device,
		DeviceID:   input.DeviceID,
	})
	if err != nil {
		return reading.KOSyncProgress{}, err
	}

	if b.catalog == nil {
		return stored, nil
	}
	// Нативная позиция уже закоммичена. Веб-мост отвязываем от отмены контекста
	// клиента: у KOReader жёсткий таймаут push (~2 с), и если сокет уже закрыт,
	// прогресс в веб всё равно должен успеть дозаписаться. Свой предел 5 с не
	// даёт мосту висеть бесконечно.
	bridgeCtx, cancelBridge := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelBridge()

	file, _, err := b.catalog.FindMediaFileByDigest(bridgeCtx, stored.Document)
	if errors.Is(err, catalog.ErrMediaFileNotFound) {
		// Файл не из этой библиотеки или enrich ещё не посчитал дайджест —
		// штатная ситуация, KOSync между устройствами продолжает работать.
		// Логируем на Debug: иначе пропуск моста в веб полностью незаметен в логах.
		b.logger.DebugContext(ctx, "KOSync document not matched to catalog file, web bridge skipped (run library.enrich to compute partial_md5 or check file bytes)",
			"document", stored.Document)
		return stored, nil
	}
	if err != nil {
		b.logger.WarnContext(ctx, "KOSync file lookup failed",
			"document", stored.Document, "error", err)
		return stored, nil
	}

	// xpointer прикладываем как диагностическое поле (не длиннее 1024 рун),
	// чтобы JSON оставался далеко в пределах reading.MaxLocatorSize.
	xpointer := stored.Progress
	if utf8.RuneCountInString(xpointer) > 1024 {
		xpointer = string([]rune(xpointer)[:1024])
	}
	locator, err := json.Marshal(map[string]any{
		"type":     "fraction",
		"fraction": stored.Percentage,
		"source":   "kosync",
		"xpointer": xpointer,
	})
	if err != nil {
		return stored, nil
	}

	deviceID := strings.TrimSpace(stored.DeviceID)
	if deviceID == "" {
		deviceID = strings.TrimSpace(stored.Device)
	}
	deviceID = trimRunes("kosync:"+deviceID, 120)

	_, applied, err := b.reading.PutProgress(bridgeCtx, userID, reading.ProgressInput{
		FileID:        file.ID,
		PublicationID: file.PublicationID,
		Format:        file.Format,
		Locator:       locator,
		Fraction:      stored.Percentage,
		DeviceID:      deviceID,
		ContentHash:   file.Hash,
	})
	if err != nil {
		b.logger.WarnContext(ctx, "KOSync to web progress bridge failed",
			"file_id", file.ID, "error", err)
	} else if applied {
		b.logger.DebugContext(ctx, "KOSync progress bridged to web",
			"user_id", userID, "file_id", file.ID, "fraction", stored.Percentage)
	}
	return stored, nil
}

// HandleWebProgress — обработчик для reading.Service.SetProgressListener
// (web → KOSync). Вызывается после применённого прогресса веб-читалки;
// пишет только нативную таблицу KOSync напрямую, не вызывая PutProgress,
// поэтому рекурсии не возникает. Обрабатывает только точные постраничные
// локаторы; CFI-позиции xpointer в KOSync не трогают.
func (b *Bridge) HandleWebProgress(ctx context.Context, userID uuid.UUID, progress reading.Progress) {
	if b.catalog == nil || b.reading == nil {
		return
	}
	var locator struct {
		Type string `json:"type"`
		Page *int   `json:"page"`
	}
	if err := json.Unmarshal(progress.Locator, &locator); err != nil || locator.Type != "page" {
		return
	}
	if locator.Page == nil || *locator.Page < 0 {
		return
	}

	digestList, err := b.catalog.MediaFileDigestValues(ctx, progress.FileID)
	if err != nil {
		if !errors.Is(err, catalog.ErrMediaFileNotFound) {
			b.logger.DebugContext(ctx, "web to KOSync digests lookup failed",
				"file_id", progress.FileID, "error", err)
		}
		return
	}

	// Страница KOReader нумеруется с 1 (GotoPage(tonumber(progress))).
	pageString := strconv.Itoa(*locator.Page + 1)
	deviceID := strings.TrimSpace(progress.DeviceID)
	if deviceID == "" {
		deviceID = "web"
	} else {
		deviceID = trimRunes("web:"+deviceID, 120)
	}
	base := reading.KOSyncProgress{
		Progress:   pageString,
		Percentage: progress.Fraction,
		Device:     "Web",
		DeviceID:   deviceID,
	}

	// Записываем под все известные дайджесты файла (partialMD5 исходного и
	// конвертированного варианта, MD5 имени): у разных устройств может стоять
	// checksum_method = binary или filename и разные форматы скачивания.
	digests := make(map[string]struct{}, len(digestList))
	for _, digest := range digestList {
		if digest != "" {
			digests[digest] = struct{}{}
		}
	}
	for digest := range digests {
		entry := base
		entry.Document = digest
		if _, err := b.reading.SaveKOSyncProgress(ctx, userID, entry); err != nil {
			b.logger.DebugContext(ctx, "web to KOSync progress bridge failed",
				"document", digest, "error", err)
		}
	}
}

func trimRunes(value string, maxRunes int) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	return string([]rune(value)[:maxRunes])
}
