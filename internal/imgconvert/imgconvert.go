// Package imgconvert — транскодинг изображений библиотек в форматы,
// которые декодируют браузеры. Зеркала коллекций (lib.rus.ec и др.)
// пережимают иллюстрации и обложки в JPEG XL и HEIC с сохранением
// исходных расширений: declared content-type и имени файлу доверять нельзя.
package imgconvert

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"

	"github.com/gen2brain/jxl"
	goheif "github.com/pschlump/heif-go"
)

// jpegQuality — качество перекодирования в JPEG: визуально без потерь
// для обложек, заметно легче максимального.
const jpegQuality = 88

// IsJXL reports, whether data starts with JPEG XL codestream magic
// (ISO/IEC 18181, FF 0A).
func IsJXL(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a
}

// IsHEIC reports, whether data is an ISO-BMFF HEIC/HEIF still image
// (ftyp-бренды heic/heix/hevc/hevx/mif1/msf1).
func IsHEIC(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	switch string(data[8:12]) {
	case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		return true
	}
	return false
}

// NeedsTranscode reports, кодек, который декодируют
// не все браузеры, и его нужно перекодировать в JPEG.
func NeedsTranscode(data []byte) bool {
	return IsJXL(data) || IsHEIC(data)
}

// JXLToJPEG декодирует JPEG XL и перекодирует в JPEG. Чистый Go
// (github.com/gen2brain/jxl), без CGO/WASM; обложка типичного размера
// декодируется за десятки миллисекунд.
func JXLToJPEG(data []byte) ([]byte, error) {
	image, err := jxl.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode JXL: %w", err)
	}
	return encodeJPEG(image)
}

// HEICToJPEG декодирует HEIC/HEIF (чистый Go, github.com/pschlump/heif-go,
// порт heic-rs) и перекодирует в JPEG. HEIC нативно декодирует только
// Safari, остальным браузерам отдаём JPEG.
func HEICToJPEG(data []byte) ([]byte, error) {
	image, err := goheif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode HEIC: %w", err)
	}
	return encodeJPEG(image)
}

// TranscodeToJPEG перекодирует JXL/HEIC в JPEG по magic bytes. Данные
// иных форматов возвращаются без изменений.
func TranscodeToJPEG(data []byte) ([]byte, error) {
	switch {
	case IsJXL(data):
		return JXLToJPEG(data)
	case IsHEIC(data):
		return HEICToJPEG(data)
	default:
		return data, nil
	}
}

// encodeJPEG перекодирует image.Image в JPEG заданного качества.
func encodeJPEG(img image.Image) ([]byte, error) {
	var output bytes.Buffer
	if err := jpeg.Encode(&output, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("encode JPEG: %w", err)
	}
	return output.Bytes(), nil
}
