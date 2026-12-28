// Package reading — личные данные чтения (M2): серверный прогресс по
// ReaderLocator, статусы чтения, история сессий и проекция «прочитано»
// для фильтра поиска hideRead. Данные живут в users.sqlite и переживают
// перестроение каталога: якорь — стабильные publication_id/file_id,
// второй слой идентичности — content_hash (перепривязка осиротевших строк
// фоновым reconciler'ом).
//
// Конфликты позиций решаются LWW по updated_at с tie-break по device_id;
// max(fraction) намеренно не используется — пользователь может намеренно
// вернуться назад по книге (ARCHITECTURE §19.6).
package reading

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
)

// ReadDoneFraction — порог fraction, при достижении которого публикация
// считается прочитанной даже без явного статуса 'done'. Внимание: порог
// участвует в материализованной проекции read_marks и в декорации
// поисковых документов — его смена требует пересчёта read_marks и полного
// reindex поискового индекса.
const ReadDoneFraction = 0.98

// MaxLocatorSize — лимит JSON-документа локатора. CFI-позиции короткие;
// лимит защищает базу от мусорных payload'ов.
const MaxLocatorSize = 4096

// MaxClockSkew — допустимое опережение клиентских часов относительно
// серверного времени. Метки «из будущего» обрезаются до серверного now:
// иначе устройство с уехавшими часами всегда выигрывает LWW.
const MaxClockSkew = 5 * time.Minute

// ClampFuture ограничивает клиентскую метку времени сверху: now+MaxClockSkew.
func ClampFuture(t, now time.Time) time.Time {
	t = t.UTC()
	now = now.UTC()
	if t.After(now.Add(MaxClockSkew)) {
		return now
	}
	return t
}

// maxDeviceIDLength — лимит идентификатора устройства (генерируется
// клиентом, uuid-подобная строка).
const maxDeviceIDLength = 128

// Status — статус чтения публикации. StatusNone строкой в базе не хранится:
// «нет статуса» — это отсутствие записи.
type Status string

// Допустимые значения статуса чтения.
const (
	StatusNone    Status = "none"
	StatusWant    Status = "want"
	StatusReading Status = "reading"
	StatusDone    Status = "done"
)

// stored сообщает, хранится ли статус строкой в базе (none = удаление).
func (status Status) stored() bool {
	return status == StatusWant || status == StatusReading || status == StatusDone
}

// valid сообщает, входит ли значение в допустимый набор API.
func (status Status) valid() bool {
	return status.stored() || status == StatusNone
}

// ValidationError — некорректный ввод клиента (локатор, fraction, статус),
// мапится в HTTP 400.
type ValidationError string

// Error возвращает текст ошибки валидации.
func (err ValidationError) Error() string { return string(err) }

// ErrProgressNotFound — позиция чтения для файла не сохранялась.
var ErrProgressNotFound = errors.New("reading progress not found")

// ErrStatusNotFound — статус чтения для публикации не задан.
var ErrStatusNotFound = errors.New("reading status not found")

// Progress — серверная позиция чтения файла.
type Progress struct {
	FileID        uuid.UUID       `json:"fileId"`
	PublicationID uuid.UUID       `json:"publicationId"`
	Format        string          `json:"format,omitempty"`
	Locator       json.RawMessage `json:"locator" swaggertype:"object"`
	Fraction      float64         `json:"fraction"`
	// Version инкрементируется каждой принятой записью — base version
	// для cursor-sync M3.
	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	// HLC — гибридная метка LWW (physical:logical:deviceId); updatedAt
	// остаётся для отображения и обратной совместимости.
	HLC      string `json:"hlc,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	// ContentHash — xxh64 содержимого файла на момент записи (пусто, если
	// хэш ещё не вычислен). Служебное поле для reconciler'а, в JSON не
	// отдаётся.
	ContentHash string `json:"-"`
}

// StatusRecord — статус чтения публикации пользователем.
type StatusRecord struct {
	PublicationID uuid.UUID `json:"publicationId"`
	Status        Status    `json:"status"`
	UpdatedAt     time.Time `json:"updatedAt"`
	HLC           string    `json:"hlc,omitempty"`
	DeviceID      string    `json:"deviceId,omitempty"`
	// ServerTime — серверное время записи (не отдаётся в JSON), для
	// created_at журнала синхронизации; не влияет на LWW.
	ServerTime time.Time `json:"-"`
	// ContentHash — хэш «главного» файла публикации (см. Progress.ContentHash).
	ContentHash string `json:"-"`
}

// Event — сессия чтения в истории: коалесцированная серия записей прогресса
// одного устройства по одному файлу.
type Event struct {
	ID            uuid.UUID `json:"id"`
	FileID        uuid.UUID `json:"fileId"`
	PublicationID uuid.UUID `json:"publicationId"`
	StartedAt     time.Time `json:"startedAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	StartFraction float64   `json:"startFraction"`
	EndFraction   float64   `json:"endFraction"`
	DeviceID      string    `json:"deviceId,omitempty"`
}

// ReadMark — материализованная отметка «прочитано» (проекция read_marks).
type ReadMark struct {
	PublicationID uuid.UUID
	ContentHash   string
	MarkedAt      time.Time
	DeviceID      string
}

// ProgressInput — вход записи прогресса. PublicationID/Format/ContentHash
// заполняет HTTP-слой резолвом fileId через каталог — клиенту не доверяем.
type ProgressInput struct {
	FileID        uuid.UUID
	PublicationID uuid.UUID
	Format        string
	Locator       json.RawMessage
	Fraction      float64
	// UpdatedAt опционален: клиент с честными часами передаёт время своей
	// правки для LWW; без него берётся серверное «сейчас».
	UpdatedAt *time.Time
	HLC       string
	DeviceID  string
	// ContentHash — хэш содержимого файла из каталога (может быть пустым,
	// если хэш ещё не вычислен фоновой задачей).
	ContentHash string
}

// StatusInput — вход записи статуса. Status StatusNone удаляет запись.
// UpdatedAt опционален (используется sync push для сохранения времени
// правки клиента; без него берётся серверное время).
type StatusInput struct {
	PublicationID uuid.UUID
	Status        Status
	ContentHash   string
	DeviceID      string
	UpdatedAt     *time.Time
	HLC           string
}

// DeleteProgressInput — управляемое LWW-удаление прогресса из sync push.
type DeleteProgressInput struct {
	FileID    uuid.UUID
	DeviceID  string
	UpdatedAt *time.Time
	HLC       string
}

// DeleteProgressResult — результат LWW-удаления прогресса.
type DeleteProgressResult struct {
	// Progress — актуальная серверная позиция (при откате stale-удаления)
	// либо удалённая позиция; Used=false значит, что применять нечего (404).
	Progress    Progress
	Applied     bool
	Existed     bool
	MarkChanged bool
}

// SaveProgressResult — итог LWW-upsert прогресса.
type SaveProgressResult struct {
	// Progress — эффективная сохранённая позиция (при отклонении stale-записи
	// — прежняя): клиент по ней сходится с сервером.
	Progress Progress
	// Applied — запись принята (false — отклонена LWW как устаревшая).
	Applied bool
	// MarkChanged — проекция read_marks изменилась (нужна переиндексация
	// поискового документа).
	MarkChanged bool
}

// MarkChange — итог записи статуса/удаления прогресса для нотификации
// поискового индекса.
type MarkChange struct {
	MarkChanged   bool
	PublicationID uuid.UUID
}

// PageRequest — параметры выборки списков: page-режим (Page/PageSize, с
// total) XOR cursor-режим (keyset, без total). Cursor и Page>0 одновременно
// запрещены.
type PageRequest struct {
	Page     int
	PageSize int
	Cursor   string
	// FilterIDs — внутреннее ограничение выборки списком ID публикаций
	// (заполняется HTTP-слоем для поиска по полке; из query-параметров напрямую
	// не разбирается). nil — без ограничения, пустой не-nil срез — пустой результат.
	FilterIDs []uuid.UUID
}

// ProgressPage — страница «Продолжить чтение»: последняя позиция каждой
// публикации пользователя.
type ProgressPage struct {
	Items      []Progress `json:"items"`
	Page       int        `json:"page,omitempty"`
	PageSize   int        `json:"pageSize"`
	HasMore    bool       `json:"hasMore"`
	NextCursor string     `json:"nextCursor,omitempty"`
	// Total — число публикаций с прогрессом; заполняется только в page-режиме.
	Total int `json:"total,omitempty"`
}

// StatusPage — страница полки по статусу чтения.
type StatusPage struct {
	Items      []StatusRecord `json:"items"`
	Page       int            `json:"page,omitempty"`
	PageSize   int            `json:"pageSize"`
	HasMore    bool           `json:"hasMore"`
	NextCursor string         `json:"nextCursor,omitempty"`
	Total      int            `json:"total,omitempty"`
}

// EventPage — страница истории чтения (сессий).
type EventPage struct {
	Items      []Event `json:"items"`
	Page       int     `json:"page,omitempty"`
	PageSize   int     `json:"pageSize"`
	HasMore    bool    `json:"hasMore"`
	NextCursor string  `json:"nextCursor,omitempty"`
	Total      int     `json:"total,omitempty"`
}

// ReadChangeNotifier уведомляет поисковый индекс об изменении проекции
// «прочитано» публикации (реализация — search.Service; nil-допустимо).
type ReadChangeNotifier interface {
	ReadUsersChanged(ctx context.Context, publicationID uuid.UUID)
}

// Store — персистентность личных данных чтения в users.sqlite.
// Мульти-табличные записи (прогресс + событие + read_marks) выполняются
// одной транзакцией внутри реализации.
type Store interface {
	// SaveProgress выполняет LWW-upsert позиции вместе с коалесценцией
	// события истории и пересчётом read_marks. now — серверное время
	// (используется для updatedAt без клиентского и для сессионного окна).
	SaveProgress(ctx context.Context, userID uuid.UUID, progress Progress, sessionGap time.Duration, now time.Time) (SaveProgressResult, error)
	// GetProgress возвращает позицию файла; ErrProgressNotFound при отсутствии.
	GetProgress(ctx context.Context, userID, fileID uuid.UUID) (Progress, error)
	// ListProgressByPublication возвращает все позиции публикации
	// (разные форматы/файлы), свежие первыми.
	ListProgressByPublication(ctx context.Context, userID, publicationID uuid.UUID) ([]Progress, error)
	// DeleteProgress удаляет позицию файла с пересчётом read_marks;
	// ErrProgressNotFound при отсутствии.
	DeleteProgress(ctx context.Context, userID, fileID uuid.UUID) (MarkChange, error)
	// DeleteProgressAt удаляет позицию по правилам LWW HLC: stale-удаление
	// не применяется и возвращает актуальную позицию. Tombstone пишется с
	// серверным created_at и HLC удаления.
	DeleteProgressAt(ctx context.Context, userID uuid.UUID, input DeleteProgressInput, deleteHLC hlc.Timestamp, now time.Time) (DeleteProgressResult, error)
	// ListContinue возвращает последнюю позицию каждой публикации
	// (группировка по publication_id), свежие первыми.
	ListContinue(ctx context.Context, userID uuid.UUID, page PageRequest) (ProgressPage, error)
	// LastProgressByPublications возвращает последнюю позицию пользователя
	// в каждой из публикаций (обогащение полок прогрессом).
	LastProgressByPublications(ctx context.Context, userID uuid.UUID, publicationIDs []uuid.UUID) (map[uuid.UUID]Progress, error)

	// SetStatus записывает статус (upsert) либо удаляет его (StatusNone)
	// с пересчётом read_marks.
	SetStatus(ctx context.Context, userID uuid.UUID, record StatusRecord) (MarkChange, error)
	// GetStatus возвращает статус публикации; ErrStatusNotFound при отсутствии.
	GetStatus(ctx context.Context, userID, publicationID uuid.UUID) (StatusRecord, error)
	// ListStatuses возвращает полку публикаций по статусу, свежие первыми.
	ListStatuses(ctx context.Context, userID uuid.UUID, status Status, page PageRequest) (StatusPage, error)

	// ListEvents возвращает историю сессий чтения, свежие первыми.
	ListEvents(ctx context.Context, userID uuid.UUID, page PageRequest) (EventPage, error)

	// ReadSet возвращает множество прочитанных публикаций пользователя
	// (проекция read_marks) для фильтра hideRead в SQLite-путях поиска.
	ReadSet(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error)
	// ReadUsersByPublications возвращает пользователей, прочитавших каждую
	// из публикаций, — декорация поисковых документов при индексации.
	ReadUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error)
	// ReadStatusSets возвращает множества публикаций пользователя по
	// эффективному статусу чтения (want, reading, done) для pushdown-фильтра
	// readingStatus в SQLite-путях поиска. notStarted — дополнение объединения.
	ReadStatusSets(ctx context.Context, userID uuid.UUID) (want, reading, done map[uuid.UUID]struct{}, err error)
	// ReadStatusUsersByPublications возвращает пользователей по эффективным
	// статусам для декорации поисковых документов при индексации.
	ReadStatusUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID]StatusUsers, error)
}

// StatusUsers — пользователи публикации по эффективным статусам чтения
// (декодируются в keyword-поля wantUsers/readingUsers/readUsers индекса).
type StatusUsers struct {
	Want    []uuid.UUID
	Reading []uuid.UUID
	Done    []uuid.UUID
}

// Service — доменная логика личных данных чтения: валидация входа,
// серверное время, нотификация поискового индекса об изменениях read_marks.
type Service struct {
	store            Store
	shelves          shelfStore
	seriesStatuses   seriesStatusStore
	kosync           kosyncProgressStore
	annotations      AnnotationStore
	notifier         ReadChangeNotifier
	progressListener func(ctx context.Context, userID uuid.UUID, progress Progress)
	sessionGap       time.Duration
	now              func() time.Time
}

// NewService создаёт сервис чтения. notifier может быть nil (тесты,
// сборки без поискового индекса). sessionGap <= 0 заменяется дефолтом.
func NewService(store Store, annotations AnnotationStore, notifier ReadChangeNotifier, sessionGap time.Duration) *Service {
	if sessionGap <= 0 {
		sessionGap = DefaultSessionGap
	}
	shelves, _ := store.(shelfStore)
	ss, _ := store.(seriesStatusStore)
	ks, _ := store.(kosyncProgressStore)
	return &Service{
		store:          store,
		shelves:        shelves,
		seriesStatuses: ss,
		kosync:         ks,
		annotations:    annotations,
		notifier:       notifier,
		sessionGap:     sessionGap,
		now:            time.Now,
	}
}

// DefaultSessionGap — окно коалесценции записей прогресса в одну сессию
// истории по умолчанию (переопределяется BOOKCATALOG_READING_SESSION_GAP).
const DefaultSessionGap = 30 * time.Minute

// PutProgress сохраняет позицию чтения: LWW-upsert + событие истории +
// автостатус (none/want → reading, fraction ≥ ReadDoneFraction → done;
// явный done не понижается) + пересчёт read_marks. Возвращает эффективную
// позицию и признак принятия записи (false — отклонена LWW как устаревшая;
// позиция в ответе — актуальная серверная, клиент сходится по ней).
func (service *Service) PutProgress(ctx context.Context, userID uuid.UUID, input ProgressInput) (Progress, bool, error) {
	if input.FileID == uuid.Nil {
		return Progress{}, false, ValidationError("fileId is required")
	}
	if input.PublicationID == uuid.Nil {
		return Progress{}, false, ValidationError("publicationId is required")
	}
	locator, err := validateLocator(input.Locator)
	if err != nil {
		return Progress{}, false, err
	}
	if input.Fraction < 0 || input.Fraction > 1 {
		return Progress{}, false, ValidationError("fraction must be between 0 and 1")
	}
	deviceID, err := validateDeviceID(input.DeviceID)
	if err != nil {
		return Progress{}, false, err
	}

	now := service.now().UTC()
	timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, now, deviceID, now, MaxClockSkew)
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	result, err := service.store.SaveProgress(ctx, userID, Progress{
		FileID:        input.FileID,
		PublicationID: input.PublicationID,
		Format:        strings.ToLower(strings.TrimSpace(input.Format)),
		Locator:       locator,
		Fraction:      input.Fraction,
		UpdatedAt:     updatedAt,
		HLC:           timestamp.String(),
		DeviceID:      deviceID,
		ContentHash:   input.ContentHash,
	}, service.sessionGap, now)
	if err != nil {
		return Progress{}, false, err
	}
	// Принятая запись прогресса меняет и эффективный статус (reading/done),
	// поэтому поисковый документ обновляется даже без изменения read_marks.
	if result.Applied {
		service.notifyReadChange(ctx, input.PublicationID)
		if service.progressListener != nil {
			service.progressListener(ctx, userID, result.Progress)
		}
	}
	return result.Progress, result.Applied, nil
}

// GetProgress возвращает позицию файла текущего пользователя.
func (service *Service) GetProgress(ctx context.Context, userID, fileID uuid.UUID) (Progress, error) {
	if fileID == uuid.Nil {
		return Progress{}, ValidationError("fileId is required")
	}
	return service.store.GetProgress(ctx, userID, fileID)
}

// ListProgressByPublication возвращает все позиции публикации пользователя.
func (service *Service) ListProgressByPublication(ctx context.Context, userID, publicationID uuid.UUID) ([]Progress, error) {
	if publicationID == uuid.Nil {
		return nil, ValidationError("publicationId is required")
	}
	return service.store.ListProgressByPublication(ctx, userID, publicationID)
}

// DeleteProgress сбрасывает позицию файла («начать заново»).
func (service *Service) DeleteProgress(ctx context.Context, userID, fileID uuid.UUID) error {
	if fileID == uuid.Nil {
		return ValidationError("fileId is required")
	}
	change, err := service.store.DeleteProgress(ctx, userID, fileID)
	if err != nil {
		return err
	}
	service.notifyReadChange(ctx, change.PublicationID)
	return nil
}

// DeleteProgressSync применяет удаление прогресса из sync push по HLC LWW:
// удаление с меткой старше сохранённой позиции отклоняется.
func (service *Service) DeleteProgressSync(
	ctx context.Context,
	userID uuid.UUID,
	input DeleteProgressInput,
) (DeleteProgressResult, error) {
	if input.FileID == uuid.Nil {
		return DeleteProgressResult{}, ValidationError("fileId is required")
	}
	deviceID, err := validateDeviceID(input.DeviceID)
	if err != nil {
		return DeleteProgressResult{}, err
	}
	now := service.now().UTC()
	timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, now, deviceID, now, MaxClockSkew)
	result, err := service.store.DeleteProgressAt(ctx, userID, DeleteProgressInput{
		FileID:   input.FileID,
		DeviceID: deviceID,
	}, timestamp, now)
	if err != nil {
		return DeleteProgressResult{}, err
	}
	if result.Applied && result.Existed {
		service.notifyReadChange(ctx, result.Progress.PublicationID)
	}
	return result, nil
}

// ListContinue возвращает «Продолжить чтение»: последние позиции
// по публикациям.
func (service *Service) ListContinue(ctx context.Context, userID uuid.UUID, page PageRequest) (ProgressPage, error) {
	if err := validatePageRequest(&page); err != nil {
		return ProgressPage{}, err
	}
	return service.store.ListContinue(ctx, userID, page)
}

// LastProgressByPublications возвращает последние позиции пользователя
// в перечисленных публикациях (обогащение полок; пустой вход — пустая map).
func (service *Service) LastProgressByPublications(ctx context.Context, userID uuid.UUID, publicationIDs []uuid.UUID) (map[uuid.UUID]Progress, error) {
	if len(publicationIDs) == 0 {
		return map[uuid.UUID]Progress{}, nil
	}
	return service.store.LastProgressByPublications(ctx, userID, publicationIDs)
}

// PutStatus записывает статус чтения публикации; StatusNone удаляет его.
func (service *Service) PutStatus(ctx context.Context, userID uuid.UUID, input StatusInput) (StatusRecord, error) {
	if input.PublicationID == uuid.Nil {
		return StatusRecord{}, ValidationError("publicationId is required")
	}
	input.Status = Status(strings.ToLower(strings.TrimSpace(string(input.Status))))
	if !input.Status.valid() {
		return StatusRecord{}, ValidationError("status must be \"want\", \"reading\", \"done\" or \"none\"")
	}
	deviceID, err := validateDeviceID(input.DeviceID)
	if err != nil {
		return StatusRecord{}, err
	}

	now := service.now().UTC()
	timestamp := hlc.NormalizeClient(input.HLC, input.UpdatedAt, now, deviceID, now, MaxClockSkew)
	existing, err := service.store.GetStatus(ctx, userID, input.PublicationID)
	if err == nil {
		existingHLC := existing.HLC
		if existingHLC == "" {
			existingHLC = hlc.FromTime(existing.UpdatedAt, existing.DeviceID).String()
		}
		if existingTimestamp, parseErr := hlc.Parse(existingHLC); parseErr == nil && !timestamp.After(existingTimestamp) {
			return existing, nil
		}
	} else if !errors.Is(err, ErrStatusNotFound) {
		return StatusRecord{}, err
	}
	updatedAt := time.Unix(0, timestamp.Physical).UTC()
	record := StatusRecord{
		PublicationID: input.PublicationID,
		Status:        input.Status,
		UpdatedAt:     updatedAt,
		HLC:           timestamp.String(),
		DeviceID:      deviceID,
		ContentHash:   input.ContentHash,
		ServerTime:    now,
	}
	if _, err := service.store.SetStatus(ctx, userID, record); err != nil {
		return StatusRecord{}, err
	}
	service.notifyReadChange(ctx, input.PublicationID)
	if input.Status == StatusNone {
		// Ответ согласован по форме с записанными статусами; времени у
		// удалённого статуса нет.
		return StatusRecord{PublicationID: input.PublicationID, Status: StatusNone}, nil
	}
	return record, nil
}

// GetStatus возвращает статус публикации для пользователя.
func (service *Service) GetStatus(ctx context.Context, userID, publicationID uuid.UUID) (StatusRecord, error) {
	if publicationID == uuid.Nil {
		return StatusRecord{}, ValidationError("publicationId is required")
	}
	return service.store.GetStatus(ctx, userID, publicationID)
}

// ListStatuses возвращает полку публикаций по статусу.
func (service *Service) ListStatuses(ctx context.Context, userID uuid.UUID, status Status, page PageRequest) (StatusPage, error) {
	status = Status(strings.ToLower(strings.TrimSpace(string(status))))
	if !status.stored() {
		return StatusPage{}, ValidationError("status must be \"want\", \"reading\" or \"done\"")
	}
	if err := validatePageRequest(&page); err != nil {
		return StatusPage{}, err
	}
	return service.store.ListStatuses(ctx, userID, status, page)
}

// ListEvents возвращает историю сессий чтения пользователя.
func (service *Service) ListEvents(ctx context.Context, userID uuid.UUID, page PageRequest) (EventPage, error) {
	if err := validatePageRequest(&page); err != nil {
		return EventPage{}, err
	}
	return service.store.ListEvents(ctx, userID, page)
}

// ReadSet возвращает множество прочитанных публикаций пользователя.
func (service *Service) ReadSet(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error) {
	return service.store.ReadSet(ctx, userID)
}

// ReadUsersByPublications возвращает читателей публикаций для декорации
// поисковых документов.
func (service *Service) ReadUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	return service.store.ReadUsersByPublications(ctx, publicationIDs)
}

// ReadStatusSets возвращает множества публикаций по эффективному статусу.
func (service *Service) ReadStatusSets(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, error) {
	return service.store.ReadStatusSets(ctx, userID)
}

// ReadStatusUsersByPublications возвращает пользователей по эффективным
// статусам для декорации поисковых документов.
func (service *Service) ReadStatusUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID]StatusUsers, error) {
	return service.store.ReadStatusUsersByPublications(ctx, publicationIDs)
}

// notifyReadChange уведомляет поисковый индекс об изменении read_marks.
// Best-effort: ошибка внутри реализации логируется и не роняет запись —
// расхождение лечится ближайшим sync/reindex индекса.
func (service *Service) notifyReadChange(ctx context.Context, publicationID uuid.UUID) {
	if service.notifier == nil {
		return
	}
	service.notifier.ReadUsersChanged(ctx, publicationID)
}

// validateLocator проверяет JSON-документ ReaderLocator: объект с непустым
// строковым полем type ("cfi" для FB2/EPUB; форматно-специфичные поля не
// проверяются — локатор opaque для сервера).
func validateLocator(locator json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(locator))
	if trimmed == "" {
		return nil, ValidationError("locator is required")
	}
	if len(trimmed) > MaxLocatorSize {
		return nil, ValidationError(fmt.Sprintf("locator must be at most %d bytes", MaxLocatorSize))
	}
	var document struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(trimmed), &document); err != nil {
		return nil, ValidationError("locator must be a JSON object")
	}
	if strings.TrimSpace(document.Type) == "" {
		return nil, ValidationError("locator.type is required")
	}
	return json.RawMessage(trimmed), nil
}

// validateDeviceID ограничивает длину идентификатора устройства.
func validateDeviceID(deviceID string) (string, error) {
	deviceID = strings.TrimSpace(deviceID)
	if len(deviceID) > maxDeviceIDLength {
		return "", ValidationError(fmt.Sprintf("deviceId must be at most %d characters", maxDeviceIDLength))
	}
	return deviceID, nil
}

// validatePageRequest нормализует и валидирует параметры списков:
// page-режим XOR cursor-режим.
func validatePageRequest(page *PageRequest) error {
	page.Cursor = strings.TrimSpace(page.Cursor)
	if page.Cursor != "" {
		if page.Page != 0 {
			return ValidationError("page and cursor cannot be used together")
		}
	} else {
		if page.Page == 0 {
			page.Page = 1
		}
		if page.Page < 1 {
			return ValidationError("page must be greater than or equal to 1")
		}
	}
	if page.PageSize == 0 {
		page.PageSize = DefaultPageSize
	}
	if page.PageSize < 1 || page.PageSize > MaxPageSize {
		return ValidationError(fmt.Sprintf("pageSize must be between 1 and %d", MaxPageSize))
	}
	return nil
}

// Лимиты пагинации списков чтения (совпадают с лимитами публикаций).
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)
