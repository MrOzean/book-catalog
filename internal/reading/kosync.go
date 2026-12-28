package reading

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ErrKOSyncProgressNotFound — позиция KOSync для документа ещё не сохранена.
var ErrKOSyncProgressNotFound = errors.New("KOSync progress not found")

// ErrKOSyncStoreUnavailable — хранилище не реализует таблицу KOSync.
var ErrKOSyncStoreUnavailable = errors.New("KOSync progress store is unavailable")

// KOSyncProgress — одна нативная позиция протокола KOSync v1 по паре
// (пользователь, document). Progress — всегда строка (xpointer CRe или
// десятичный номер страницы) и обязана round-trip'иться без изменений.
// Timestamp — серверное время записи в unix-секундах. Пустой DeviceID
// означает, что клиент при PUT его не передал (на GET ключ опускается).
type KOSyncProgress struct {
	Document   string  `json:"document"`
	Progress   string  `json:"progress"`
	Percentage float64 `json:"percentage"`
	Device     string  `json:"device"`
	DeviceID   string  `json:"deviceId,omitempty"`
	Timestamp  int64   `json:"timestamp"`
}

// kosyncProgressStore — необязательная часть reading.Store (как shelfStore):
// хранение нативных позиций KOSync в users.sqlite. Поддерживается через
// type assertion, чтобы существующие fake-сторы тестов не менялись.
type kosyncProgressStore interface {
	// UpsertKOSyncProgress выполняет безусловный LWW-upsert (поздняя запись
	// на сервере выигрывает всегда, даже при меньшем проценте — K-PUT-5).
	UpsertKOSyncProgress(ctx context.Context, userID uuid.UUID, entry KOSyncProgress) (KOSyncProgress, error)
	// GetKOSyncProgress возвращает ErrKOSyncProgressNotFound, если документа нет.
	GetKOSyncProgress(ctx context.Context, userID uuid.UUID, document string) (KOSyncProgress, error)
}

// MaxKOSyncDocumentLength — верхний лимит длины opaque id документа KOSync.
const MaxKOSyncDocumentLength = 128

// SetProgressListener регистрирует обработчик принятых позиций чтения
// (мост web → KOSync). Вызывается синхронно после коммита принятой записи
// PutProgress (result.Applied == true); обработчик не должен вызывать
// PutProgress повторно. Регистрируется один раз при старте сервера.
func (service *Service) SetProgressListener(listener func(ctx context.Context, userID uuid.UUID, progress Progress)) {
	service.progressListener = listener
}

// SaveKOSyncProgress сохраняет позицию протокола KOSync с серверной меткой
// времени в unix-секундах (клиентский timestamp игнорируется протоколом).
func (service *Service) SaveKOSyncProgress(ctx context.Context, userID uuid.UUID, entry KOSyncProgress) (KOSyncProgress, error) {
	if service.kosync == nil {
		return KOSyncProgress{}, ErrKOSyncStoreUnavailable
	}
	entry.Document = strings.TrimSpace(entry.Document)
	if entry.Document == "" || strings.Contains(entry.Document, ":") || utf8.RuneCountInString(entry.Document) > MaxKOSyncDocumentLength {
		return KOSyncProgress{}, ValidationError("invalid KOSync document id")
	}
	if math.IsNaN(entry.Percentage) || math.IsInf(entry.Percentage, 0) {
		return KOSyncProgress{}, ValidationError("invalid KOSync percentage")
	}
	if entry.Percentage < 0 {
		entry.Percentage = 0
	} else if entry.Percentage > 1 {
		entry.Percentage = 1
	}
	if strings.TrimSpace(entry.Device) == "" {
		return KOSyncProgress{}, ValidationError("KOSync device is required")
	}
	entry.Timestamp = service.now().UTC().Unix()
	stored, err := service.kosync.UpsertKOSyncProgress(ctx, userID, entry)
	if err != nil {
		return KOSyncProgress{}, fmt.Errorf("save KOSync progress: %w", err)
	}
	return stored, nil
}

// GetKOSyncProgress возвращает позицию KOSync документа пользователя и
// признак найдена. Для неизвестного документа — (пустая, false, nil):
// по протоколу KOSync это HTTP 200 с пустым объектом {}, а не 404.
func (service *Service) GetKOSyncProgress(ctx context.Context, userID uuid.UUID, document string) (KOSyncProgress, bool, error) {
	if service.kosync == nil {
		return KOSyncProgress{}, false, ErrKOSyncStoreUnavailable
	}
	entry, err := service.kosync.GetKOSyncProgress(ctx, userID, strings.TrimSpace(document))
	if errors.Is(err, ErrKOSyncProgressNotFound) {
		return KOSyncProgress{}, false, nil
	}
	if err != nil {
		return KOSyncProgress{}, false, fmt.Errorf("get KOSync progress: %w", err)
	}
	return entry, true, nil
}
