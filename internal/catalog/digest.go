package catalog

import (
	"time"

	"github.com/google/uuid"
)

// Виды дайджестов в таблице media_file_digests (миграция catalog/00018).
// Подробнее — docs/agents/kosync.md.
const (
	DigestKindPartial     = "partial"
	DigestKindFilename    = "filename"
	DigestKindPartialFB2  = "partial_fb2"
	DigestKindFilenameFB2 = "filename_fb2"
)

// MediaFileDigestItem — один дайджест отдаваемого варианта файла.
type MediaFileDigestItem struct {
	Kind   string
	Digest string
}

// MediaFileDigestBatch — все вычисленные дайджесты одного файла за одно
// чтение. Запись применяется только если текущая строка media_files всё ещё
// имеет те же size и mtime (защита от гонки с импортом).
type MediaFileDigestBatch struct {
	FileID        uuid.UUID
	ExpectedSize  int64
	ExpectedMtime time.Time
	Items         []MediaFileDigestItem
}
