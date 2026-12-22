package catalog

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrLibraryNotFound — библиотека с указанным UUID не существует.
var ErrLibraryNotFound = errors.New("library not found")

// ErrMediaFileNotFound — media-файл с указанным UUID не существует.
var ErrMediaFileNotFound = errors.New("media file not found")

// ErrPublicationNotFound — публикация с указанным UUID не существует.
var ErrPublicationNotFound = errors.New("publication not found")

// ErrNoNextInSeries — у публикации нет следующего тома в серии (серия не
// задана, номер непарсибельный или текущий том последний). Ожидаемое
// состояние для предзагрузки, не ошибка хранилища.
var ErrNoNextInSeries = errors.New("no next publication in series")

// LibraryKind — тип содержимого библиотеки. Определяет схему данных
// поколений импорта и неизменяем после создания.
type LibraryKind string

// Допустимые типы библиотек.
const (
	LibraryKindBooks  LibraryKind = "books"
	LibraryKindComics LibraryKind = "comics"
)

// valid сообщает, относится ли значение к допустимым типам библиотек.
func (kind LibraryKind) valid() bool {
	switch kind {
	case LibraryKindBooks, LibraryKindComics:
		return true
	default:
		return false
	}
}

// SourceType — тип источника данных библиотеки.
type SourceType string

// Допустимые типы источников.
const (
	SourceTypeINPX   SourceType = "inpx"
	SourceTypeFolder SourceType = "folder"
)

// valid сообщает, относится ли значение к допустимым типам источников.
func (sourceType SourceType) valid() bool {
	switch sourceType {
	case SourceTypeINPX, SourceTypeFolder:
		return true
	default:
		return false
	}
}

// ParserProfile — профиль разбора метаданных комикс-библиотек
// folder-источников.
type ParserProfile string

// Допустимые профили парсера.
const (
	ParserProfileManga     ParserProfile = "manga"
	ParserProfileComic     ParserProfile = "comic"
	ParserProfileComicVine ParserProfile = "comic_vine"
)

// valid сообщает, относится ли значение к допустимым профилям парсера.
func (profile ParserProfile) valid() bool {
	switch profile {
	case ParserProfileManga, ParserProfileComic, ParserProfileComicVine:
		return true
	default:
		return false
	}
}

// Library — библиотека: корневая сущность каталога с настройками источника
// и ссылкой на активное поколение импорта.
type Library struct {
	ID                 uuid.UUID     `json:"id"`
	Name               string        `json:"name"`
	Kind               LibraryKind   `json:"kind"`
	SourceType         SourceType    `json:"sourceType"`
	RootPath           string        `json:"rootPath"`
	CatalogPath        string        `json:"catalogPath,omitempty"`
	CoversPath         string        `json:"coversPath,omitempty"`
	ParserProfile      ParserProfile `json:"parserProfile,omitempty"`
	Enabled            bool          `json:"enabled"`
	ActiveGenerationID *uuid.UUID    `json:"activeGenerationId,omitempty"`
	CreatedAt          time.Time     `json:"createdAt"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}

// CreateLibraryInput — входные данные для создания библиотеки. Поля
// дополнительно нормализуются (TrimSpace) сервисом перед валидацией.
type CreateLibraryInput struct {
	Name          string        `json:"name"`
	Kind          LibraryKind   `json:"kind"`
	SourceType    SourceType    `json:"sourceType"`
	RootPath      string        `json:"rootPath"`
	CatalogPath   string        `json:"catalogPath,omitempty"`
	CoversPath    string        `json:"coversPath,omitempty"`
	ParserProfile ParserProfile `json:"parserProfile,omitempty"`
}

// UpdateLibraryInput — частичное обновление библиотеки. Не-nil поля
// применяются, nil оставляют прежнее значение.
type UpdateLibraryInput struct {
	ID            uuid.UUID      `json:"id"`
	Name          *string        `json:"name,omitempty"`
	RootPath      *string        `json:"rootPath,omitempty"`
	CatalogPath   *string        `json:"catalogPath,omitempty"`
	CoversPath    *string        `json:"coversPath,omitempty"`
	Enabled       *bool          `json:"enabled,omitempty"`
	ParserProfile *ParserProfile `json:"parserProfile,omitempty"`
}

// apply возвращает копию библиотеки с применёнными изменениями.
func (input UpdateLibraryInput) apply(library Library) Library {
	if input.Name != nil {
		library.Name = strings.TrimSpace(*input.Name)
	}
	if input.RootPath != nil {
		library.RootPath = strings.TrimSpace(*input.RootPath)
	}
	if input.CatalogPath != nil {
		library.CatalogPath = strings.TrimSpace(*input.CatalogPath)
	}
	if input.CoversPath != nil {
		library.CoversPath = strings.TrimSpace(*input.CoversPath)
	}
	if input.Enabled != nil {
		library.Enabled = *input.Enabled
	}
	if input.ParserProfile != nil {
		library.ParserProfile = *input.ParserProfile
	}
	return library
}

// validate проверяет результирующее состояние библиотеки после обновления.
func (library Library) validate() error {
	return CreateLibraryInput{
		Name:          library.Name,
		Kind:          library.Kind,
		SourceType:    library.SourceType,
		RootPath:      library.RootPath,
		CatalogPath:   library.CatalogPath,
		CoversPath:    library.CoversPath,
		ParserProfile: library.ParserProfile,
	}.validate()
}

// ValidationError — ошибка валидации пользовательского ввода с
// человекочитаемым описанием проблемы.
type ValidationError string

// Error возвращает текст ошибки валидации.
func (err ValidationError) Error() string {
	return string(err)
}

// validate проверяет корректность входных данных создания библиотеки,
// включая согласованность полей в зависимости от kind/sourceType.
func (input CreateLibraryInput) validate() error {
	if strings.TrimSpace(input.Name) == "" {
		return ValidationError("name is required")
	}
	if !input.Kind.valid() {
		return ValidationError(fmt.Sprintf("kind must be %q or %q", LibraryKindBooks, LibraryKindComics))
	}
	if !input.SourceType.valid() {
		return ValidationError(fmt.Sprintf("sourceType must be %q or %q", SourceTypeINPX, SourceTypeFolder))
	}
	if strings.TrimSpace(input.RootPath) == "" {
		return ValidationError("rootPath is required")
	}

	switch input.Kind {
	case LibraryKindBooks:
		if input.ParserProfile != "" {
			return ValidationError("parserProfile is supported only for comic libraries")
		}
		if input.SourceType == SourceTypeINPX && strings.TrimSpace(input.CatalogPath) == "" {
			return ValidationError("catalogPath is required for an INPX library")
		}
		if strings.TrimSpace(input.CoversPath) != "" &&
			(input.SourceType != SourceTypeINPX || input.Kind != LibraryKindBooks) {
			// Проверка input.Kind здесь защитная: в этой ветке kind всегда books.
			return ValidationError("coversPath is supported only for INPX book libraries")
		}
	case LibraryKindComics:
		if input.SourceType != SourceTypeFolder {
			return ValidationError("comic libraries currently support folder sources only")
		}
		if !input.ParserProfile.valid() {
			return ValidationError(fmt.Sprintf(
				"parserProfile must be %q, %q or %q",
				ParserProfileManga,
				ParserProfileComic,
				ParserProfileComicVine,
			))
		}
	}

	if input.SourceType == SourceTypeFolder && strings.TrimSpace(input.CatalogPath) != "" {
		return ValidationError("catalogPath is supported only for INPX libraries")
	}
	return nil
}
