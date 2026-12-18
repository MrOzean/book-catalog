package comics

import (
	"sort"
	"strings"

	"bookcatalog/internal/archives"
)

// NaturalLess сравнивает строки по числовым фрагментам (естественный
// порядок): "2.jpg" < "10.jpg", "page-001a" < "page-002", ведущие нули
// не ломают порядок. При равенстве числовых значений используется
// детерминированный tie-break по нормализованным строкам.
func NaturalLess(a, b string) bool {
	return naturalCompare(a, b) < 0
}

// SortPageNames возвращает копию среза имён записей, отсортированную
// в естественном порядке.
func SortPageNames(names []string) []string {
	result := append([]string(nil), names...)
	sort.SliceStable(result, func(i, j int) bool {
		return NaturalLess(result[i], result[j])
	})
	return result
}

// SortEntries возвращает копию списка не-каталожных записей архива,
// отсортированную по естественному порядку имён.
func SortEntries(entries []archives.Entry) []archives.Entry {
	result := make([]archives.Entry, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir {
			result = append(result, entry)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return NaturalLess(result[i].Name, result[j].Name)
	})
	return result
}

// naturalCompare возвращает -1, 0 или +1. Числа сравниваются как
// неограниченные неотрицательные целые (сначала длина без ведущих нулей,
// затем лексикографически), поэтому переполнение int64 невозможно.
func naturalCompare(a, b string) int {
	na, nb := normalizeSlashes(a), normalizeSlashes(b)
	ia, ib := 0, 0
	for ia < len(na) && ib < len(nb) {
		digitA := isASCIIDigit(na[ia])
		digitB := isASCIIDigit(nb[ib])
		if digitA && digitB {
			endA := ia
			for endA < len(na) && isASCIIDigit(na[endA]) {
				endA++
			}
			endB := ib
			for endB < len(nb) && isASCIIDigit(nb[endB]) {
				endB++
			}
			if cmp := compareDigitRuns(na[ia:endA], nb[ib:endB]); cmp != 0 {
				return cmp
			}
			ia, ib = endA, endB
			continue
		}
		if digitA != digitB {
			// На одной позиции цифра идёт перед буквой/разделителем:
			// "p1" раньше "pa", а "1.jpg" раньше "cover.jpg".
			if digitA {
				return -1
			}
			return 1
		}
		ca, cb := foldASCII(na[ia]), foldASCII(nb[ib])
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia < len(na) {
		return 1
	}
	if ib < len(nb) {
		return -1
	}

	// Числовые значения и регистронезависимые символы совпали:
	// детерминированный tie-break по исходному регистру и ведущим нулям
	// (большее число нулей при прочих равных ставим раньше, чтобы
	// "image0000.png" не улетала после "image000x1.jpg").
	if cmp := strings.Compare(na, nb); cmp != 0 {
		return cmp
	}
	return strings.Compare(a, b)
}

func compareDigitRuns(a, b string) int {
	trimmedA := strings.TrimLeft(a, "0")
	trimmedB := strings.TrimLeft(b, "0")
	if len(trimmedA) != len(trimmedB) {
		if len(trimmedA) < len(trimmedB) {
			return -1
		}
		return 1
	}
	if cmp := strings.Compare(trimmedA, trimmedB); cmp != 0 {
		return cmp
	}
	// Одинаковое числовое значение: вариант с меньшим числом ведущих
	// нулей идёт позже в tie-break через strings.Compare; здесь считаем
	// значения равными.
	return 0
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func foldASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func normalizeSlashes(value string) string {
	return strings.ReplaceAll(value, "\\", "/")
}
