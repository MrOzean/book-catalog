package reading

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
)

// ErrSeriesStatusNotSupported — хранилище чтения не поддерживает независимые
// статусы комиксных серий (например, тестовый fake только для Store).
var ErrSeriesStatusNotSupported = errors.New("series reading status is not supported by store")

// SeriesStatusRecord — независимый статус чтения комиксной серии пользователем.
// Хранится отдельно от статусов выпусков (reading_status) и не влияет на
// read_marks. StatusNone в базе строкой не хранится (удаление записи).
type SeriesStatusRecord struct {
	SeriesID   uuid.UUID `json:"seriesId"`
	Status     Status    `json:"status"`
	UpdatedAt  time.Time `json:"updatedAt"`
	HLC        string    `json:"hlc"`
	DeviceID   string    `json:"deviceId"`
	ServerTime time.Time `json:"-"`
}

// SeriesStatusInput — вход записи статуса серии. Status StatusNone удаляет
// запись (синхронизация использует operation "delete").
type SeriesStatusInput struct {
	SeriesID  uuid.UUID  `json:"seriesId"`
	Status    Status     `json:"status"`
	DeviceID  string     `json:"deviceId,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	HLC       string     `json:"hlc,omitempty"`
}

// seriesStatusStore — опциональное расширение Store для статусов серий;
// отделено от Store, чтобы существующие тестовые реализации Store не ломались.
type seriesStatusStore interface {
	// SetSeriesStatus записывает статус серии (upsert) либо удаляет его
	// (StatusNone) и пишет изменение в sync_journal. Возвращает признак
	// того, что запись в базе изменилась.
	SetSeriesStatus(ctx context.Context, userID uuid.UUID, record SeriesStatusRecord) (bool, error)
	// GetSeriesStatus возвращает статус серии; ErrStatusNotFound при отсутствии.
	GetSeriesStatus(ctx context.Context, userID, seriesID uuid.UUID) (SeriesStatusRecord, error)
	// ListSeriesStatusIDs возвращает ID серий пользователя с одним из статусов
	// (want/reading/done), отсортированные по updated_at DESC, series_id.
	ListSeriesStatusIDs(ctx context.Context, userID uuid.UUID, statuses []string) ([]uuid.UUID, error)
}

// bulkStatusStore — опциональное расширение Store для пакетной записи
// статусов выпусков одной транзакцией.
type bulkStatusStore interface {
	// SetStatusesBulk применяет LWW-запись/удаление статусов публикаций в одной
	// транзакции и возвращает ID публикаций, чьи строки реально изменились.
	SetStatusesBulk(ctx context.Context, userID uuid.UUID, records []StatusRecord) ([]uuid.UUID, error)
}

// bulkReadChangeNotifier — опциональный пакетный интерфейс нотификатора
// поискового индекса (реализация — search.MultiReadChangeNotifier).
type bulkReadChangeNotifier interface {
	ReadUsersBulkChanged(ctx context.Context, publicationIDs []uuid.UUID)
}

// PutSeriesStatus записывает независимый статус комиксной серии; StatusNone
// удаляет его. Статусы выпусков и read_marks не меняются, уведомление поиска
// не требуется.
func (service *Service) PutSeriesStatus(ctx context.Context, userID uuid.UUID, input SeriesStatusInput) (SeriesStatusRecord, error) {
	if service.seriesStatuses == nil {
		return SeriesStatusRecord{}, ErrSeriesStatusNotSupported
	}
	if input.SeriesID == uuid.Nil {
		return SeriesStatusRecord{}, ValidationError("seriesId is required")
	}
	input.Status = Status(strings.ToLower(strings.TrimSpace(string(input.Status))))
	if !input.Status.valid() {
		return SeriesStatusRecord{}, ValidationError("status must be \"want\", \"reading\", \"done\" or \"none\"")
	}
	deviceID, err := validateDeviceID(input.DeviceID)
	if err != nil {
		return SeriesStatusRecord{}, err
	}

	now := service.now().UTC()
	timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, now, deviceID, now, MaxClockSkew)
	existing, err := service.seriesStatuses.GetSeriesStatus(ctx, userID, input.SeriesID)
	if err == nil {
		existingHLC := existing.HLC
		if existingHLC == "" {
			existingHLC = hlc.FromTime(existing.UpdatedAt, existing.DeviceID).String()
		}
		if existingTimestamp, parseErr := hlc.Parse(existingHLC); parseErr == nil && !timestamp.After(existingTimestamp) {
			return existing, nil
		}
	} else if !errors.Is(err, ErrStatusNotFound) {
		return SeriesStatusRecord{}, err
	}
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	record := SeriesStatusRecord{
		SeriesID:   input.SeriesID,
		Status:     input.Status,
		UpdatedAt:  updatedAt,
		HLC:        timestamp.String(),
		DeviceID:   deviceID,
		ServerTime: now,
	}
	if _, err := service.seriesStatuses.SetSeriesStatus(ctx, userID, record); err != nil {
		return SeriesStatusRecord{}, err
	}
	if input.Status == StatusNone {
		// Форма ответа согласована с PutStatus: удалённый статус — "none".
		return SeriesStatusRecord{SeriesID: input.SeriesID, Status: StatusNone}, nil
	}
	return record, nil
}

// GetSeriesStatus возвращает статус серии пользователя; ErrStatusNotFound,
// если статус не задан.
func (service *Service) GetSeriesStatus(ctx context.Context, userID, seriesID uuid.UUID) (SeriesStatusRecord, error) {
	if service.seriesStatuses == nil {
		return SeriesStatusRecord{}, ErrSeriesStatusNotSupported
	}
	if seriesID == uuid.Nil {
		return SeriesStatusRecord{}, ValidationError("seriesId is required")
	}
	return service.seriesStatuses.GetSeriesStatus(ctx, userID, seriesID)
}

// ListSeriesStatusIDs возвращает ID серий пользователя с указанными явными
// статусами (want/reading/done, регистронезависимо; none для фильтра запрещён).
func (service *Service) ListSeriesStatusIDs(ctx context.Context, userID uuid.UUID, statuses []string) ([]uuid.UUID, error) {
	if service.seriesStatuses == nil {
		return nil, ErrSeriesStatusNotSupported
	}
	normalized := make([]string, 0, len(statuses))
	seen := make(map[string]struct{}, len(statuses))
	for _, raw := range statuses {
		value := strings.ToLower(strings.TrimSpace(raw))
		if value != string(StatusWant) && value != string(StatusReading) && value != string(StatusDone) {
			return nil, ValidationError("seriesStatus must be \"want\", \"reading\" or \"done\"")
		}
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			normalized = append(normalized, value)
		}
	}
	ids, err := service.seriesStatuses.ListSeriesStatusIDs(ctx, userID, normalized)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []uuid.UUID{}
	}
	return ids, nil
}

// SetStatusesBulk пакетно применяет статусы выпусков (например, все выпуски
// серии) одной транзакцией хранилища. Возвращает число применённых записей.
func (service *Service) SetStatusesBulk(ctx context.Context, userID uuid.UUID, inputs []StatusInput) (int, error) {
	if len(inputs) == 0 {
		return 0, nil
	}
	now := service.now().UTC()
	records := make([]StatusRecord, 0, len(inputs))
	for _, input := range inputs {
		if input.PublicationID == uuid.Nil {
			return 0, ValidationError("publicationId is required")
		}
		status := Status(strings.ToLower(strings.TrimSpace(string(input.Status))))
		if !status.valid() {
			return 0, ValidationError("status must be \"want\", \"reading\", \"done\" or \"none\"")
		}
		deviceID, err := validateDeviceID(input.DeviceID)
		if err != nil {
			return 0, err
		}
		timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, now, deviceID, now, MaxClockSkew)
		records = append(records, StatusRecord{
			PublicationID: input.PublicationID,
			Status:        status,
			UpdatedAt:     time.Unix(0, timestamp.Physical).UTC(),
			HLC:           timestamp.String(),
			DeviceID:      deviceID,
			ContentHash:   input.ContentHash,
			ServerTime:    now,
		})
	}

	var appliedIDs []uuid.UUID
	if bulk, ok := service.store.(bulkStatusStore); ok {
		var err error
		appliedIDs, err = bulk.SetStatusesBulk(ctx, userID, records)
		if err != nil {
			return 0, err
		}
	} else {
		// Фолбэк для простых fake-реализаций Store без пакетного метода.
		appliedIDs = make([]uuid.UUID, 0, len(records))
		for _, record := range records {
			if _, err := service.PutStatus(ctx, userID, StatusInput{
				PublicationID: record.PublicationID,
				Status:        record.Status,
				ContentHash:   record.ContentHash,
				DeviceID:      record.DeviceID,
				UpdatedAt:     &record.UpdatedAt,
				HLC:           record.HLC,
			}); err != nil {
				return 0, err
			}
			appliedIDs = append(appliedIDs, record.PublicationID)
		}
		return len(appliedIDs), nil
	}

	// Проекция read_marks и статусы выпусков изменились — обновляем документы
	// публикаций в поисковом индексе (пакетно, если нотификатор это умеет).
	if len(appliedIDs) > 0 && service.notifier != nil {
		if bulkNotifier, ok := service.notifier.(bulkReadChangeNotifier); ok {
			bulkNotifier.ReadUsersBulkChanged(ctx, appliedIDs)
		} else {
			for _, id := range appliedIDs {
				service.notifyReadChange(ctx, id)
			}
		}
	}
	return len(appliedIDs), nil
}
