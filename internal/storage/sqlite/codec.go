package sqlite

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// EncodeUUID кодирует UUID в 16 байт для хранения в BLOB-колонках
// WITHOUT ROWID-таблиц. DecodeUUID выполняет обратное преобразование.
func EncodeUUID(id uuid.UUID) []byte {
	value := make([]byte, 16)
	copy(value, id[:])
	return value
}

// DecodeUUID выполняет обратное EncodeUUID преобразование и отвергает
// значения не из 16 байт (порченные или записанные в ином формате).
func DecodeUUID(value []byte) (uuid.UUID, error) {
	if len(value) != 16 {
		return uuid.UUID{}, fmt.Errorf("UUID must contain 16 bytes, got %d", len(value))
	}
	var id uuid.UUID
	copy(id[:], value)
	return id, nil
}

// FormatTime/ParseTime фиксируют единый текстовый формат времени
// для всех SQLite-колонок приложения.
func FormatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

// ParseTime разбирает строку из колонки, записанную FormatTime.
func ParseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}
