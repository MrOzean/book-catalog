package reading

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
)

// AnnotationKind — вид аннотации чтения.
type AnnotationKind string

// Допустимые виды аннотаций: закладка (позиция без текста), выделение
// (цветной диапазон снимка текста) и заметка (комментарий с якорем).
const (
	AnnotationBookmark  AnnotationKind = "bookmark"
	AnnotationHighlight AnnotationKind = "highlight"
	AnnotationNote      AnnotationKind = "note"
)

// valid сообщает, входит ли значение в допустимый набор API.
func (kind AnnotationKind) valid() bool {
	return kind == AnnotationBookmark || kind == AnnotationHighlight || kind == AnnotationNote
}

// Лимиты полей аннотаций. Excerpt — снимок выделенного фрагмента для списков;
// body заметки совпадает по лимиту с аннотацией публикации (4000 символов).
const (
	MaxExcerptSize        = 500
	MaxAnnotationBodySize = 4000
	maxAnnotationColor    = 16
)

// annotationColorPattern — цвет выделения: hex (#rgb…#rrggbbaa). Строка
// попадает в SVG-атрибут отрисовки, поэтому формат ограничен жёстко.
var annotationColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// ErrAnnotationNotFound — аннотация не существует (или принадлежит другому
// пользователю — изоляция не раскрывает факт существования).
var ErrAnnotationNotFound = errors.New("reading annotation not found")

// ErrAnnotationVersionConflict — baseVersion push-правки не совпадает с
// текущей версией на сервере (строка не изменена).
var ErrAnnotationVersionConflict = errors.New("reading annotation version conflict")

// Annotation — закладка/выделение/заметка пользователя в файле книги.
// Локатор форматно-специфичен (CFI), поэтому аннотации живут на уровне
// файла, а не публикации.
type Annotation struct {
	ID            uuid.UUID       `json:"id"`
	FileID        uuid.UUID       `json:"fileId"`
	PublicationID uuid.UUID       `json:"publicationId"`
	Kind          AnnotationKind  `json:"kind"`
	Locator       json.RawMessage `json:"locator" swaggertype:"object"`
	// Color — hex-цвет выделения; пусто — цвет по умолчанию.
	Color string `json:"color,omitempty"`
	// Excerpt — снимок выделенного текста (для закладки — подпись места).
	Excerpt string `json:"excerpt,omitempty"`
	// Body — текст заметки (обязателен для kind=note).
	Body        string    `json:"body,omitempty"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	HLC         string    `json:"hlc,omitempty"`
	DeviceID    string    `json:"deviceId,omitempty"`
	ContentHash string    `json:"-"`
	// JournalAt — серверное время для created_at журнала (не JSON).
	JournalAt time.Time `json:"-"`
}

// AnnotationInput — вход создания аннотации. PublicationID/ContentHash
// заполняет HTTP-слой резолвом fileId через каталог. ID опционален:
// обычный REST создаёт с серверным UUIDv7, а sync push передаёт UUID
// из локального outbox клиента. UpdatedAt — клиентское время правки.
type AnnotationInput struct {
	ID            uuid.UUID
	FileID        uuid.UUID
	PublicationID uuid.UUID
	Kind          AnnotationKind
	Locator       json.RawMessage
	Color         string
	Excerpt       string
	Body          string
	DeviceID      string
	ContentHash   string
	UpdatedAt     *time.Time
	HLC           string
}

// AnnotationPatch — правка аннотации: nil-поле не меняется. Меняются только
// color и body (заметку можно переписать, выделению — сменить цвет; непустой
// body у выделения превращает его в заметку); локатор неизменен: перенос
// якоря — это новая аннотация. BaseVersion > 0 включает проверку версии
// (иначе ErrAnnotationVersionConflict); UpdatedAt — клиентское время.
type AnnotationPatch struct {
	Color       *string
	Body        *string
	DeviceID    string
	BaseVersion int64
	UpdatedAt   *time.Time
	HLC         string
	// JournalAt — серверное время created_at журнала (не JSON).
	JournalAt time.Time
}

// AnnotationPage — страница списка аннотаций файла.
type AnnotationPage struct {
	Items      []Annotation `json:"items"`
	Page       int          `json:"page,omitempty"`
	PageSize   int          `json:"pageSize"`
	HasMore    bool         `json:"hasMore"`
	NextCursor string       `json:"nextCursor,omitempty"`
	Total      int          `json:"total,omitempty"`
}

// AnnotationStore — персистентность аннотаций чтения (часть users.sqlite).
type AnnotationStore interface {
	// GetAnnotation возвращает аннотацию пользователя;
	// ErrAnnotationNotFound при отсутствии.
	GetAnnotation(ctx context.Context, userID, annotationID uuid.UUID) (Annotation, error)
	// CreateAnnotation вставляет аннотацию (UUIDv7 и version=1, либо
	// переданный annotation.ID для sync push).
	CreateAnnotation(ctx context.Context, userID uuid.UUID, annotation Annotation) (Annotation, error)
	// UpdateAnnotation применяет patch к аннотации пользователя
	// (version++, updated_at=now); ErrAnnotationNotFound при отсутствии,
	// ErrAnnotationVersionConflict при несовпадении patch.BaseVersion.
	UpdateAnnotation(ctx context.Context, userID, annotationID uuid.UUID, patch AnnotationPatch, now time.Time) (Annotation, error)
	// DeleteAnnotation удаляет аннотацию пользователя;
	// ErrAnnotationNotFound при отсутствии. now — серверное время tombstone.
	DeleteAnnotation(ctx context.Context, userID, annotationID uuid.UUID, now time.Time) error
	// ListAnnotations возвращает аннотации файла в порядке создания.
	ListAnnotations(ctx context.Context, userID, fileID uuid.UUID, page PageRequest) (AnnotationPage, error)
}

// CreateAnnotation валидирует и сохраняет новую аннотацию.
func (service *Service) CreateAnnotation(ctx context.Context, userID uuid.UUID, input AnnotationInput) (Annotation, error) {
	if input.FileID == uuid.Nil {
		return Annotation{}, ValidationError("fileId is required")
	}
	if input.PublicationID == uuid.Nil {
		return Annotation{}, ValidationError("publicationId is required")
	}
	input.Kind = AnnotationKind(strings.ToLower(strings.TrimSpace(string(input.Kind))))
	if !input.Kind.valid() {
		return Annotation{}, ValidationError("kind must be \"bookmark\", \"highlight\" or \"note\"")
	}
	locator, err := validateLocator(input.Locator)
	if err != nil {
		return Annotation{}, err
	}
	color, err := validateAnnotationColor(input.Color)
	if err != nil {
		return Annotation{}, err
	}
	excerpt, err := validateAnnotationText("excerpt", input.Excerpt, MaxExcerptSize)
	if err != nil {
		return Annotation{}, err
	}
	body, err := validateAnnotationText("body", input.Body, MaxAnnotationBodySize)
	if err != nil {
		return Annotation{}, err
	}
	if err := validateAnnotationKindFields(input.Kind, color, body); err != nil {
		return Annotation{}, err
	}
	deviceID, err := validateDeviceID(input.DeviceID)
	if err != nil {
		return Annotation{}, err
	}

	serverNow := service.now().UTC()
	timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, serverNow, deviceID, serverNow, MaxClockSkew)
	logicalAt := time.Unix(0, timestamp.Physical).UTC()
	return service.annotations.CreateAnnotation(ctx, userID, Annotation{
		ID:            input.ID,
		FileID:        input.FileID,
		PublicationID: input.PublicationID,
		Kind:          input.Kind,
		Locator:       locator,
		Color:         color,
		Excerpt:       excerpt,
		Body:          body,
		CreatedAt:     logicalAt,
		UpdatedAt:     logicalAt,
		HLC:           timestamp.String(),
		DeviceID:      deviceID,
		ContentHash:   input.ContentHash,
		JournalAt:     serverNow,
	})
}

// GetAnnotation возвращает аннотацию текущего пользователя.
func (service *Service) GetAnnotation(ctx context.Context, userID, annotationID uuid.UUID) (Annotation, error) {
	if annotationID == uuid.Nil {
		return Annotation{}, ValidationError("annotationId is required")
	}
	return service.annotations.GetAnnotation(ctx, userID, annotationID)
}

// UpdateAnnotation правит color/body аннотации пользователя.
func (service *Service) UpdateAnnotation(ctx context.Context, userID, annotationID uuid.UUID, patch AnnotationPatch) (Annotation, error) {
	if annotationID == uuid.Nil {
		return Annotation{}, ValidationError("annotationId is required")
	}
	if patch.Color == nil && patch.Body == nil {
		return Annotation{}, ValidationError("nothing to update: color or body is required")
	}
	if patch.Color != nil {
		color, err := validateAnnotationColor(*patch.Color)
		if err != nil {
			return Annotation{}, err
		}
		patch.Color = &color
	}
	if patch.Body != nil {
		body, err := validateAnnotationText("body", *patch.Body, MaxAnnotationBodySize)
		if err != nil {
			return Annotation{}, err
		}
		patch.Body = &body
	}
	deviceID, err := validateDeviceID(patch.DeviceID)
	if err != nil {
		return Annotation{}, err
	}
	patch.DeviceID = deviceID
	serverNow := service.now().UTC()
	timestamp := hlc.NormalizeClient(patch.HLC, patch.UpdatedAt, serverNow, deviceID, serverNow, MaxClockSkew)
	logicalAt := time.Unix(0, timestamp.Physical).UTC()
	patch.UpdatedAt = &logicalAt
	patch.HLC = timestamp.String()
	patch.JournalAt = serverNow
	return service.annotations.UpdateAnnotation(ctx, userID, annotationID, patch, logicalAt)
}

// DeleteAnnotation удаляет аннотацию пользователя.
func (service *Service) DeleteAnnotation(ctx context.Context, userID, annotationID uuid.UUID) error {
	if annotationID == uuid.Nil {
		return ValidationError("annotationId is required")
	}
	return service.annotations.DeleteAnnotation(ctx, userID, annotationID, service.now().UTC())
}

// ListAnnotations возвращает аннотации файла в порядке создания.
func (service *Service) ListAnnotations(ctx context.Context, userID, fileID uuid.UUID, page PageRequest) (AnnotationPage, error) {
	if fileID == uuid.Nil {
		return AnnotationPage{}, ValidationError("fileId is required")
	}
	if err := validatePageRequest(&page); err != nil {
		return AnnotationPage{}, err
	}
	return service.annotations.ListAnnotations(ctx, userID, fileID, page)
}

// validateAnnotationColor проверяет hex-цвет выделения; пусто — допустимо
// (цвет по умолчанию).
func validateAnnotationColor(color string) (string, error) {
	color = strings.TrimSpace(color)
	if color == "" {
		return "", nil
	}
	if len(color) > maxAnnotationColor || !annotationColorPattern.MatchString(color) {
		return "", ValidationError("color must be a hex color like #ffcc00")
	}
	return strings.ToLower(color), nil
}

// validateAnnotationText ограничивает длину текстового поля аннотации
// (лимит в символах, не в байтах — текст пользовательский).
func validateAnnotationText(field, value string, maxRunes int) (string, error) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > maxRunes {
		return "", ValidationError(fmt.Sprintf("%s must be at most %d characters", field, maxRunes))
	}
	return value, nil
}

// validateAnnotationKindFields проверяет согласованность полей с видом:
// у закладки нет цвета и текста заметки, у заметки обязателен текст.
func validateAnnotationKindFields(kind AnnotationKind, color, body string) error {
	switch kind {
	case AnnotationBookmark:
		if color != "" || body != "" {
			return ValidationError("bookmark must not have color or body")
		}
	case AnnotationHighlight:
		if body != "" {
			return ValidationError("highlight must not have body; use kind \"note\"")
		}
	case AnnotationNote:
		if body == "" {
			return ValidationError("note body is required")
		}
	}
	return nil
}
