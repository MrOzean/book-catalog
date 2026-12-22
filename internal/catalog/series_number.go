package catalog

import (
	"strconv"
	"strings"
)

// ParseSeriesNumber извлекает числовое значение из строкового номера в
// серии ("3" → 3, "2.5" → 2.5, "№4" → 4, "Том 12" → 12, "10-12" → 10).
// Берётся первое числовое значение после нечислового префикса, хвост
// отбрасывается. Возвращает false, если числа в строке нет — такие
// выпуски не участвуют в сравнении порядка серии.
func ParseSeriesNumber(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	start := -1
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= '0' && c <= '9') || (start >= 0 && c == '.') {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			break
		}
	}
	if start < 0 {
		return 0, false
	}
	end := start
	for end < len(value) && ((value[end] >= '0' && value[end] <= '9') || value[end] == '.') {
		end++
	}
	parsed, err := strconv.ParseFloat(value[start:end], 64)
	if err != nil {
		return 0, false
	}
	return parsed, true
}
