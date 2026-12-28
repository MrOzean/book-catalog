package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

// HTTP-слой личных данных чтения (M2): серверный прогресс по ReaderLocator,
// статусы, «Продолжить чтение» и история сессий. Все маршруты — под
// requireAuth; в open mode данные пишутся под синтетического пользователя
// с Nil UUID. Конвенция API проекта: без path-параметров с идентификаторами —
// чтение через query, мутации через тело.

// PutReadingProgressRequest — тело записи прогресса. updatedAt опционален:
// клиент с честными часами передаёт время правки для LWW-разрешения
// конфликтов; сервер отвечает эффективной позицией.
type PutReadingProgressRequest struct {
	FileID    uuid.UUID       `json:"fileId"`
	Locator   json.RawMessage `json:"locator" swaggertype:"object"`
	Fraction  float64         `json:"fraction"`
	UpdatedAt *time.Time      `json:"updatedAt,omitempty"`
	HLC       string          `json:"hlc,omitempty"`
	DeviceID  string          `json:"deviceId,omitempty"`
}

// DeleteReadingProgressRequest — тело сброса позиции файла.
type DeleteReadingProgressRequest struct {
	FileID uuid.UUID `json:"fileId"`
}

// PutReadingStatusRequest — тело записи статуса чтения; status "none"
// снимает статус.
type PutReadingStatusRequest struct {
	PublicationID uuid.UUID      `json:"publicationId"`
	Status        reading.Status `json:"status"`
	DeviceID      string         `json:"deviceId,omitempty"`
	UpdatedAt     *time.Time     `json:"updatedAt,omitempty"`
	HLC           string         `json:"hlc,omitempty"`
}

// ReadingProgressResponse — одна позиция чтения.
type ReadingProgressResponse struct {
	Progress reading.Progress `json:"progress"`
	// Applied=false — запись отклонена LWW как устаревшая; progress в ответе
	// — актуальная серверная позиция, клиент сходится по ней.
	Applied bool `json:"applied"`
}

// ReadingProgressListResponse — все позиции публикации (разные файлы/форматы).
type ReadingProgressListResponse struct {
	Items []reading.Progress `json:"items"`
}

// ReadingStatusResponse — статус чтения публикации ("none", если не задан).
type ReadingStatusResponse struct {
	Status reading.StatusRecord `json:"status"`
}

// ReadingContinueItem — элемент «Продолжить чтение»: последняя позиция
// публикации плюс её карточка (nil — публикация исчезла из каталога;
// reconciler перепривяжет по content_hash).
type ReadingContinueItem struct {
	Progress    reading.Progress     `json:"progress"`
	Publication *catalog.Publication `json:"publication"`
}

// ReadingContinueResponse — страница «Продолжить чтение».
type ReadingContinueResponse struct {
	Items      []ReadingContinueItem `json:"items"`
	Page       int                   `json:"page,omitempty"`
	PageSize   int                   `json:"pageSize"`
	HasMore    bool                  `json:"hasMore"`
	NextCursor string                `json:"nextCursor,omitempty"`
	Total      int                   `json:"total,omitempty"`
}

// ReadingStatusShelfItem — элемент полки по статусу.
type ReadingStatusShelfItem struct {
	Status      reading.StatusRecord `json:"status"`
	Publication *catalog.Publication `json:"publication"`
	// Progress — последняя позиция пользователя в этой публикации
	// (null — книга ещё не читалась).
	Progress *reading.Progress `json:"progress"`
}

// ReadingStatusShelfResponse — страница полки по статусу.
type ReadingStatusShelfResponse struct {
	Items      []ReadingStatusShelfItem `json:"items"`
	Page       int                      `json:"page,omitempty"`
	PageSize   int                      `json:"pageSize"`
	HasMore    bool                     `json:"hasMore"`
	NextCursor string                   `json:"nextCursor,omitempty"`
	Total      int                      `json:"total,omitempty"`
}

// ReadingHistoryItem — элемент истории чтения (сессия).
type ReadingHistoryItem struct {
	Event       reading.Event        `json:"event"`
	Publication *catalog.Publication `json:"publication"`
}

// ReadingHistoryResponse — страница истории чтения.
type ReadingHistoryResponse struct {
	Items      []ReadingHistoryItem `json:"items"`
	Page       int                  `json:"page,omitempty"`
	PageSize   int                  `json:"pageSize"`
	HasMore    bool                 `json:"hasMore"`
	NextCursor string               `json:"nextCursor,omitempty"`
	Total      int                  `json:"total,omitempty"`
}

// CreateReadingAnnotationRequest — тело создания аннотации. Публикация,
// формат и контентный хэш резолвятся сервером по fileId — клиенту не
// доверяются.
type CreateReadingAnnotationRequest struct {
	FileID  uuid.UUID              `json:"fileId"`
	Kind    reading.AnnotationKind `json:"kind"`
	Locator json.RawMessage        `json:"locator" swaggertype:"object"`
	// Color — hex-цвет выделения (#rrggbb); пусто — цвет по умолчанию.
	Color string `json:"color,omitempty"`
	// Excerpt — снимок выделенного текста (до 500 символов).
	Excerpt string `json:"excerpt,omitempty"`
	// Body — текст заметки (обязателен для kind=note, до 4000 символов).
	Body      string     `json:"body,omitempty"`
	DeviceID  string     `json:"deviceId,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	HLC       string     `json:"hlc,omitempty"`
}

// PatchReadingAnnotationRequest — тело правки аннотации: меняются только
// переданные поля (nil — не трогать). Локатор неизменен; непустой body у
// выделения переводит его в заметку (kind=note).
type PatchReadingAnnotationRequest struct {
	AnnotationID uuid.UUID  `json:"annotationId"`
	Color        *string    `json:"color,omitempty"`
	Body         *string    `json:"body,omitempty"`
	DeviceID     string     `json:"deviceId,omitempty"`
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	HLC          string     `json:"hlc,omitempty"`
}

// DeleteReadingAnnotationRequest — тело удаления аннотации.
type DeleteReadingAnnotationRequest struct {
	AnnotationID uuid.UUID `json:"annotationId"`
}

// ReadingAnnotationResponse — одна аннотация чтения.
type ReadingAnnotationResponse struct {
	Annotation reading.Annotation `json:"annotation"`
}

// ReadingAnnotationListResponse — страница аннотаций файла в порядке
// создания.
type ReadingAnnotationListResponse struct {
	Items      []reading.Annotation `json:"items"`
	Page       int                  `json:"page,omitempty"`
	PageSize   int                  `json:"pageSize"`
	HasMore    bool                 `json:"hasMore"`
	NextCursor string               `json:"nextCursor,omitempty"`
	Total      int                  `json:"total,omitempty"`
}

// handleCreateReadingAnnotation создаёт аннотацию (закладку, выделение
// или заметку) в файле книги.
//
//	@Summary		Создать аннотацию чтения
//	@Description	Создаёт закладку (kind=bookmark), выделение (kind=highlight, hex-цвет, снимок текста в excerpt) или заметку (kind=note, обязательный body). Локатор — JSON ReaderLocator (для выделения — CFI-диапазон). Публикация и контентный хэш резолвятся сервером по fileId.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateReadingAnnotationRequest	true	"Аннотация"
//	@Success		200		{object}	ReadingAnnotationResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/annotations [post]
func (s *Server) handleCreateReadingAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request CreateReadingAnnotationRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Как и у прогресса: fileId резолвится через каталог — сервер сам
	// определяет публикацию и контентный хэш, заодно валидируя файл.
	file, err := s.deps.Importer.GetMediaFile(r.Context(), request.FileID)
	if err != nil {
		s.writeReadingError(w, err, "resolve reading annotation file")
		return
	}
	annotation, err := s.deps.ReadingState.CreateAnnotation(r.Context(), user.ID, reading.AnnotationInput{
		FileID:        file.ID,
		PublicationID: file.PublicationID,
		Kind:          request.Kind,
		Locator:       request.Locator,
		Color:         request.Color,
		Excerpt:       request.Excerpt,
		Body:          request.Body,
		DeviceID:      request.DeviceID,
		ContentHash:   file.Hash,
		UpdatedAt:     request.UpdatedAt,
		HLC:           request.HLC,
	})
	if err != nil {
		s.writeReadingError(w, err, "create reading annotation")
		return
	}
	writeJSON(w, http.StatusOK, ReadingAnnotationResponse{Annotation: annotation})
}

// handlePatchReadingAnnotation правит цвет/текст аннотации.
//
//	@Summary		Изменить аннотацию чтения
//	@Description	Меняет переданные поля аннотации текущего пользователя: color (выделение/заметка) и/или body (пустым не бывает; у выделения непустой body переводит его в заметку). Локатор неизменен — перенос якоря это новая аннотация. Версия инкрементируется.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		PatchReadingAnnotationRequest	true	"Правка аннотации"
//	@Success		200		{object}	ReadingAnnotationResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/annotations [patch]
func (s *Server) handlePatchReadingAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request PatchReadingAnnotationRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	annotation, err := s.deps.ReadingState.UpdateAnnotation(r.Context(), user.ID, request.AnnotationID, reading.AnnotationPatch{
		Color:     request.Color,
		Body:      request.Body,
		DeviceID:  request.DeviceID,
		UpdatedAt: request.UpdatedAt,
		HLC:       request.HLC,
	})
	if err != nil {
		s.writeReadingError(w, err, "patch reading annotation")
		return
	}
	writeJSON(w, http.StatusOK, ReadingAnnotationResponse{Annotation: annotation})
}

// handleDeleteReadingAnnotation удаляет аннотацию.
//
//	@Summary		Удалить аннотацию чтения
//	@Description	Удаляет аннотацию текущего пользователя по annotationId. Чужая аннотация неотличима от несуществующей (404).
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteReadingAnnotationRequest	true	"UUID аннотации"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/annotations/delete [post]
func (s *Server) handleDeleteReadingAnnotation(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request DeleteReadingAnnotationRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.ReadingState.DeleteAnnotation(r.Context(), user.ID, request.AnnotationID); err != nil {
		s.writeReadingError(w, err, "delete reading annotation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleListReadingAnnotations возвращает аннотации файла книги.
//
//	@Summary		Аннотации файла
//	@Description	Возвращает закладки, выделения и заметки пользователя в файле книги в порядке создания (стабильно для отрисовки в читалке). Пагинация: page/pageSize (с total) XOR cursor (keyset по (created_at, id), без total).
//	@Tags			reading
//	@Produce		json
//	@Param			fileId		query		string	true	"UUID файла"
//	@Param			page		query		int		false	"Номер страницы; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Success		200			{object}	ReadingAnnotationListResponse
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Router			/api/v1/reading/annotations [get]
func (s *Server) handleListReadingAnnotations(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	fileID, err := uuid.Parse(r.URL.Query().Get("fileId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fileId must be a valid UUID"})
		return
	}
	page, ok := parseReadingPage(w, r)
	if !ok {
		return
	}
	pageResult, err := s.deps.ReadingState.ListAnnotations(r.Context(), user.ID, fileID, page)
	if err != nil {
		s.writeReadingError(w, err, "list reading annotations")
		return
	}
	writeJSON(w, http.StatusOK, ReadingAnnotationListResponse{
		Items:      pageResult.Items,
		Page:       pageResult.Page,
		PageSize:   pageResult.PageSize,
		HasMore:    pageResult.HasMore,
		NextCursor: pageResult.NextCursor,
		Total:      pageResult.Total,
	})
}

// handlePutReadingProgress сохраняет позицию чтения файла.
//
//	@Summary		Сохранить позицию чтения
//	@Description	LWW-upsert позиции чтения (ReaderLocator + fraction 0..1) по fileId. Конфликт решается по updatedAt с tie-break по deviceId; возврат назад по книге легален (max(fraction) не используется). Принятая запись проставляет автостатус публикации: none/want → reading, fraction ≥ 0.98 → done (явный done не понижается). Ответ — эффективная серверная позиция и признак применения записи.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		PutReadingProgressRequest	true	"Позиция чтения"
//	@Success		200		{object}	ReadingProgressResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/progress [put]
func (s *Server) handlePutReadingProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request PutReadingProgressRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// fileId резолвится через каталог: сервер сам определяет публикацию,
	// формат и контентный хэш — клиенту эти поля не доверяются, а заодно
	// это валидация существования файла.
	file, err := s.deps.Importer.GetMediaFile(r.Context(), request.FileID)
	if err != nil {
		s.writeReadingError(w, err, "resolve reading file")
		return
	}
	progress, applied, err := s.deps.ReadingState.PutProgress(r.Context(), user.ID, reading.ProgressInput{
		FileID:        file.ID,
		PublicationID: file.PublicationID,
		Format:        file.Format,
		Locator:       request.Locator,
		Fraction:      request.Fraction,
		UpdatedAt:     request.UpdatedAt,
		HLC:           request.HLC,
		DeviceID:      request.DeviceID,
		ContentHash:   file.Hash,
	})
	if err != nil {
		s.writeReadingError(w, err, "save reading progress")
		return
	}
	writeJSON(w, http.StatusOK, ReadingProgressResponse{Progress: progress, Applied: applied})
}

// handleGetReadingProgress возвращает позицию чтения: одну по fileId или
// все позиции публикации по publicationId (ровно один параметр).
//
//	@Summary		Позиция чтения
//	@Description	С fileId возвращает одну позицию (404, если книга не читалась); с publicationId — все позиции публикации по разным файлам/форматам.
//	@Tags			reading
//	@Produce		json
//	@Param			fileId			query		string	false	"UUID файла"
//	@Param			publicationId	query		string	false	"UUID публикации"
//	@Success		200				{object}	ReadingProgressResponse
//	@Success		200				{object}	ReadingProgressListResponse
//	@Failure		400				{object}	ErrorResponse
//	@Failure		401				{object}	ErrorResponse
//	@Failure		404				{object}	ErrorResponse
//	@Router			/api/v1/reading/progress [get]
func (s *Server) handleGetReadingProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	rawFileID := r.URL.Query().Get("fileId")
	rawPublicationID := r.URL.Query().Get("publicationId")
	if (rawFileID == "") == (rawPublicationID == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "exactly one of fileId or publicationId is required"})
		return
	}
	if rawFileID != "" {
		fileID, err := uuid.Parse(rawFileID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fileId must be a valid UUID"})
			return
		}
		progress, err := s.deps.ReadingState.GetProgress(r.Context(), user.ID, fileID)
		if err != nil {
			s.writeReadingError(w, err, "get reading progress")
			return
		}
		writeJSON(w, http.StatusOK, ReadingProgressResponse{Progress: progress, Applied: true})
		return
	}
	publicationID, err := uuid.Parse(rawPublicationID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "publicationId must be a valid UUID"})
		return
	}
	items, err := s.deps.ReadingState.ListProgressByPublication(r.Context(), user.ID, publicationID)
	if err != nil {
		s.writeReadingError(w, err, "list reading progress")
		return
	}
	writeJSON(w, http.StatusOK, ReadingProgressListResponse{Items: items})
}

// handleDeleteReadingProgress сбрасывает позицию файла («начать заново»).
//
//	@Summary		Сбросить позицию чтения
//	@Description	Удаляет сохранённую позицию файла. Статус чтения публикации не меняется.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteReadingProgressRequest	true	"UUID файла"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/progress/delete [post]
func (s *Server) handleDeleteReadingProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request DeleteReadingProgressRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.ReadingState.DeleteProgress(r.Context(), user.ID, request.FileID); err != nil {
		s.writeReadingError(w, err, "delete reading progress")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePutReadingStatus записывает статус чтения публикации.
//
//	@Summary		Сохранить статус чтения
//	@Description	Устанавливает статус публикации: want (хочу прочитать), reading (читаю), done (прочитано); none снимает статус.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		PutReadingStatusRequest	true	"Статус чтения"
//	@Success		200		{object}	ReadingStatusResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/reading/status [put]
func (s *Server) handlePutReadingStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request PutReadingStatusRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Публикация обязана существовать; её «главный» файл даёт контентный
	// хэш — второй слой идентичности для reconciler'а.
	publication, err := s.deps.Importer.GetPublication(r.Context(), request.PublicationID)
	if err != nil {
		s.writeReadingError(w, err, "resolve reading status publication")
		return
	}
	contentHash := ""
	if publication.File != nil {
		contentHash = publication.File.Hash
	}
	record, err := s.deps.ReadingState.PutStatus(r.Context(), user.ID, reading.StatusInput{
		PublicationID: request.PublicationID,
		Status:        request.Status,
		ContentHash:   contentHash,
		DeviceID:      request.DeviceID,
		UpdatedAt:     request.UpdatedAt,
		HLC:           request.HLC,
	})
	if err != nil {
		s.writeReadingError(w, err, "save reading status")
		return
	}
	writeJSON(w, http.StatusOK, ReadingStatusResponse{Status: record})
}

// handleGetReadingStatus возвращает статус чтения публикации; отсутствие
// статуса — не ошибка: отдаётся status "none".
//
//	@Summary		Статус чтения публикации
//	@Description	Возвращает статус чтения публикации текущего пользователя; если статус не задан — status "none".
//	@Tags			reading
//	@Produce		json
//	@Param			publicationId	query		string	true	"UUID публикации"
//	@Success		200				{object}	ReadingStatusResponse
//	@Failure		400				{object}	ErrorResponse
//	@Failure		401				{object}	ErrorResponse
//	@Router			/api/v1/reading/status [get]
func (s *Server) handleGetReadingStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	publicationID, err := uuid.Parse(r.URL.Query().Get("publicationId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "publicationId must be a valid UUID"})
		return
	}
	record, err := s.deps.ReadingState.GetStatus(r.Context(), user.ID, publicationID)
	if errors.Is(err, reading.ErrStatusNotFound) {
		writeJSON(w, http.StatusOK, ReadingStatusResponse{
			Status: reading.StatusRecord{PublicationID: publicationID, Status: reading.StatusNone},
		})
		return
	}
	if err != nil {
		s.writeReadingError(w, err, "get reading status")
		return
	}
	writeJSON(w, http.StatusOK, ReadingStatusResponse{Status: record})
}

// handleListReadingStatuses возвращает полку публикаций по статусу
// («Читаю», «Хочу прочитать», «Прочитано»).
//
//	@Summary		Полка по статусу чтения
//	@Description	Возвращает публикации пользователя с заданным статусом, свежие первыми. Необязательный q ищет по названию, авторам и серии внутри полки (AND по словам, без учёта регистра и ё/е) до пагинации. Пагинация: page/pageSize (с total) XOR cursor (keyset, без total). Карточки публикаций и последняя позиция чтения прилагаются; publication=null — книга исчезла из каталога, progress=null — книга не читалась.
//	@Tags			reading
//	@Produce		json
//	@Param			status		query		string	true	"Статус полки"	Enums(want,reading,done)
//	@Param			q			query		string	false	"Поиск по названию, авторам и серии внутри полки (до 200 символов)"	maxlength(200)
//	@Param			page		query		int		false	"Номер страницы; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Success		200			{object}	ReadingStatusShelfResponse
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Router			/api/v1/reading/statuses [get]
func (s *Server) handleListReadingStatuses(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	page, ok := parseReadingPage(w, r)
	if !ok {
		return
	}
	status := reading.Status(r.URL.Query().Get("status"))
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(query) > maxShelfSearchQueryLen {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q must be at most 200 characters"})
		return
	}
	if query != "" {
		var err error
		page, err = s.filterShelfPageByQuery(r.Context(), user.ID, status, query, page)
		if err != nil {
			s.writeReadingError(w, err, "filter reading statuses")
			return
		}
	}
	pageResult, err := s.deps.ReadingState.ListStatuses(r.Context(), user.ID, status, page)
	if err != nil {
		s.writeReadingError(w, err, "list reading statuses")
		return
	}
	ids := statusPublicationIDs(pageResult.Items)
	publications := s.publicationsByIDs(r, ids)
	// Последние позиции — одним batch-запросом на страницу; их сбой не
	// роняет полку (прогресс просто отсутствует, как у непрочитанных).
	progressByPublication, err := s.deps.ReadingState.LastProgressByPublications(r.Context(), user.ID, ids)
	if err != nil {
		s.logger.Warn("enrich reading shelf progress failed", "error", err)
		progressByPublication = nil
	}
	items := make([]ReadingStatusShelfItem, 0, len(pageResult.Items))
	for _, record := range pageResult.Items {
		item := ReadingStatusShelfItem{
			Status:      record,
			Publication: publications[record.PublicationID],
		}
		if progress, ok := progressByPublication[record.PublicationID]; ok {
			item.Progress = &progress
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, ReadingStatusShelfResponse{
		Items:      items,
		Page:       pageResult.Page,
		PageSize:   pageResult.PageSize,
		HasMore:    pageResult.HasMore,
		NextCursor: pageResult.NextCursor,
		Total:      pageResult.Total,
	})
}

// handleListReadingContinue возвращает «Продолжить чтение»: последнюю
// позицию каждой начатой публикации, свежие первыми.
//
//	@Summary		Продолжить чтение
//	@Description	Возвращает последнюю позицию каждой публикации пользователя (одна книга — один элемент, даже если читалась в разных форматах), свежие первыми. Пагинация: page/pageSize (с total) XOR cursor (keyset, без total). publication=null — книга исчезла из каталога.
//	@Tags			reading
//	@Produce		json
//	@Param			page		query		int		false	"Номер страницы; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Success		200			{object}	ReadingContinueResponse
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Router			/api/v1/reading/continue [get]
func (s *Server) handleListReadingContinue(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	page, ok := parseReadingPage(w, r)
	if !ok {
		return
	}
	pageResult, err := s.deps.ReadingState.ListContinue(r.Context(), user.ID, page)
	if err != nil {
		s.writeReadingError(w, err, "list continue reading")
		return
	}
	ids := make([]uuid.UUID, 0, len(pageResult.Items))
	for _, progress := range pageResult.Items {
		ids = append(ids, progress.PublicationID)
	}
	publications := s.publicationsByIDs(r, ids)
	items := make([]ReadingContinueItem, 0, len(pageResult.Items))
	for _, progress := range pageResult.Items {
		items = append(items, ReadingContinueItem{
			Progress:    progress,
			Publication: publications[progress.PublicationID],
		})
	}
	writeJSON(w, http.StatusOK, ReadingContinueResponse{
		Items:      items,
		Page:       pageResult.Page,
		PageSize:   pageResult.PageSize,
		HasMore:    pageResult.HasMore,
		NextCursor: pageResult.NextCursor,
		Total:      pageResult.Total,
	})
}

// handleListReadingHistory возвращает историю чтения — сессии чтения,
// свежие первыми.
//
//	@Summary		История чтения
//	@Description	Возвращает сессии чтения пользователя (коалесцированные серии записей прогресса по файлу и устройству), свежие первыми. Пагинация: page/pageSize (с total) XOR cursor (keyset по UUIDv7 события, без total). publication=null — книга исчезла из каталога.
//	@Tags			reading
//	@Produce		json
//	@Param			page		query		int		false	"Номер страницы; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Success		200			{object}	ReadingHistoryResponse
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Router			/api/v1/reading/history [get]
func (s *Server) handleListReadingHistory(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	page, ok := parseReadingPage(w, r)
	if !ok {
		return
	}
	pageResult, err := s.deps.ReadingState.ListEvents(r.Context(), user.ID, page)
	if err != nil {
		s.writeReadingError(w, err, "list reading history")
		return
	}
	ids := make([]uuid.UUID, 0, len(pageResult.Items))
	for _, event := range pageResult.Items {
		ids = append(ids, event.PublicationID)
	}
	publications := s.publicationsByIDs(r, ids)
	items := make([]ReadingHistoryItem, 0, len(pageResult.Items))
	for _, event := range pageResult.Items {
		items = append(items, ReadingHistoryItem{
			Event:       event,
			Publication: publications[event.PublicationID],
		})
	}
	writeJSON(w, http.StatusOK, ReadingHistoryResponse{
		Items:      items,
		Page:       pageResult.Page,
		PageSize:   pageResult.PageSize,
		HasMore:    pageResult.HasMore,
		NextCursor: pageResult.NextCursor,
		Total:      pageResult.Total,
	})
}

// handleListSmartListPublications возвращает выдачу умного списка: сохранённое
// правило владельца вычисляется серверным поиском с подстановкой ReaderID.
//
//	@Summary		Публикации умного списка
//	@Description	Вычисляет сохранённое правило умного списка текущего пользователя через поисковый индекс/каталог с персональными фильтрами (статус чтения, скрыть прочитанное).
//	@Tags			reading
//	@Produce		json
//	@Param			smartListId	query		string	true	"UUID умного списка"
//	@Param			page		query		int		false	"Номер страницы; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor"
//	@Success		200			{object}	catalog.PublicationPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Failure		409			{object}	ErrorResponse
//	@Router			/api/v1/reading/smart-lists/publications [get]
func (s *Server) handleListSmartListPublications(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	listID, err := uuid.Parse(r.URL.Query().Get("smartListId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "smartListId must be a valid UUID"})
		return
	}
	list, err := s.deps.ReadingState.GetSmartList(r.Context(), user.ID, listID)
	if err != nil {
		s.writeReadingError(w, err, "load smart list")
		return
	}
	query, err := catalog.ParseSmartListRule(list.Rule)
	if err != nil {
		s.logger.Error("stored smart list rule is invalid", "smart_list_id", listID, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "stored smart list rule is invalid"})
		return
	}
	page, ok := parseReadingPage(w, r)
	if !ok {
		return
	}
	query.ReaderID = user.ID
	query.Page = page.Page
	query.PageSize = page.PageSize
	query.Cursor = page.Cursor
	result, err := s.deps.Search.Search(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "evaluate smart list")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// parseReadingPage разбирает общие параметры пагинации списков чтения:
// page/pageSize XOR cursor. При ошибке пишет 400 и возвращает ok=false.
func parseReadingPage(w http.ResponseWriter, r *http.Request) (reading.PageRequest, bool) {
	queryValues := r.URL.Query()
	rawPage := queryValues.Get("page")
	cursor := queryValues.Get("cursor")
	if cursor != "" && rawPage != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page and cursor cannot be used together"})
		return reading.PageRequest{}, false
	}
	page, err := parsePositiveQueryInt(rawPage, 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
		return reading.PageRequest{}, false
	}
	pageSize, err := parsePositiveQueryInt(queryValues.Get("pageSize"), reading.DefaultPageSize)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
		return reading.PageRequest{}, false
	}
	return reading.PageRequest{Page: page, PageSize: pageSize, Cursor: cursor}, true
}

// publicationsByIDs батч-загружает карточки публикаций для обогащения
// списков чтения. Ошибка каталога не роняет список: личные данные важнее,
// карточки в этом случае отсутствуют (publication=null).
func (s *Server) publicationsByIDs(r *http.Request, ids []uuid.UUID) map[uuid.UUID]*catalog.Publication {
	result := make(map[uuid.UUID]*catalog.Publication, len(ids))
	if len(ids) == 0 {
		return result
	}
	publications, err := s.deps.Importer.ListPublicationsByIDs(r.Context(), ids)
	if err != nil {
		s.logger.Warn("enrich reading list failed", "error", err)
		return result
	}
	for index := range publications {
		publication := &publications[index]
		result[publication.ID] = publication
	}
	return result
}

// statusPublicationIDs собирает идентификаторы публикаций полки.
func statusPublicationIDs(records []reading.StatusRecord) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.PublicationID)
	}
	return ids
}

// writeReadingError мапит ошибки личных данных чтения на HTTP-статусы:
// валидация → 400, отсутствие позиции/статуса/аннотации/файла/публикации →
// 404, остальное — через writeCatalogError (deadline → 503, прочее → 500).
func (s *Server) writeReadingError(w http.ResponseWriter, err error, operation string) {
	var validationErr reading.ValidationError
	switch {
	case errors.As(err, &validationErr):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
	case errors.Is(err, reading.ErrProgressNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "reading progress not found"})
	case errors.Is(err, reading.ErrStatusNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "reading status not found"})
	case errors.Is(err, reading.ErrAnnotationNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "reading annotation not found"})
	case errors.Is(err, reading.ErrShelfNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "shelf not found"})
	case errors.Is(err, reading.ErrShelfItemNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "shelf item not found"})
	case errors.Is(err, reading.ErrSmartListNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "smart list not found"})
	case errors.Is(err, catalog.ErrMediaFileNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found"})
	case errors.Is(err, catalog.ErrPublicationNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "publication not found"})
	default:
		s.writeCatalogError(w, err, operation)
	}
}

// parseReadingBool разбирает необязательный булев query-параметр.
func parseReadingBool(w http.ResponseWriter, r *http.Request, name string) (bool, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return false, true
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be a boolean"})
		return false, false
	}
	return value, true
}
