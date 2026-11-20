// Package bookimages — внешние ресурсы книг по конвенции FLibrary/Heimdall,
// используемой в реальных коллекциях (Flibusta, Traum, официальная
// Lib.rus.ec):
//
//	images/<имя-книжного-архива>.zip   — иллюстрации, записи <FILE>/<n>
//	covers/<имя-книжного-архива>.zip   — обложка, запись <FILE>
//
// Книги ссылаются на них двумя способами:
//   - FB2: <image l:href="#cover"> и <image l:href="#N"> при полностью
//     вырезанных <binary>-секциях;
//   - packed EPUB: запись .epub в архиве — это вложенный 7z/ZIP с
//     распакованным контентом и манифестом FLibraryImageIndex.json
//     вида [{"id":"coverpg.jpg","num":-1},{"id":"logo.png","num":1},…],
//     где num=-1 означает обложку, num>=0 — иллюстрацию <FILE>/<num>.
//
// Service даёт читалке два примитива: Index (какие внешние ресурсы есть у
// книги) и Resource (байты ресурса по id). Промахи кэшируются на диске,
// чтобы повторное чтение не распаковывало архивы заново.
package bookimages

import (
	"errors"
	"log/slog"
)

// ErrNotFound — у книги нет внешнего ресурса с таким id.
var ErrNotFound = errors.New("external resource not found")

// logger возвращает логгер пакета с меткой компонента. Используется в
// свободных функциях без доступа к Service.logger.
func logger() *slog.Logger { return slog.Default().With("component", "bookimages") }

// ImageRef — внешний ресурс книги: id, на который ссылается книга,
// и номер записи во внешнем архиве (-1 — обложка в covers/, иначе
// иллюстрация images/<FILE>/<num>).
type ImageRef struct {
	ID  string `json:"id"`
	Num int    `json:"num"`
}
