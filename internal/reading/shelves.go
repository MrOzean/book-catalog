package reading

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MaxShelfNameLength — предел длины названия полки/умного списка (руны).
const MaxShelfNameLength = 120

// MaxSmartListRuleSize — предел размера JSON-правила умного списка.
const MaxSmartListRuleSize = 16384

// ErrShelfNotFound — полка не найдена.
var ErrShelfNotFound = errors.New("shelf not found")

// ErrShelfItemNotFound — элемент полки не найден.
var ErrShelfItemNotFound = errors.New("shelf item not found")

// ErrSmartListNotFound — умный список не найден.
var ErrSmartListNotFound = errors.New("smart list not found")

// Shelf — личная именованная полка с ручным наполнением.
type Shelf struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	HLC         string    `json:"hlc,omitempty"`
	DeviceID    string    `json:"deviceId,omitempty"`
}

// ShelfItem — книга/выпуск или комиксная серия в личной полке. Ровно одно из
// PublicationID или SeriesID заполнено. ID детерминирован от цели элемента
// (shelf_id + publication_id либо shelf_id + series_id), position —
// fractional-index ключ порядка.
type ShelfItem struct {
	ID            uuid.UUID  `json:"id"`
	ShelfID       uuid.UUID  `json:"shelfId"`
	PublicationID *uuid.UUID `json:"publicationId,omitempty"`
	SeriesID      *uuid.UUID `json:"seriesId,omitempty"`
	Position      string     `json:"position,omitempty"`
	AddedAt       time.Time  `json:"addedAt"`
	Version       int64      `json:"version"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	HLC           string     `json:"hlc,omitempty"`
	DeviceID      string     `json:"deviceId,omitempty"`
}

// SmartList — сохранённое динамическое правило фильтров каталога.
type SmartList struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	Rule      json.RawMessage `json:"rule" swaggertype:"object"`
	Version   int64           `json:"version"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	HLC       string          `json:"hlc,omitempty"`
	DeviceID  string          `json:"deviceId,omitempty"`
}

// shelfStore — персистентность полок и умных списков в users.sqlite.
type shelfStore interface {
	GetShelf(ctx context.Context, userID, shelfID uuid.UUID) (Shelf, error)
	ListShelves(ctx context.Context, userID uuid.UUID) ([]Shelf, error)
	SaveShelf(ctx context.Context, userID uuid.UUID, shelf Shelf, now time.Time) (Shelf, bool, error)
	// DeleteShelf удаляет полку и каскадно её элементы, пишет tombstone'ы
	// в sync-журнал и возвращает число удалённых элементов.
	DeleteShelf(ctx context.Context, userID, shelfID uuid.UUID, deleteHLC string, deviceID string, now time.Time) (int, error)
	GetShelfItem(ctx context.Context, userID, itemID uuid.UUID) (ShelfItem, error)
	ListShelfItems(ctx context.Context, userID, shelfID uuid.UUID) ([]ShelfItem, error)
	SaveShelfItem(ctx context.Context, userID uuid.UUID, item ShelfItem, now time.Time) (ShelfItem, bool, error)
	DeleteShelfItem(ctx context.Context, userID, itemID uuid.UUID, deleteHLC string, deviceID string, now time.Time) error
	GetSmartList(ctx context.Context, userID, listID uuid.UUID) (SmartList, error)
	ListSmartLists(ctx context.Context, userID uuid.UUID) ([]SmartList, error)
	SaveSmartList(ctx context.Context, userID uuid.UUID, list SmartList, now time.Time) (SmartList, bool, error)
	DeleteSmartList(ctx context.Context, userID, listID uuid.UUID, deleteHLC string, deviceID string, now time.Time) error
}

func validateEntityName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ValidationError("name is required")
	}
	if utf8.RuneCountInString(name) > MaxShelfNameLength {
		return "", ValidationError(fmt.Sprintf("name must be at most %d characters", MaxShelfNameLength))
	}
	return name, nil
}

// GetShelf возвращает полку пользователя.
func (service *Service) GetShelf(ctx context.Context, userID, shelfID uuid.UUID) (Shelf, error) {
	if shelfID == uuid.Nil {
		return Shelf{}, ValidationError("shelfId is required")
	}
	return service.shelves.GetShelf(ctx, userID, shelfID)
}

// ListShelves возвращает все полки пользователя в порядке создания.
func (service *Service) ListShelves(ctx context.Context, userID uuid.UUID) ([]Shelf, error) {
	return service.shelves.ListShelves(ctx, userID)
}

// SaveShelf применяет LWW-upsert полки (sync push). Applied=false — запись
// отклонена как устаревшая, возвращена актуальная серверная полка.
func (service *Service) SaveShelf(ctx context.Context, userID uuid.UUID, shelf Shelf) (Shelf, bool, error) {
	if shelf.ID == uuid.Nil {
		return Shelf{}, false, ValidationError("shelf id is required")
	}
	name, err := validateEntityName(shelf.Name)
	if err != nil {
		return Shelf{}, false, err
	}
	shelf.Name = name
	shelf.Description = strings.TrimSpace(shelf.Description)
	if len(shelf.Description) > 4000 {
		return Shelf{}, false, ValidationError("description must be at most 4000 characters")
	}
	deviceID, err := validateDeviceID(shelf.DeviceID)
	if err != nil {
		return Shelf{}, false, err
	}
	shelf.DeviceID = deviceID
	now := service.now().UTC()
	if shelf.UpdatedAt.IsZero() {
		shelf.UpdatedAt = now
	}
	if shelf.CreatedAt.IsZero() {
		shelf.CreatedAt = shelf.UpdatedAt
	}
	return service.shelves.SaveShelf(ctx, userID, shelf, now)
}

// DeleteShelf удаляет полку и все её элементы (удаление сильнее офлайн-правок).
func (service *Service) DeleteShelf(ctx context.Context, userID, shelfID uuid.UUID, hlcValue, deviceID string) (int, error) {
	if shelfID == uuid.Nil {
		return 0, ValidationError("shelfId is required")
	}
	deviceID, err := validateDeviceID(deviceID)
	if err != nil {
		return 0, err
	}
	now := service.now().UTC()
	return service.shelves.DeleteShelf(ctx, userID, shelfID, hlcValue, deviceID, now)
}

// GetShelfItem возвращает элемент полки.
func (service *Service) GetShelfItem(ctx context.Context, userID, itemID uuid.UUID) (ShelfItem, error) {
	return service.shelves.GetShelfItem(ctx, userID, itemID)
}

// ListShelfItems возвращает элементы полки в порядке position, added_at, id.
func (service *Service) ListShelfItems(ctx context.Context, userID, shelfID uuid.UUID) ([]ShelfItem, error) {
	return service.shelves.ListShelfItems(ctx, userID, shelfID)
}

// SaveShelfItem применяет LWW-upsert элемента полки.
func (service *Service) SaveShelfItem(ctx context.Context, userID uuid.UUID, item ShelfItem) (ShelfItem, bool, error) {
	if item.ID == uuid.Nil || item.ShelfID == uuid.Nil {
		return ShelfItem{}, false, ValidationError("item id and shelfId are required")
	}
	hasPublication := item.PublicationID != nil && *item.PublicationID != uuid.Nil
	hasSeries := item.SeriesID != nil && *item.SeriesID != uuid.Nil
	if hasPublication == hasSeries {
		return ShelfItem{}, false, ValidationError("exactly one of publicationId or seriesId is required")
	}
	if len(item.Position) > 1024 {
		return ShelfItem{}, false, ValidationError("position must be at most 1024 bytes")
	}
	deviceID, err := validateDeviceID(item.DeviceID)
	if err != nil {
		return ShelfItem{}, false, err
	}
	item.DeviceID = deviceID
	now := service.now().UTC()
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = now
	}
	if item.AddedAt.IsZero() {
		item.AddedAt = item.UpdatedAt
	}
	return service.shelves.SaveShelfItem(ctx, userID, item, now)
}

// DeleteShelfItem удаляет элемент полки (tombstone в sync-журнале).
func (service *Service) DeleteShelfItem(ctx context.Context, userID, itemID uuid.UUID, hlcValue, deviceID string) error {
	return service.shelves.DeleteShelfItem(ctx, userID, itemID, hlcValue, deviceID, service.now().UTC())
}

// GetSmartList возвращает умный список пользователя.
func (service *Service) GetSmartList(ctx context.Context, userID, listID uuid.UUID) (SmartList, error) {
	if listID == uuid.Nil {
		return SmartList{}, ValidationError("smartListId is required")
	}
	return service.shelves.GetSmartList(ctx, userID, listID)
}

// ListSmartLists возвращает умные списки пользователя.
func (service *Service) ListSmartLists(ctx context.Context, userID uuid.UUID) ([]SmartList, error) {
	return service.shelves.ListSmartLists(ctx, userID)
}

// SaveSmartList применяет LWW-upsert умного списка.
func (service *Service) SaveSmartList(ctx context.Context, userID uuid.UUID, list SmartList) (SmartList, bool, error) {
	if list.ID == uuid.Nil {
		return SmartList{}, false, ValidationError("smart list id is required")
	}
	name, err := validateEntityName(list.Name)
	if err != nil {
		return SmartList{}, false, err
	}
	list.Name = name
	rule := strings.TrimSpace(string(list.Rule))
	if rule == "" {
		return SmartList{}, false, ValidationError("rule is required")
	}
	if len(rule) > MaxSmartListRuleSize {
		return SmartList{}, false, ValidationError(fmt.Sprintf("rule must be at most %d bytes", MaxSmartListRuleSize))
	}
	if !json.Valid([]byte(rule)) {
		return SmartList{}, false, ValidationError("rule must be valid JSON")
	}
	list.Rule = json.RawMessage(rule)
	deviceID, err := validateDeviceID(list.DeviceID)
	if err != nil {
		return SmartList{}, false, err
	}
	list.DeviceID = deviceID
	now := service.now().UTC()
	if list.UpdatedAt.IsZero() {
		list.UpdatedAt = now
	}
	if list.CreatedAt.IsZero() {
		list.CreatedAt = list.UpdatedAt
	}
	return service.shelves.SaveSmartList(ctx, userID, list, now)
}

// DeleteSmartList удаляет умный список (tombstone в sync-журнале).
func (service *Service) DeleteSmartList(ctx context.Context, userID, listID uuid.UUID, hlcValue, deviceID string) error {
	if listID == uuid.Nil {
		return ValidationError("smartListId is required")
	}
	return service.shelves.DeleteSmartList(ctx, userID, listID, hlcValue, deviceID, service.now().UTC())
}
