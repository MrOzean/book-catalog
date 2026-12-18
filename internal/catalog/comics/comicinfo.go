// Package comics — сканер и парсеры комиксных библиотек: ComicInfo.xml,
// естественный порядок страниц архивов и профили разбора имён (manga,
// comic, comic_vine).
package comics

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html/charset"
)

// MaxComicInfoBytes — максимальный размер ComicInfo.xml (2 МБ с запасом
// на аннотации и списки персонажей; защита от раздутых XML).
const MaxComicInfoBytes = 2 << 20

// ComicInfo — нормализованное содержимое ComicInfo.xml (схема Anansi
// Project / ComicRack v2). Сохраняется в каталоге в JSON-виде, чтобы
// повторный разбор метаданных не требовал чтения архивов с диска.
type ComicInfo struct {
	Series              string `json:"series,omitempty"`
	LocalizedSeries     string `json:"localizedSeries,omitempty"`
	SeriesSort          string `json:"seriesSort,omitempty"`
	Title               string `json:"title,omitempty"`
	SeriesGroup         string `json:"seriesGroup,omitempty"`
	Number              string `json:"number,omitempty"`
	Count               int    `json:"count,omitempty"`
	Volume              string `json:"volume,omitempty"`
	Summary             string `json:"summary,omitempty"`
	Notes               string `json:"notes,omitempty"`
	Year                int    `json:"year,omitempty"`
	Month               int    `json:"month,omitempty"`
	Day                 int    `json:"day,omitempty"`
	Writer              string `json:"writer,omitempty"`
	Penciller           string `json:"penciller,omitempty"`
	Inker               string `json:"inker,omitempty"`
	Colorist            string `json:"colorist,omitempty"`
	Letterer            string `json:"letterer,omitempty"`
	CoverArtist         string `json:"coverArtist,omitempty"`
	Editor              string `json:"editor,omitempty"`
	Translator          string `json:"translator,omitempty"`
	Publisher           string `json:"publisher,omitempty"`
	Imprint             string `json:"imprint,omitempty"`
	Genre               string `json:"genre,omitempty"`
	Tags                string `json:"tags,omitempty"`
	Web                 string `json:"web,omitempty"`
	PageCount           int    `json:"pageCount,omitempty"`
	LanguageISO         string `json:"languageIso,omitempty"`
	Format              string `json:"format,omitempty"`
	AgeRating           string `json:"ageRating,omitempty"`
	StoryArc            string `json:"storyArc,omitempty"`
	StoryArcNumber      string `json:"storyArcNumber,omitempty"`
	Manga               string `json:"manga,omitempty"`
	BlackAndWhite       string `json:"blackAndWhite,omitempty"`
	GTIN                string `json:"gtin,omitempty"`
	Characters          string `json:"characters,omitempty"`
	Teams               string `json:"teams,omitempty"`
	Locations           string `json:"locations,omitempty"`
	MainCharacterOrTeam string `json:"mainCharacterOrTeam,omitempty"`
}

// comicInfoXML — отражение XML-структуры ComicInfo.xml.
type comicInfoXML struct {
	XMLName             xml.Name `xml:"ComicInfo"`
	Series              string   `xml:"Series"`
	LocalizedSeries     string   `xml:"LocalizedSeries"`
	SeriesSort          string   `xml:"SeriesSort"`
	Title               string   `xml:"Title"`
	SeriesGroup         string   `xml:"SeriesGroup"`
	Number              string   `xml:"Number"`
	Count               int      `xml:"Count"`
	Volume              string   `xml:"Volume"`
	Summary             string   `xml:"Summary"`
	Notes               string   `xml:"Notes"`
	Year                int      `xml:"Year"`
	Month               int      `xml:"Month"`
	Day                 int      `xml:"Day"`
	Writer              string   `xml:"Writer"`
	Penciller           string   `xml:"Penciller"`
	Inker               string   `xml:"Inker"`
	Colorist            string   `xml:"Colorist"`
	Letterer            string   `xml:"Letterer"`
	CoverArtist         string   `xml:"CoverArtist"`
	Editor              string   `xml:"Editor"`
	Translator          string   `xml:"Translator"`
	Publisher           string   `xml:"Publisher"`
	Imprint             string   `xml:"Imprint"`
	Genre               string   `xml:"Genre"`
	Tags                string   `xml:"Tags"`
	Web                 string   `xml:"Web"`
	PageCount           int      `xml:"PageCount"`
	LanguageISO         string   `xml:"LanguageISO"`
	Format              string   `xml:"Format"`
	AgeRating           string   `xml:"AgeRating"`
	StoryArc            string   `xml:"StoryArc"`
	StoryArcNumber      string   `xml:"StoryArcNumber"`
	Manga               string   `xml:"Manga"`
	BlackAndWhite       string   `xml:"BlackAndWhite"`
	GTIN                string   `xml:"GTIN"`
	Characters          string   `xml:"Characters"`
	Teams               string   `xml:"Teams"`
	Locations           string   `xml:"Locations"`
	MainCharacterOrTeam string   `xml:"MainCharacterOrTeam"`
}

// ErrComicInfoTooLarge — ComicInfo.xml превышает MaxComicInfoBytes.
var ErrComicInfoTooLarge = errors.New("ComicInfo.xml exceeds size limit")

// ParseComicInfo разбирает ComicInfo.xml из потока. Поддерживаются
// объявленные в XML кодировки (UTF-8, UTF-16, windows-1251 и др.).
func ParseComicInfo(reader io.Reader) (*ComicInfo, error) {
	limited := &io.LimitedReader{R: reader, N: MaxComicInfoBytes + 1}
	decoder := xml.NewDecoder(limited)
	decoder.CharsetReader = charset.NewReaderLabel
	decoder.Strict = true

	var raw comicInfoXML
	if err := decoder.Decode(&raw); err != nil {
		if limited.N <= 0 {
			return nil, ErrComicInfoTooLarge
		}
		return nil, fmt.Errorf("decode ComicInfo.xml: %w", err)
	}

	info := &ComicInfo{
		Series:              strings.TrimSpace(raw.Series),
		LocalizedSeries:     strings.TrimSpace(raw.LocalizedSeries),
		SeriesSort:          strings.TrimSpace(raw.SeriesSort),
		Title:               strings.TrimSpace(raw.Title),
		SeriesGroup:         strings.TrimSpace(raw.SeriesGroup),
		Number:              strings.TrimSpace(raw.Number),
		Count:               raw.Count,
		Volume:              strings.TrimSpace(raw.Volume),
		Summary:             strings.TrimSpace(raw.Summary),
		Notes:               strings.TrimSpace(raw.Notes),
		Year:                raw.Year,
		Month:               raw.Month,
		Day:                 raw.Day,
		Writer:              strings.TrimSpace(raw.Writer),
		Penciller:           strings.TrimSpace(raw.Penciller),
		Inker:               strings.TrimSpace(raw.Inker),
		Colorist:            strings.TrimSpace(raw.Colorist),
		Letterer:            strings.TrimSpace(raw.Letterer),
		CoverArtist:         strings.TrimSpace(raw.CoverArtist),
		Editor:              strings.TrimSpace(raw.Editor),
		Translator:          strings.TrimSpace(raw.Translator),
		Publisher:           strings.TrimSpace(raw.Publisher),
		Imprint:             strings.TrimSpace(raw.Imprint),
		Genre:               strings.TrimSpace(raw.Genre),
		Tags:                strings.TrimSpace(raw.Tags),
		Web:                 strings.TrimSpace(raw.Web),
		PageCount:           raw.PageCount,
		LanguageISO:         strings.ToLower(strings.TrimSpace(raw.LanguageISO)),
		Format:              strings.TrimSpace(raw.Format),
		AgeRating:           strings.TrimSpace(raw.AgeRating),
		StoryArc:            strings.TrimSpace(raw.StoryArc),
		StoryArcNumber:      strings.TrimSpace(raw.StoryArcNumber),
		Manga:               strings.TrimSpace(raw.Manga),
		BlackAndWhite:       strings.TrimSpace(raw.BlackAndWhite),
		GTIN:                strings.TrimSpace(raw.GTIN),
		Characters:          strings.TrimSpace(raw.Characters),
		Teams:               strings.TrimSpace(raw.Teams),
		Locations:           strings.TrimSpace(raw.Locations),
		MainCharacterOrTeam: strings.TrimSpace(raw.MainCharacterOrTeam),
	}
	return info, nil
}

// SplitCredits разбивает поле участников ComicInfo (обычно через запятую
// или точку с запятой) в список имён без дубликатов.
func SplitCredits(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';'
	})
	seen := make(map[string]struct{}, len(fields))
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		name := strings.TrimSpace(field)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		names = append(names, name)
	}
	return names
}

// SplitTags разбивает Genre/Tags ComicInfo по запятым.
func SplitTags(value string) []string {
	return SplitCredits(value)
}
