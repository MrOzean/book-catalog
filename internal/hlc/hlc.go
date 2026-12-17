// Package hlc — Hybrid Logical Clock для синхронизации личных данных (M3).
//
// HLC упорядочивает изменения между устройствами по (physical, logical,
// deviceId): физическая часть — Unix-наносекунды, логическая — счётчик
// причинных событий в пределах одной физической метки, deviceId — детерминированный
// tie-break. Формат строки фиксированной ширины лексикографически сортируем,
// поэтому его можно сравнивать в SQLite без разбора.
package hlc

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Timestamp — гибридная метка времени. DeviceID — не пустой для клиентских
// правок; серверные метки используют deviceId из операции/запроса.
type Timestamp struct {
	Physical int64
	Logical  uint32
	DeviceID string
}

// Zero — нулевая метка (до любых реальных событий).
var Zero = Timestamp{}

// IsZero сообщает, что метка не задана.
func (timestamp Timestamp) IsZero() bool {
	return timestamp.Physical == 0 && timestamp.Logical == 0 && timestamp.DeviceID == ""
}

// String кодирует метку в фиксированную лексикографически сортируемую строку.
func (timestamp Timestamp) String() string {
	return fmt.Sprintf("%020d:%09d:%s", timestamp.Physical, timestamp.Logical, timestamp.DeviceID)
}

// Parse разбирает строку HLC. Пустая или некорректная строка — ошибка.
func Parse(value string) (Timestamp, error) {
	parts := strings.SplitN(strings.TrimSpace(value), ":", 3)
	if len(parts) != 3 || len(parts[0]) == 0 || len(parts[1]) == 0 {
		return Timestamp{}, fmt.Errorf("invalid hlc %q", value)
	}
	physical, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || physical < 0 {
		return Timestamp{}, fmt.Errorf("invalid hlc physical %q", value)
	}
	logical, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return Timestamp{}, fmt.Errorf("invalid hlc logical %q", value)
	}
	return Timestamp{Physical: physical, Logical: uint32(logical), DeviceID: parts[2]}, nil
}

// Compare сравнивает метки: -1, 0, 1.
func Compare(left, right Timestamp) int {
	switch {
	case left.Physical < right.Physical:
		return -1
	case left.Physical > right.Physical:
		return 1
	case left.Logical < right.Logical:
		return -1
	case left.Logical > right.Logical:
		return 1
	case left.DeviceID < right.DeviceID:
		return -1
	case left.DeviceID > right.DeviceID:
		return 1
	default:
		return 0
	}
}

// After сообщает, что метка строго позже другой.
func (timestamp Timestamp) After(other Timestamp) bool {
	return Compare(timestamp, other) > 0
}

// Max возвращает более позднюю метку.
func Max(left, right Timestamp) Timestamp {
	if Compare(left, right) >= 0 {
		return left
	}
	return right
}

// FromTime строит метку из времени и устройства.
func FromTime(value time.Time, deviceID string) Timestamp {
	return Timestamp{Physical: value.UTC().UnixNano(), Logical: 0, DeviceID: deviceID}
}

// Now возвращает серверную метку текущего времени.
func Now(now time.Time, deviceID string) Timestamp {
	return FromTime(now, deviceID)
}

// Receive применяет стандартное HLC-правило получения удалённой метки:
// локальное время не откатывается, а при совпадении физической части
// увеличивается логический счётчик. Сохраняется deviceId локальной метки.
func Receive(local, remote Timestamp, now time.Time) Timestamp {
	nowNanos := now.UTC().UnixNano()
	physical := local.Physical
	if remote.Physical > physical {
		physical = remote.Physical
	}
	if nowNanos > physical {
		physical = nowNanos
	}
	var logical uint32
	switch {
	case physical == local.Physical && physical == remote.Physical:
		logical = maxUint32(local.Logical, remote.Logical) + 1
	case physical == local.Physical:
		logical = local.Logical + 1
	case physical == remote.Physical:
		logical = remote.Logical + 1
	default:
		logical = 0
	}
	return Timestamp{Physical: physical, Logical: logical, DeviceID: local.DeviceID}
}

func maxUint32(left, right uint32) uint32 {
	if left > right {
		return left
	}
	return right
}

// ClampFuture ограничивает метку сверху: физическая часть позже now+maxSkew
// считается уехавшими часами и прижимается к now. Логическая часть при этом
// сохраняется, чтобы не потерять причинный порядок внутри метки.
func ClampFuture(timestamp Timestamp, now time.Time, maxSkew time.Duration) Timestamp {
	limit := now.UTC().UnixNano() + int64(maxSkew)
	if timestamp.Physical > limit {
		timestamp.Physical = now.UTC().UnixNano()
	}
	return timestamp
}

// NormalizeClient нормализует клиентскую метку: разбирает HLC, при отсутствии
// или ошибке строит метку из updatedAt/now, подставляет фактический deviceID
// и клампит будущее. Это единая точка для REST и sync push.
func NormalizeClient(
	raw string,
	updatedAt *time.Time,
	fallback time.Time,
	deviceID string,
	now time.Time,
	maxSkew time.Duration,
) Timestamp {
	var timestamp Timestamp
	if parsed, err := Parse(raw); err == nil {
		timestamp = parsed
	} else if updatedAt != nil {
		timestamp = FromTime(*updatedAt, deviceID)
	} else {
		timestamp = FromTime(fallback, deviceID)
	}
	if deviceID != "" {
		timestamp.DeviceID = deviceID
	}
	return ClampFuture(timestamp, now, maxSkew)
}
