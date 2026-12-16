package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/users"
)

// FileResolver резолвит media-файл каталога (публикация, формат, хэш) по ID.
type FileResolver interface {
	GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, error)
}

// PublicationResolver резолвит публикацию каталога по ID.
type PublicationResolver interface {
	GetPublication(ctx context.Context, id uuid.UUID) (catalog.Publication, error)
}

// Service — оркестратор синхронизации: отдаёт журнал через Pull и применяет
// пакеты Push через доменные сервисы reading/users (сохраняя автостатус,
// read_marks и атомарную запись в sync_journal).
type eventSubscriber struct {
	userID uuid.UUID
	ch     chan struct{}
}

type Service struct {
	store        *Store
	reading      *reading.Service
	users        *users.Service
	files        FileResolver
	publications PublicationResolver
	now          func() time.Time

	eventsMu         sync.Mutex
	eventsNextID     int64
	eventSubscribers map[int64]eventSubscriber
}

// NewService создаёт сервис синхронизации. files и publications могут быть
// nil в тестах, не использующих progress/status/annotation push.
func NewService(
	store *Store,
	readingService *reading.Service,
	userService *users.Service,
	files FileResolver,
	publications PublicationResolver,
) *Service {
	return &Service{
		store:        store,
		reading:      readingService,
		users:        userService,
		files:        files,
		publications: publications,
		now:          time.Now,
	}
}

// Pull возвращает страницу изменений пользователя после cursor.
func (service *Service) Pull(ctx context.Context, userID uuid.UUID, cursor int64, limit int) (PullResponse, error) {
	if cursor < 0 {
		return PullResponse{}, ValidationError("cursor must be >= 0")
	}
	if limit <= 0 {
		limit = DefaultPullLimit
	}
	if limit > MaxPullLimit {
		return PullResponse{}, ValidationError(fmt.Sprintf("limit must be at most %d", MaxPullLimit))
	}
	if cursor > 0 {
		lastSeq, err := service.store.LastSeq(ctx, userID)
		if err != nil {
			return PullResponse{}, err
		}
		if cursor > lastSeq {
			return PullResponse{
				Changes:    []Entry{},
				NextCursor: lastSeq,
				Reset:      true,
				ServerTime: service.now().UTC(),
			}, nil
		}
	}
	entries, err := service.store.Pull(ctx, userID, cursor, limit+1)
	if err != nil {
		return PullResponse{}, err
	}
	response := PullResponse{Changes: entries, NextCursor: cursor, ServerTime: service.now().UTC()}
	if len(entries) > limit {
		response.Changes = entries[:limit]
		response.HasMore = true
	}
	if len(response.Changes) > 0 {
		response.NextCursor = response.Changes[len(response.Changes)-1].Seq
	}
	return response, nil
}

// Push применяет пакет операций устройства. Каждая операция идемпотентна по
// operationId: при повторной доставке (в том числе всего батча после потери
// ответа) возвращается сохранённый результат без повторной записи.
// Ошибка валидации одной операции не прерывает батч (статус rejected), а
// инфраструктурная ошибка прерывает Push с ошибкой — клиент повторит батч,
// уже обработанные операции не применятся повторно.
func (service *Service) Push(ctx context.Context, userID uuid.UUID, batch PushBatch) (PushResponse, error) {
	if len(batch.Operations) > MaxPushBatchSize {
		return PushResponse{}, ValidationError(fmt.Sprintf("batch must contain at most %d operations", MaxPushBatchSize))
	}
	batchDeviceID, err := normalizeDeviceID(batch.DeviceID)
	if err != nil {
		return PushResponse{}, err
	}

	response := PushResponse{
		BatchID: batch.BatchID,
		Results: make([]OperationResult, 0, len(batch.Operations)),
	}
	for _, operation := range batch.Operations {
		deviceID := batchDeviceID
		if operation.DeviceID != "" {
			deviceID, err = normalizeDeviceID(operation.DeviceID)
			if err != nil {
				response.Results = append(response.Results, OperationResult{
					OperationID: operation.OperationID,
					Status:      StatusRejected,
					Error:       err.Error(),
				})
				continue
			}
		}
		result, err := service.applyIdempotent(ctx, userID, operation, deviceID)
		if err != nil {
			var validationErr ValidationError
			if errors.As(err, &validationErr) {
				result = OperationResult{
					OperationID: operation.OperationID,
					Status:      StatusRejected,
					Error:       validationErr.Error(),
				}
			} else {
				return PushResponse{}, err
			}
		}
		response.Results = append(response.Results, result)
	}
	response.NextCursor, err = service.store.LastSeq(ctx, userID)
	if err != nil {
		return PushResponse{}, err
	}
	response.ServerTime = service.now().UTC()
	return response, nil
}

// ValidationError — некорректный запрос pull/push (мапится HTTP-слоем в 400).
type ValidationError string

func (err ValidationError) Error() string { return string(err) }

func normalizeDeviceID(deviceID string) (string, error) {
	deviceID = strings.TrimSpace(deviceID)
	if len(deviceID) > maxEntityIDLen {
		return "", ValidationError(fmt.Sprintf("deviceId must be at most %d characters", maxEntityIDLen))
	}
	return deviceID, nil
}

func (service *Service) applyIdempotent(
	ctx context.Context,
	userID uuid.UUID,
	op PushOperation,
	deviceID string,
) (OperationResult, error) {
	if op.OperationID == "" || len(op.OperationID) > maxEntityIDLen {
		return OperationResult{}, ValidationError("operationId is required (max 128 characters)")
	}
	if !op.EntityType.valid() {
		return OperationResult{}, ValidationError("entityType must be progress, status, annotation or settings")
	}
	if op.EntityID == uuid.Nil && op.EntityType != EntitySettings {
		return OperationResult{}, ValidationError("entityId is required")
	}
	if !op.Operation.valid() {
		return OperationResult{}, ValidationError("operation must be upsert or delete")
	}
	if op.BaseVersion < 0 {
		return OperationResult{}, ValidationError("baseVersion must be >= 0")
	}

	payload, err := json.Marshal(op)
	if err != nil {
		return OperationResult{}, ValidationError("invalid operation payload")
	}
	digest := sha256.Sum256(payload)
	requestHash := hex.EncodeToString(digest[:])

	processed, err := service.store.GetProcessed(ctx, userID, op.OperationID)
	if err != nil {
		return OperationResult{}, err
	}
	if processed != nil {
		if processed.RequestHash != requestHash {
			return OperationResult{
				OperationID: op.OperationID,
				Status:      StatusRejected,
				Error:       "operationId was already used with a different payload",
			}, nil
		}
		result := processed.Response
		result.Duplicate = true
		return result, nil
	}

	result, err := service.apply(ctx, userID, op, deviceID)
	if err != nil {
		return OperationResult{}, err
	}
	if err := service.store.SaveProcessed(ctx, userID, op.OperationID, requestHash, result, service.now().UTC()); err != nil {
		return OperationResult{}, err
	}
	return result, nil
}

func (service *Service) apply(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	switch op.EntityType {
	case EntityProgress:
		return service.applyProgress(ctx, userID, op, deviceID)
	case EntityStatus:
		return service.applyStatus(ctx, userID, op, deviceID)
	case EntityAnnotation:
		return service.applyAnnotation(ctx, userID, op, deviceID)
	case EntitySettings:
		return service.applySettings(ctx, userID, op)
	default:
		return OperationResult{}, ValidationError("unsupported entityType")
	}
}

type progressPushData struct {
	Locator  json.RawMessage `json:"locator"`
	Fraction float64         `json:"fraction"`
	Format   string          `json:"format,omitempty"`
}

func (service *Service) applyProgress(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	if op.Operation == OpDelete {
		err := service.reading.DeleteProgress(ctx, userID, op.EntityID)
		if errors.Is(err, reading.ErrProgressNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
		}
		if err != nil {
			return OperationResult{}, err
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
	}

	var data progressPushData
	if err := decodePushData(op.Data, &data); err != nil {
		return OperationResult{}, err
	}
	// Удалённый прогресс не воскрешаем офлайн-правкой, сделанной до удаления.
	// Новая позиция после «начать заново» имеет метку позже tombstone.
	if deletedAt, deleted, err := service.store.LastDeleteTime(ctx, userID, EntityProgress, op.EntityID); err != nil {
		return OperationResult{}, err
	} else if deleted {
		effectiveAt := service.now().UTC()
		if op.UpdatedAt != nil {
			effectiveAt = reading.ClampFuture(*op.UpdatedAt, effectiveAt)
		}
		if !effectiveAt.After(deletedAt) {
			encoded, marshalErr := json.Marshal(map[string]any{"fileId": op.EntityID, "deleted": true})
			if marshalErr != nil {
				return OperationResult{}, marshalErr
			}
			return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
		}
	}
	if service.files == nil {
		return OperationResult{}, errors.New("file resolver is not configured")
	}
	file, err := service.files.GetMediaFile(ctx, op.EntityID)
	if err != nil {
		if errors.Is(err, catalog.ErrMediaFileNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "media file not found"}, nil
		}
		return OperationResult{}, err
	}
	progress, applied, err := service.reading.PutProgress(ctx, userID, reading.ProgressInput{
		FileID:        file.ID,
		PublicationID: file.PublicationID,
		Format:        file.Format,
		Locator:       data.Locator,
		Fraction:      data.Fraction,
		UpdatedAt:     op.UpdatedAt,
		DeviceID:      deviceID,
		ContentHash:   file.Hash,
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	encoded, err := json.Marshal(progress)
	if err != nil {
		return OperationResult{}, err
	}
	status := StatusApplied
	if !applied {
		status = StatusConflict
	}
	return OperationResult{OperationID: op.OperationID, Status: status, Entity: encoded}, nil
}

type statusPushData struct {
	Status reading.Status `json:"status"`
}

func (service *Service) applyStatus(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	target := reading.StatusNone
	if op.Operation == OpUpsert {
		var data statusPushData
		if err := decodePushData(op.Data, &data); err != nil {
			return OperationResult{}, err
		}
		target = data.Status
	}
	var contentHash string
	if target != reading.StatusNone && service.publications != nil {
		publication, err := service.publications.GetPublication(ctx, op.EntityID)
		if err != nil {
			if errors.Is(err, catalog.ErrPublicationNotFound) {
				return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "publication not found"}, nil
			}
			return OperationResult{}, err
		}
		if publication.File != nil {
			contentHash = publication.File.Hash
		}
	}
	if target != reading.StatusNone && op.UpdatedAt != nil {
		// LWW для статуса: (updatedAt, deviceId); равенство обеих меток —
		// повторная доставка той же операции, ничего не пишем.
		incoming := reading.ClampFuture(*op.UpdatedAt, service.now().UTC())
		existing, err := service.reading.GetStatus(ctx, userID, op.EntityID)
		if err == nil && (existing.UpdatedAt.After(incoming) ||
			(existing.UpdatedAt.Equal(incoming) && existing.DeviceID >= deviceID)) {
			encoded, marshalErr := json.Marshal(existing)
			if marshalErr != nil {
				return OperationResult{}, marshalErr
			}
			return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
		}
		if err != nil && !errors.Is(err, reading.ErrStatusNotFound) {
			return OperationResult{}, err
		}
	}
	record, err := service.reading.PutStatus(ctx, userID, reading.StatusInput{
		PublicationID: op.EntityID,
		Status:        target,
		ContentHash:   contentHash,
		DeviceID:      deviceID,
		UpdatedAt:     op.UpdatedAt,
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

type annotationPushData struct {
	FileID  uuid.UUID              `json:"fileId"`
	Kind    reading.AnnotationKind `json:"kind"`
	Locator json.RawMessage        `json:"locator"`
	Color   string                 `json:"color,omitempty"`
	Excerpt string                 `json:"excerpt,omitempty"`
	Body    string                 `json:"body,omitempty"`
}

func (service *Service) applyAnnotation(ctx context.Context, userID uuid.UUID, op PushOperation, deviceID string) (OperationResult, error) {
	if op.Operation == OpDelete {
		err := service.reading.DeleteAnnotation(ctx, userID, op.EntityID)
		if errors.Is(err, reading.ErrAnnotationNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
		}
		if err != nil {
			return OperationResult{}, err
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusApplied}, nil
	}

	var data annotationPushData
	if err := decodePushData(op.Data, &data); err != nil {
		return OperationResult{}, err
	}
	// Tombstone-гард: если аннотация была удалена на сервере, поздняя по seq
	// правка из офлайн-очереди не должна молча воскрешать её (возврат
	// конфликта заставляет клиент удалить локальную копию).
	if _, deleted, err := service.store.LastDeleteTime(ctx, userID, EntityAnnotation, op.EntityID); err != nil {
		return OperationResult{}, err
	} else if deleted {
		encoded, err := json.Marshal(map[string]any{"id": op.EntityID, "deleted": true})
		if err != nil {
			return OperationResult{}, err
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
	}

	existing, err := service.reading.GetAnnotation(ctx, userID, op.EntityID)
	if err == nil {
		// baseVersion=0 — создание; если запись уже есть, повторная доставка
		// операции создания сходится к существующей без новой версии.
		if op.BaseVersion == 0 {
			return conflictResult(op.OperationID, existing)
		}
		if existing.Version != op.BaseVersion {
			return conflictResult(op.OperationID, existing)
		}
		updated, err := service.reading.UpdateAnnotation(ctx, userID, op.EntityID, reading.AnnotationPatch{
			Color:       &data.Color,
			Body:        &data.Body,
			DeviceID:    deviceID,
			BaseVersion: op.BaseVersion,
			UpdatedAt:   op.UpdatedAt,
		})
		if errors.Is(err, reading.ErrAnnotationVersionConflict) {
			current, getErr := service.reading.GetAnnotation(ctx, userID, op.EntityID)
			if getErr != nil {
				return OperationResult{}, getErr
			}
			return conflictResult(op.OperationID, current)
		}
		if err != nil {
			return rejectOnValidation(err, op.OperationID)
		}
		return appliedEntityResult(op.OperationID, updated)
	}
	if !errors.Is(err, reading.ErrAnnotationNotFound) {
		return OperationResult{}, err
	}
	if op.BaseVersion > 0 {
		// Клиент правил существовавшую версию, но на сервере записи уже нет.
		encoded, err := json.Marshal(map[string]any{"id": op.EntityID, "deleted": true})
		if err != nil {
			return OperationResult{}, err
		}
		return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: encoded}, nil
	}
	if service.files == nil {
		return OperationResult{}, errors.New("file resolver is not configured")
	}
	file, err := service.files.GetMediaFile(ctx, data.FileID)
	if err != nil {
		if errors.Is(err, catalog.ErrMediaFileNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "media file not found"}, nil
		}
		return OperationResult{}, err
	}
	created, err := service.reading.CreateAnnotation(ctx, userID, reading.AnnotationInput{
		ID:            op.EntityID,
		FileID:        file.ID,
		PublicationID: file.PublicationID,
		Kind:          data.Kind,
		Locator:       data.Locator,
		Color:         data.Color,
		Excerpt:       data.Excerpt,
		Body:          data.Body,
		DeviceID:      deviceID,
		ContentHash:   file.Hash,
		UpdatedAt:     op.UpdatedAt,
	})
	if err != nil {
		return rejectOnValidation(err, op.OperationID)
	}
	return appliedEntityResult(op.OperationID, created)
}

func (service *Service) applySettings(ctx context.Context, userID uuid.UUID, op PushOperation) (OperationResult, error) {
	if op.Operation == OpDelete {
		return OperationResult{}, ValidationError("settings delete is not supported")
	}
	if len(op.Data) == 0 {
		return OperationResult{}, ValidationError("settings data is required")
	}
	// LWW по _updatedAt внутри JSON-документа — та же метка, по которой
	// сходится клиентский UserSettingsService (см. web/AGENTS.md).
	now := service.now().UTC()
	decoder := json.NewDecoder(strings.NewReader(string(op.Data)))
	decoder.UseNumber()
	var incoming map[string]any
	if err := decoder.Decode(&incoming); err != nil {
		return OperationResult{}, ValidationError("settings must be a JSON object")
	}
	canonical := append(json.RawMessage(nil), op.Data...)
	if rawTimestamp, ok := incoming["_updatedAt"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, rawTimestamp); err == nil {
			clamped := reading.ClampFuture(parsed, now)
			if !clamped.Equal(parsed) {
				incoming["_updatedAt"] = clamped.Format(time.RFC3339Nano)
				encoded, marshalErr := json.Marshal(incoming)
				if marshalErr != nil {
					return OperationResult{}, marshalErr
				}
				canonical = encoded
			}
		}
	}
	current, err := service.users.GetSettings(ctx, userID)
	if err != nil {
		if errors.Is(err, users.ErrUserNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: "settings are not available for this account"}, nil
		}
		return OperationResult{}, err
	}
	if len(current) > 0 {
		var stored map[string]any
		if err := json.Unmarshal(current, &stored); err == nil {
			// Равная метка — повторная доставка того же документа.
			if compareSettingsTimestamp(settingsTimestamp(stored), settingsTimestamp(incoming)) >= 0 {
				return OperationResult{OperationID: op.OperationID, Status: StatusConflict, Entity: current}, nil
			}
		}
	}
	if err := service.users.PutSettings(ctx, userID, canonical); err != nil {
		var validationErr users.ValidationError
		if errors.As(err, &validationErr) || errors.Is(err, users.ErrUserNotFound) {
			return OperationResult{OperationID: op.OperationID, Status: StatusRejected, Error: err.Error()}, nil
		}
		return OperationResult{}, err
	}
	return OperationResult{OperationID: op.OperationID, Status: StatusApplied, Entity: canonical}, nil
}

func settingsTimestamp(document map[string]any) string {
	value, _ := document["_updatedAt"].(string)
	return value
}

// compareSettingsTimestamp сравнивает ISO-метки времени: сначала как
// RFC3339Nano (разные часовые пояса), при нестандартном формате — строково.
func compareSettingsTimestamp(left, right string) int {
	if leftTime, leftErr := time.Parse(time.RFC3339Nano, left); leftErr == nil {
		if rightTime, rightErr := time.Parse(time.RFC3339Nano, right); rightErr == nil {
			return leftTime.Compare(rightTime)
		}
	}
	return strings.Compare(left, right)
}

func decodePushData(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return ValidationError("operation data is required")
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return ValidationError("operation data must be a valid JSON object")
	}
	return nil
}

func rejectOnValidation(err error, operationID string) (OperationResult, error) {
	var readingValidation reading.ValidationError
	var userValidation users.ValidationError
	switch {
	case errors.As(err, &readingValidation):
		return OperationResult{OperationID: operationID, Status: StatusRejected, Error: readingValidation.Error()}, nil
	case errors.As(err, &userValidation), errors.Is(err, users.ErrUserNotFound):
		return OperationResult{OperationID: operationID, Status: StatusRejected, Error: err.Error()}, nil
	case errors.Is(err, reading.ErrAnnotationNotFound), errors.Is(err, reading.ErrProgressNotFound):
		return OperationResult{OperationID: operationID, Status: StatusRejected, Error: err.Error()}, nil
	default:
		return OperationResult{}, err
	}
}

func conflictResult(operationID string, entity any) (OperationResult, error) {
	encoded, err := json.Marshal(entity)
	if err != nil {
		return OperationResult{}, err
	}
	return OperationResult{OperationID: operationID, Status: StatusConflict, Entity: encoded}, nil
}

func appliedEntityResult(operationID string, entity any) (OperationResult, error) {
	encoded, err := json.Marshal(entity)
	if err != nil {
		return OperationResult{}, err
	}
	return OperationResult{OperationID: operationID, Status: StatusApplied, Entity: encoded}, nil
}
