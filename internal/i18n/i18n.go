// Package i18n содержит единые языковые операции бэкенда: нормализацию
// поддерживаемых языков, разбор Accept-Language, каталог сообщений и выбор
// локализованного названия из набора переводов.
package i18n

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Lang — поддерживаемый язык интерфейса/навигации сервера.
type Lang string

// Поддерживаемые языки. Новые языки добавляются здесь и в каталог сообщений.
const (
	RU      Lang = "ru"
	EN      Lang = "en"
	Default Lang = RU
)

// Supported возвращает поддерживаемые языки в порядке предпочтения по умолчанию.
func Supported() []Lang {
	return []Lang{RU, EN}
}

// Valid сообщает, поддерживается ли язык.
func (lang Lang) Valid() bool {
	return lang == RU || lang == EN
}

// Parse нормализует код языка (ru, ru-RU, en_US) и сообщает, поддерживается ли он.
func Parse(value string) (Lang, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", false
	}
	value = strings.ReplaceAll(value, "_", "-")
	base, _, _ := strings.Cut(value, "-")
	switch base {
	case string(RU):
		return RU, true
	case string(EN):
		return EN, true
	default:
		return "", false
	}
}

// Resolve выбирает поддерживаемый язык: запрошенный, затем запасной, затем ru.
func Resolve(preferred, fallback Lang) Lang {
	if preferred.Valid() {
		return preferred
	}
	if fallback.Valid() {
		return fallback
	}
	return Default
}

// Negotiate выбирает поддерживаемый язык из заголовка Accept-Language с учётом
// q-весов. Возвращает false, если подходящего языка в заголовке нет — тогда
// вызывающая сторона использует язык по умолчанию.
func Negotiate(header string) (Lang, bool) {
	type candidate struct {
		lang Lang
		q    float64
	}
	best := candidate{}
	found := false
	for _, part := range strings.Split(header, ",") {
		segments := strings.Split(part, ";")
		tag := strings.TrimSpace(segments[0])
		if tag == "" {
			continue
		}
		q := 1.0
		valid := true
		for _, param := range segments[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || parsed < 0 || parsed > 1 {
				valid = false
				break
			}
			q = parsed
		}
		if !valid || q <= 0 {
			continue
		}
		lang, ok := Parse(tag)
		if !ok {
			continue
		}
		if !found || q > best.q {
			best = candidate{lang: lang, q: q}
			found = true
		}
	}
	return best.lang, found
}

// Name выбирает первое непустое название из names в порядке цепочки языков.
// Если ни один язык из цепочки не найден, берётся первый непустой перевод в
// детерминированном порядке ключей. Пустая строка означает, что названия нет.
func Name(names map[string]string, chain ...string) string {
	for _, lang := range chain {
		lang = strings.ToLower(strings.TrimSpace(lang))
		if lang == "" {
			continue
		}
		if name := names[lang]; name != "" {
			return name
		}
	}
	keys := make([]string, 0, len(names))
	for key, name := range names {
		if name != "" {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return names[keys[0]]
}

// Format подставляет аргументы в уже переведённую строку.
func Format(pattern string, args ...any) string {
	if len(args) == 0 {
		return pattern
	}
	return fmt.Sprintf(pattern, args...)
}
