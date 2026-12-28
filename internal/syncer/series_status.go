package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
)

// applySeriesStatus применяет push-операцию независимого статуса комиксной
// серии (op.EntityID = comic_series.id). Конфликты — LWW по HLC с защитой от
// воскрешения удалённого статуса tombstone'ом. Статусы выпусков и read_marks
// эта операция не затрагивает.
func (service *Service) applySeriesStatus(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	target := reading.StatusNone
	if op.Operation == OpUpsert {
		var data statusPushData
		if err := decodePushData(op.Data, &data); err != nil {
			return OperationResult{}, err
		}
		target = reading.Status(strings.ToLower(strings.TrimSpace(string(data.Status))))
		// Сброс статуса при sync передаётся как operation "delete", а не upsert none.
		if target != reading.StatusWant && target != reading.StatusReading && target != reading.StatusDone {
			return OperationResult{
				OperationID: op.OperationID,
				Status:      StatusRejected,
				Error:       "status must be want, reading or done",
			}, nil
		}
	}

	now := service.now().UTC()
	timestamp := operationHLC(op, deviceID, now)
	tombstone, err := service.store.LastTombstone(ctx, userID, EntitySeriesStatus, op.EntityID)
	if err != nil {
		return OperationResult{}, err
	}
	if target != reading.StatusNone && tombstone != nil && !timestamp.After(tombstoneHLC(tombstone)) {
		encoded, marshalErr := json.Marshal(map[string]any{
			"seriesId": op.EntityID,
			"deleted":  true,
			"hlc":      tombstone.HLC,
		})
		if marshalErr != nil {
			return OperationResult{}, marshalErr
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
	}
	existing, err := service.reading.GetSeriesStatus(ctx, userID, op.EntityID)
	if err == nil {
		existingHLC := existing.HLC
		if existingHLC == "" {
			existingHLC = hlc.FromTime(existing.UpdatedAt, existing.DeviceID).String()
		}
		existingTimestamp, parseErr := hlc.Parse(existingHLC)
		if parseErr == nil && !timestamp.After(existingTimestamp) {
			encoded, marshalErr := json.Marshal(existing)
			if marshalErr != nil {
				return OperationResult{}, marshalErr
			}
			return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
		}
	} else if !errors.Is(err, reading.ErrStatusNotFound) {
		return OperationResult{}, err
	}

	if target != reading.StatusNone && service.series != nil {
		if _, err := service.series.GetComicSeries(ctx, op.EntityID); err != nil {
			if errors.Is(err, catalog.ErrSeriesNotFound) {
				return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "series not found"}, nil
			}
			return OperationResult{}, err
		}
	}

	record, err := service.reading.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID:  op.EntityID,
		Status:    target,
		DeviceID:  deviceID,
		UpdatedAt: op.UpdatedAt,
		HLC:       timestamp.String(),
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return OperationResult{}, err
	}
	return OperationResult{OperationID: op.OperationID, Status: StatusApplied, Entity: encoded}, nil
}
