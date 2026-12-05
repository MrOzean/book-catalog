package metadata

import (
	"encoding/xml"
	"errors"
	"io"

	"golang.org/x/net/html/charset"
)

// ParseFB2Annotation извлекает только аннотацию FB2-документа, не разбирая
// тело книги: потоковый токенизатор останавливается на закрывающем теге
// description (аннотация живёт в title-info в начале файла). Полный
// ParseFB2 токенизирует и перекодирует весь документ, что на фоновом
// извлечении аннотаций (internal/enrich) превращало проход по библиотеке
// в часы чистого CPU.
//
// Возвращает нормализованную аннотацию (как ParseFB2); пустая строка без
// ошибки — «аннотации в файле нет» либо description отсутствует/идёт
// после body (невалидный порядок — как пустой description у ParseFB2).
// Ошибка декодирования XML возвращается вызывающему.
func ParseFB2Annotation(reader io.Reader) (string, error) {
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = charset.NewReaderLabel

	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			// Документ оборвался до description: считаем аннотацию
			// отсутствующей, а не битым файлом — полный разбор тела
			// (и его ошибки) фоновой задаче не нужны.
			return "", nil
		}
		if err != nil {
			return "", err
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if depth == 1 {
				switch typed.Name.Local {
				case "description":
					var description fb2Description
					// DecodeElement дочитывает ровно до конца
					// description — тело книги не токенизируется.
					if err := decoder.DecodeElement(&description, &typed); err != nil {
						return "", err
					}
					return normalizeAnnotation(description.TitleInfo.Annotation), nil
				case "body":
					// description обязан идти до body; раз его нет —
					// аннотации не будет.
					return "", nil
				}
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
}
