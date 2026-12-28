package kosync_test

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"bookcatalog/internal/kosync"
)

// referencePartialMD5 — независимая реализация эталонного цикла KOReader
// util.partialMD5 через seek по файлу (не потоковый сэмплер): сдвиги считаются
// ровно по правилам LuaJIT (маска счётчика сдвига 31 бит, 32-битный результат).
func referencePartialMD5(t *testing.T, filePath string) string {
	t.Helper()
	file, err := os.Open(filePath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer file.Close()

	hasher := md5.New()
	buffer := make([]byte, 1024)
	for i := -1; i <= 10; i++ {
		shift := uint32(2*i) & 31
		offset := int64(int32(uint32(1024) << shift))
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			t.Fatalf("seek %d: %v", offset, err)
		}
		n, err := io.ReadFull(file, buffer)
		if n == 0 {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			t.Fatalf("read: %v", err)
		}
		_, _ = hasher.Write(buffer[:n])
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func TestPartialMD5MatchesReferenceAcrossSizesAndChunks(t *testing.T) {
	t.Parallel()

	sizes := []int{0, 1, 512, 1023, 1024, 1025, 2048, 2049, 4095, 4096, 4097, 20000, 70000, 300000, 1100000}
	for _, size := range sizes {
		size := size
		t.Run("size="+strconv.Itoa(size), func(t *testing.T) {
			t.Parallel()
			data := make([]byte, size)
			// Детерминированное наполнение без повторяющихся нулевых окон.
			for idx := range data {
				data[idx] = byte((idx*37 + size) % 251)
			}
			filePath := filepath.Join(t.TempDir(), "sample.bin")
			if err := os.WriteFile(filePath, data, 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			want := referencePartialMD5(t, filePath)

			got, err := kosync.PartialMD5(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("PartialMD5() error = %v", err)
			}
			if got != want {
				t.Fatalf("PartialMD5(size=%d) = %s, reference %s", size, got, want)
			}

			// Потоковая подача неравномерными порциями (включая 1 байт и
			// порции, рвущие окна сэмплов посередине).
			sampler := kosync.NewPartialMD5Sampler()
			chunkSizes := []int{1, 7, 513, 1023, 1025, 4097, 33, 65536}
			for offset, step := 0, 0; offset < len(data); step++ {
				end := offset + chunkSizes[step%len(chunkSizes)]
				if end > len(data) {
					end = len(data)
				}
				if _, err := sampler.Write(data[offset:end]); err != nil {
					t.Fatalf("sampler.Write: %v", err)
				}
				offset = end
			}
			if sampler.Hex() != want {
				t.Fatalf("sampler(size=%d) = %s, reference %s", size, sampler.Hex(), want)
			}
		})
	}
}

func TestPartialMD5WindowOffsetsAreExact(t *testing.T) {
	t.Parallel()

	// Файл 2 МиБ нулей: заполняем только предполагаемые окна разными байтами.
	data := make([]byte, 2*1024*1024)
	offsets := []int{0, 1024, 4096, 16384, 65536, 262144, 1048576}
	hasher := md5.New()
	for idx, offset := range offsets {
		for j := 0; j < 1024; j++ {
			data[offset+j] = byte((idx*53 + j*7 + 11) % 256)
		}
		_, _ = hasher.Write(data[offset : offset+1024])
	}
	want := hex.EncodeToString(hasher.Sum(nil))
	got, err := kosync.PartialMD5(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("PartialMD5() error = %v", err)
	}
	if got != want {
		t.Fatalf("PartialMD5() = %s, want %s (окна 0, 1024, 4096...)", got, want)
	}

	// Проверяем, что данные вне окон (например, байт 256 и хвост после 2048)
	// в хэш не попадают.
	copyData := append([]byte(nil), data...)
	// Промежуток (2048, 4096) между первым окном и окном по смещению 4096
	// ни в один сэмпл не входит.
	for i := 2100; i < 2600; i++ {
		copyData[i] = 0xFF
	}
	for i := 300000; i < 300500; i++ {
		copyData[i] = 0xAB
	}
	gotOutside, err := kosync.PartialMD5(bytes.NewReader(copyData))
	if err != nil {
		t.Fatal(err)
	}
	if gotOutside != want {
		t.Fatalf("байты вне окон повлияли на дайджест: %s != %s", gotOutside, want)
	}
}

func TestPartialMD5GoldenVectorsFromLuaJIT(t *testing.T) {
	t.Parallel()

	// Официальные golden vectors vectors/vectors.json (проверены двумя
	// независимыми реализациями: LuaJIT samples.lua и Node check.mjs).
	// patternGenerator: P(n)[i] = (i * 31 + (i >> 8)) mod 256.
	vectors := []struct {
		size   int
		digest string
	}{
		{500, "21f0df72cce9bc7da8dae2512ee5feed"},
		{1024, "f4cd1641040a17288bb6104d9e66bdb5"},
		{1025, "170a888db01c00d8fc3e5d8d84de5838"},
		{2048, "d0e59a0c7b893c3b8d6a9bddbd64e631"},
		{3000, "d0e59a0c7b893c3b8d6a9bddbd64e631"},
		{200000, "1784b150454ef4cf6780ceb94af0386f"},
		{1050000, "0fca5c751677ecbc2dcfe80ea75ace32"},
	}
	for _, v := range vectors {
		data := make([]byte, v.size)
		for i := range data {
			data[i] = byte((i*31 + (i >> 8)) % 256)
		}
		got, err := kosync.PartialMD5(bytes.NewReader(data))
		if err != nil || got != v.digest {
			t.Errorf("size %d: PartialMD5 = %s (err=%v), golden %s", v.size, got, err, v.digest)
		}
	}

	// Разреженный вектор 1 073 742 848 байт (все 12 окон, включая 1 GiB):
	// нули, кроме 16-байтовых десятичных маркеров с ведущими нулями в начале
	// каждого окна. Подаём крупными кусками — память маленькая, тест быстрый.
	const sparseSize = int64(1073742848)
	offsets := []int64{0, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864, 268435456, 1073741824}
	markers := make([]byte, 12*16)
	for idx, off := range offsets {
		copy(markers[idx*16:(idx+1)*16], []byte(fmt.Sprintf("%016d", off)))
	}
	sampler := kosync.NewPartialMD5Sampler()
	chunk := make([]byte, 32*1024*1024) // 32 МиБ нулей, переиспользуется
	for pos := int64(0); pos < sparseSize; {
		end := pos + int64(len(chunk))
		if end > sparseSize {
			end = sparseSize
		}
		n := int(end - pos)
		clear(chunk[:n])
		for idx, off := range offsets {
			if off >= pos && off+16 <= end {
				copy(chunk[off-pos:off+16-pos], markers[idx*16:(idx+1)*16])
			}
		}
		_, _ = sampler.Write(chunk[:n])
		pos = end
	}
	const sparseGolden = "266ff27c24919f4cec96f90f9b3231ca"
	if got := sampler.Hex(); got != sparseGolden {
		t.Errorf("sparse 1GiB PartialMD5 = %s, golden %s", got, sparseGolden)
	}
}

func TestPartialMD5ReaderAtMatchesStream(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, 1, 1024, 1025, 3000, 70000, 2_000_000} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte((i*19 + 7) % 253)
		}
		reader := bytes.NewReader(data)
		got, err := kosync.PartialMD5ReaderAt(reader, int64(len(data)))
		if err != nil {
			t.Fatalf("size %d: PartialMD5ReaderAt error = %v", size, err)
		}
		want, err := kosync.PartialMD5(bytes.NewReader(data))
		if err != nil || got != want {
			t.Errorf("size %d: PartialMD5ReaderAt = %s, PartialMD5 = %s", size, got, want)
		}
	}
}

func TestFilenameMD5AndMD5Hex(t *testing.T) {
	t.Parallel()

	sum := md5.Sum([]byte("Leaves of Grass.epub"))
	want := hex.EncodeToString(sum[:])
	if got := kosync.FilenameMD5("C:\\Books\\Fiction\\Leaves of Grass.epub"); got != want {
		t.Errorf("FilenameMD5 Windows path = %s, want %s", got, want)
	}
	if got := kosync.FilenameMD5("/library/authors/Leaves of Grass.epub"); got != want {
		t.Errorf("FilenameMD5 unix path = %s, want %s", got, want)
	}
	if len(kosync.MD5Hex("secret")) != 32 {
		t.Errorf("MD5Hex length = %d, want 32", len(kosync.MD5Hex("secret")))
	}
}
