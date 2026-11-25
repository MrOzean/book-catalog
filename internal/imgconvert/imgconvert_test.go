package imgconvert

import (
	"bytes"
	"testing"
)

func TestIsJXL(t *testing.T) {
	t.Parallel()

	if !IsJXL([]byte{0xff, 0x0a, 0x00}) {
		t.Error("JXL magic not detected")
	}
	if IsJXL([]byte{0xff, 0xd8, 0xff}) {
		t.Error("JPEG misparsed as JXL")
	}
	if IsJXL([]byte{0xff}) {
		t.Error("single byte must not panic or match")
	}
}

func TestIsHEIC(t *testing.T) {
	t.Parallel()

	heic := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c'}, make([]byte, 8)...)
	if !IsHEIC(heic) {
		t.Error("HEIC ftyp not detected")
	}
	avif := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f'}, make([]byte, 8)...)
	if IsHEIC(avif) {
		t.Error("AVIF must not be treated as HEIC")
	}
	if NeedsTranscode(avif) {
		t.Error("AVIF must not need transcode: browsers decode it natively")
	}
	if !NeedsTranscode(heic) || !NeedsTranscode([]byte{0xff, 0x0a, 0x00}) {
		t.Error("JXL/HEIC must need transcode")
	}
	if NeedsTranscode([]byte{0xff, 0xd8, 0xff, 0xe0}) {
		t.Error("JPEG must not need transcode")
	}
}

func TestTranscodeToJPEGRejectsGarbage(t *testing.T) {
	t.Parallel()

	// Корректные magic bytes, но битое содержимое: ошибка декодера
	// прокидывается вызывающему коду (тот решает: пропустить/оставить).
	fakeHEIC := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c'}, bytes.Repeat([]byte{0x42}, 64)...)
	if _, err := TranscodeToJPEG(fakeHEIC); err == nil {
		t.Error("garbage HEIC: error expected")
	}
	// Прочие форматы проходят без изменений.
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x41}
	out, err := TranscodeToJPEG(jpeg)
	if err != nil {
		t.Fatalf("JPEG passthrough: %v", err)
	}
	if !bytes.Equal(out, jpeg) {
		t.Error("JPEG data modified by passthrough")
	}
}
