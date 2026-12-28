package catalog

import (
	"time"

	"github.com/google/uuid"
)

// Типы фоновой задачи library.enrich (см. internal/enrich): одним проходом
// по файлам библиотеки вычисляются контентные хэши (media_files.hash) и
// извлекаются аннотации (publications.annotation).

// EnrichFile — файл, требующий фонового обогащения: выборка заполняет из
// MediaFile только поля, нужные задаче (ID, публикация, путь, формат,
// size, mtime, hash), плюс признаки того, что именно досчитать.
type EnrichFile struct {
	MediaFile
	// NeedHash — у файла пустой media_files.hash.
	NeedHash bool
	// NeedDigests — у файла ещё нет свежих дайджестов отдаваемых вариантов в
	// media_file_digests (для сопоставления документа KOSync с каталогом).
	NeedDigests bool
	// NeedAnnotation — публикация ещё не проверена на аннотацию
	// (annotation_checked = 0) и формат разбираемый (fb2/epub).
	NeedAnnotation bool
}

// MediaFileHashUpdate — одна запись батч-обновления хэшей. Запись
// защищена от гонки с импортом: применяется, только если строка всё ещё
// без хэша и size/mtime не изменились с момента чтения.
type MediaFileHashUpdate struct {
	FileID        uuid.UUID
	Hash          string
	ExpectedSize  int64
	ExpectedMtime time.Time
}

// PublicationAnnotationUpdate — одна запись батч-обновления аннотаций.
// Защита от гонки с импортом — как у MediaFileHashUpdate, плюс применяется
// только к ещё не проверенной записи (annotation_checked = 0).
type PublicationAnnotationUpdate struct {
	PublicationID uuid.UUID
	FileID        uuid.UUID
	Annotation    string
	ExpectedSize  int64
	ExpectedMtime time.Time
}
