package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

type shelfPushData struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
}

func (service *Service) applyShelf(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	now := service.now().UTC()
	timestamp := operationHLC(op, deviceID, now)
	if op.Operation == OpDelete {
		if _, err := service.reading.DeleteShelf(ctx, userID, op.EntityID, timestamp.String(), deviceID); err != nil {
			return rejectOnValidation(err, op.OperationID)
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
	}

	var data shelfPushData
	if err := decodePushData(op.Data, &data); err != nil {
		return OperationResult{}, err
	}
	if tombstone, err := service.store.LastTombstone(ctx, userID, EntityShelf, op.EntityID); err != nil {
		return OperationResult{}, err
	} else if tombstone != nil {
		return deletedConflictResult(op.OperationID, map[string]any{"id": op.EntityID, "deleted": true})
	}
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	createdAt := updatedAt
	if data.CreatedAt != nil && !data.CreatedAt.IsZero() {
		createdAt = data.CreatedAt.UTC()
	}
	saved, applied, err := service.reading.SaveShelf(ctx, userID, reading.Shelf{
		ID:          op.EntityID,
		Name:        data.Name,
		Description: data.Description,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
		HLC:         timestamp.String(),
		DeviceID:    deviceID,
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	if !applied {
		return conflictResult(op.OperationID, saved)
	}
	return appliedEntityResult(op.OperationID, saved)
}

type shelfItemPushData struct {
	ShelfID       uuid.UUID  `json:"shelfId"`
	PublicationID *uuid.UUID `json:"publicationId,omitempty"`
	SeriesID      *uuid.UUID `json:"seriesId,omitempty"`
	Position      string     `json:"position,omitempty"`
	AddedAt       *time.Time `json:"addedAt,omitempty"`
}

func (service *Service) applyShelfItem(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	now := service.now().UTC()
	timestamp := operationHLC(op, deviceID, now)
	if op.Operation == OpDelete {
		if err := service.reading.DeleteShelfItem(ctx, userID, op.EntityID, timestamp.String(), deviceID); err != nil {
			return rejectOnValidation(err, op.OperationID)
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
	}

	var data shelfItemPushData
	if err := decodePushData(op.Data, &data); err != nil {
		return OperationResult{}, err
	}
	hasPublication := data.PublicationID != nil && *data.PublicationID != uuid.Nil
	hasSeries := data.SeriesID != nil && *data.SeriesID != uuid.Nil
	if data.ShelfID == uuid.Nil || hasPublication == hasSeries {
		return OperationResult{
			OperationID: op.OperationID,
			Status:      StatusRejected,
			Error:       "shelfId and exactly one of publicationId or seriesId are required",
		}, nil
	}
	// ID элемента детерминирован (shelfId+publicationId), поэтому повторное
	// добавление книги после удаления приходит с тем же id. Tombstone сильнее
	// офлайн-правки, но более свежий upsert (HLC позже удаления) воскрешает
	// элемент — как у прогресса/статусов.
	if tombstone, err := service.store.LastTombstone(ctx, userID, EntityShelfItem, op.EntityID); err != nil {
		return OperationResult{}, err
	} else if tombstone != nil && !timestamp.After(tombstoneHLC(tombstone)) {
		// Возвращаем метку tombstone, чтобы клиент не затирал более свежую
		// локальную ре-добавку, ожидающую push (сравнение по HLC).
		return deletedConflictResult(op.OperationID, map[string]any{
			"id":        op.EntityID,
			"shelfId":   data.ShelfID,
			"deleted":   true,
			"hlc":       tombstone.HLC,
			"deletedAt": tombstone.DeletedAt,
		})
	}
	if tombstone, err := service.store.LastTombstone(ctx, userID, EntityShelf, data.ShelfID); err != nil {
		return OperationResult{}, err
	} else if tombstone != nil {
		return deletedConflictResult(op.OperationID, map[string]any{"id": op.EntityID, "shelfId": data.ShelfID, "deleted": true})
	}
	if hasSeries && service.series != nil {
		if _, err := service.series.GetComicSeries(ctx, *data.SeriesID); err != nil {
			if errors.Is(err, catalog.ErrSeriesNotFound) {
				return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "series not found"}, nil
			}
			return OperationResult{}, err
		}
	}
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	addedAt := updatedAt
	if data.AddedAt != nil && !data.AddedAt.IsZero() {
		addedAt = data.AddedAt.UTC()
	}
	saved, applied, err := service.reading.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID:            op.EntityID,
		ShelfID:       data.ShelfID,
		PublicationID: data.PublicationID,
		SeriesID:      data.SeriesID,
		Position:      data.Position,
		AddedAt:       addedAt,
		UpdatedAt:     updatedAt,
		HLC:           timestamp.String(),
		DeviceID:      deviceID,
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	if !applied {
		return conflictResult(op.OperationID, saved)
	}
	return appliedEntityResult(op.OperationID, saved)
}

type smartListPushData struct {
	Name      string          `json:"name"`
	Rule      json.RawMessage `json:"rule"`
	CreatedAt *time.Time      `json:"createdAt,omitempty"`
}

func (service *Service) applySmartList(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	now := service.now().UTC()
	timestamp := operationHLC(op, deviceID, now)
	if op.Operation == OpDelete {
		if err := service.reading.DeleteSmartList(ctx, userID, op.EntityID, timestamp.String(), deviceID); err != nil {
			return rejectOnValidation(err, op.OperationID)
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
	}

	var data smartListPushData
	if err := decodePushData(op.Data, &data); err != nil {
		return OperationResult{}, err
	}
	if len(data.Rule) == 0 {
		return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "rule is required"}, nil
	}
	query, err := catalog.ParseSmartListRule(data.Rule)
	if err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: validationErr.Error()}, nil
		}
		return OperationResult{}, err
	}
	canonicalRule, err := json.Marshal(catalog.SmartListRuleFromQuery(query))
	if err != nil {
		return OperationResult{}, err
	}
	if tombstone, err := service.store.LastTombstone(ctx, userID, EntitySmartList, op.EntityID); err != nil {
		return OperationResult{}, err
	} else if tombstone != nil {
		return deletedConflictResult(op.OperationID, map[string]any{"id": op.EntityID, "deleted": true})
	}
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	createdAt := updatedAt
	if data.CreatedAt != nil && !data.CreatedAt.IsZero() {
		createdAt = data.CreatedAt.UTC()
	}
	saved, applied, err := service.reading.SaveSmartList(ctx, userID, reading.SmartList{
		ID:        op.EntityID,
		Name:      data.Name,
		Rule:      canonicalRule,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
		HLC:       timestamp.String(),
		DeviceID:  deviceID,
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	if !applied {
		return conflictResult(op.OperationID, saved)
	}
	return appliedEntityResult(op.OperationID, saved)
}

func deletedConflictResult(operationID string, payload map[string]any) (OperationResult, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return OperationResult{}, err
	}
	return OperationResult{OperationID: operationID, Status: StatusConflict, Entity: encoded}, nil
}
