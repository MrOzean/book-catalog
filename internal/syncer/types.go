// Package syncer — cursor-based синхронизация личных данных (M3):
// журнал изменений users.sqlite, pull по монотонному seq и идемпотентный
// push пакетов операций с разрешением конфликтов (LWW + baseVersion).
package syncer

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// EntityType — тип синхронизируемой сущности личных данных.
type EntityType string

const (
	EntityProgress     EntityType = "progress"
	EntityStatus       EntityType = "status"
	EntitySeriesStatus EntityType = "seriesStatus"
	EntityAnnotation   EntityType = "annotation"
	EntitySettings     EntityType = "settings"
	EntityShelf        EntityType = "shelf"
	EntityShelfItem    EntityType = "shelfItem"
	EntitySmartList    EntityType = "smartList"
)

// valid проверяет допустимость типа сущности.
func (entityType EntityType) valid() bool {
	switch entityType {
	case EntityProgress, EntityStatus, EntitySeriesStatus, EntityAnnotation, EntitySettings,
		EntityShelf, EntityShelfItem, EntitySmartList:
		return true
	default:
		return false
	}
}

// Operation — вид изменения в журнале и push-операции.
type Operation string

const (
	OpUpsert Operation = "upsert"
	OpDelete Operation = "delete"
)

// valid проверяет допустимость вида операции.
func (operation Operation) valid() bool {
	return operation == OpUpsert || operation == OpDelete
}

// Лимиты pull/push.
const (
	DefaultPullLimit = 200
	MaxPullLimit     = 500
	MaxPushBatchSize = 500
	maxEntityIDLen   = 128
)

// Entry — запись журнала изменений пользователя.
// Payload содержит JSON-снимок сущности (upsert) либо метаданные удаления
// (delete: идентификаторы, deletedAt, deviceId).
type Entry struct {
	Seq        int64           `json:"seq"`
	EntityType EntityType      `json:"entityType"`
	EntityID   uuid.UUID       `json:"entityId"`
	Operation  Operation       `json:"operation"`
	Payload    json.RawMessage `json:"payload" swaggertype:"object"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// PullResponse — страница журнала изменений после cursor.
// Следующий pull вызывается с cursor = nextCursor (включая случай
// hasMore=false: клиент сохраняет позицию для инкрементального чтения).
type PullResponse struct {
	Changes    []Entry `json:"changes"`
	NextCursor int64   `json:"nextCursor"`
	HasMore    bool    `json:"hasMore"`
	// ServerTime — серверное время ответа; клиент по нему правит смещение
	// своих часов для LWW-меток.
	ServerTime time.Time `json:"serverTime"`
	// ServerHLC — текущая Hybrid Logical Clock сервера; клиент применяет
	// receive-правило, чтобы его следующие метки были причинно позже.
	ServerHLC string `json:"serverHlc"`
	// Reset=true — курсор клиента больше текущего max(seq) журнала
	// (например, после restore users.sqlite из резервной копии): клиент
	// должен сбросить локальный курсор и выполнить полную синхронизацию.
	Reset bool `json:"reset,omitempty"`
}

// PushOperation — одна операция из клиентского outbox.
// OperationID — стабильный UUID операции (ключ идемпотентности).
// BaseVersion — версия сущности на клиенте (0 — клиент не знает версии
// либо создаёт новую запись). DeviceID может быть задан на уровне операции
// или батча.
type PushOperation struct {
	OperationID string          `json:"operationId"`
	EntityType  EntityType      `json:"entityType"`
	EntityID    uuid.UUID       `json:"entityId"`
	Operation   Operation       `json:"operation"`
	BaseVersion int64           `json:"baseVersion,omitempty"`
	UpdatedAt   *time.Time      `json:"updatedAt,omitempty"`
	HLC         string          `json:"hlc,omitempty"`
	DeviceID    string          `json:"deviceId,omitempty"`
	Data        json.RawMessage `json:"data,omitempty" swaggertype:"object"`
}

// PushBatch — пакет операций одного устройства.
type PushBatch struct {
	BatchID    string          `json:"batchId,omitempty"`
	DeviceID   string          `json:"deviceId,omitempty"`
	Operations []PushOperation `json:"operations"`
}

// OperationStatus — итог применения операции на сервере.
type OperationStatus string

const (
	// StatusApplied — операция принята и записана в журнал (либо удаление
	// уже отсутствующей сущности, которое считается выполненным).
	StatusApplied OperationStatus = "applied"
	// StatusConflict — запись отклонена как устаревшая (LWW или baseVersion):
	// Entity содержит актуальную серверную версию, по которой клиент сходится.
	StatusConflict OperationStatus = "conflict"
	// StatusRejected — операция некорректна и не будет принята при повторе
	// (например, operationId использован с другим телом).
	StatusRejected OperationStatus = "rejected"
)

// OperationResult — результат одной операции push.
type OperationResult struct {
	OperationID string          `json:"operationId"`
	Status      OperationStatus `json:"status"`
	// Duplicate=true — операция уже обрабатывалась ранее; результат возвращён
	// из кэша идемпотентности, повторного применения не было.
	Duplicate bool            `json:"duplicate,omitempty"`
	Entity    json.RawMessage `json:"entity,omitempty" swaggertype:"object"`
	Error     string          `json:"error,omitempty"`
}

// PushResponse — итог пакета. NextCursor — текущая позиция журнала
// пользователя; клиент выполняет pull от своего cursor, чтобы получить
// и свои принятые изменения (с каноническими version/id), и чужие.
type PushResponse struct {
	BatchID    string            `json:"batchId,omitempty"`
	Results    []OperationResult `json:"results"`
	NextCursor int64             `json:"nextCursor"`
	// ServerTime — серверное время ответа (калибровка часов клиента).
	ServerTime time.Time `json:"serverTime"`
	// ServerHLC — текущая HLC сервера для receive-правила клиента.
	ServerHLC string `json:"serverHlc"`
}
