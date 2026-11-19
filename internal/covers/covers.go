// Package covers — извлечение и кэширование обложек публикаций.
//
// Источники обложки по приоритету:
//  1. Внешний каталог библиотеки (Traum covers/images): файл <LIBID>.<ext>
//     в настроенной libraries.covers_path — дёшево, без распаковки архивов.
//  2. Встроенная обложка книги: FB2 <coverpage> → <binary>, EPUB manifest
//     cover-image / meta name="cover".
//
// Результат кэшируется на диске (cacheDir/covers/<fileId>.<mtime>.<ext>)
// атомарной записью .part → rename; параллельные запросы к одному файлу
// объединяются через singleflight.
package covers

import (
	"errors"
)

// ErrNotFound — у книги нет обложки (ни внешней, ни встроенной).
var ErrNotFound = errors.New("cover not found")
