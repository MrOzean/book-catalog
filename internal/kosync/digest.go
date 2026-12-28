// Package kosync — протокол синхронизации прогресса KOSync v1 (KOReader),
// дайджесты документов и мост с веб-прогрессом чтения.
package kosync

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"path"
	"strings"
)

// partialMD5Offsets — смещения 12 сэмплов по 1024 байта из KOReader
// util.partialMD5: цикл i = -1..10 со смещением bit.lshift(1024, 2*i) в LuaJIT.
// Для i = -1 сдвиг -2 маскируется 31-ю битами в 30, и (1024 << 30) по модулю
// 2^32 даёт ровно 0 (проверено golden-векторами KOReader, а не сдвигом в 256).
var partialMD5Offsets = [12]int64{
	0, 1024, 4096, 16384, 65536, 262144,
	1048576, 4194304, 16777216, 67108864, 268435456, 1073741824,
}

// partialMD5Window — размер одного сэмпла partialMD5.
const partialMD5Window = 1024

// PartialMD5Sampler — io.Writer, вычисляющий partialMD5 потока байтов без
// seek. Можно включать в io.MultiWriter рядом с контентным хэшером enrich:
// дополнительных чтений файла и распаковок архива не требуется.
// Окна не пересекаются (первые два соседние: [0,1024) и [1024,2048), остальные
// с запасом), поэтому курсор nextWindow движется только вперёд. Пропуск
// сэмплов за концом потока эквивалентен break в Lua: запись пустой строки в
// MD5 не меняет состояние хэша.
type PartialMD5Sampler struct {
	hash      hash.Hash
	pos       int64
	nextIndex int
}

// NewPartialMD5Sampler создаёт пустой потоковый сэмплер partialMD5.
func NewPartialMD5Sampler() *PartialMD5Sampler {
	return &PartialMD5Sampler{hash: md5.New()}
}

// Write принимает очередную порцию последовательного потока. Всегда принимает
// все байты и не возвращает ошибок, чтобы быть совместимым с io.MultiWriter.
func (s *PartialMD5Sampler) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	chunkStart := s.pos
	chunkEnd := chunkStart + int64(len(p))
	s.pos = chunkEnd

	for k := s.nextIndex; k < len(partialMD5Offsets); k++ {
		start := partialMD5Offsets[k]
		if start >= chunkEnd {
			s.nextIndex = k
			return len(p), nil
		}
		end := start + partialMD5Window
		lo := start
		if lo < chunkStart {
			lo = chunkStart
		}
		hi := end
		if hi > chunkEnd {
			hi = chunkEnd
		}
		if hi > lo {
			_, _ = s.hash.Write(p[lo-chunkStart : hi-chunkStart])
		}
		if chunkEnd < end {
			// Порция закончилась внутри текущего окна — следующая продолжит его.
			s.nextIndex = k
			return len(p), nil
		}
		s.nextIndex = k + 1
	}
	return len(p), nil
}

// Hex возвращает lowercase hex MD5 от собранных сэмплов.
func (s *PartialMD5Sampler) Hex() string {
	return hex.EncodeToString(s.hash.Sum(nil))
}

// PartialMD5 читает поток до конца и возвращает lowercase hex partialMD5.
func PartialMD5(reader io.Reader) (string, error) {
	sampler := NewPartialMD5Sampler()
	buffer := make([]byte, 64*1024)
	if _, err := io.CopyBuffer(sampler, reader, buffer); err != nil {
		return "", err
	}
	return sampler.Hex(), nil
}

// PartialMD5ReaderAt вычисляет partialMD5 по ReaderAt через прямые чтения
// только 12 окон — вместо чтения всего файла читается максимум 12 КиБ.
func PartialMD5ReaderAt(ra io.ReaderAt, size int64) (string, error) {
	if size <= 0 {
		sum := md5.Sum(nil)
		return hex.EncodeToString(sum[:]), nil
	}
	h := md5.New()
	buffer := make([]byte, partialMD5Window)
	for _, offset := range partialMD5Offsets {
		if offset >= size {
			break
		}
		n := int64(partialMD5Window)
		if offset+n > size {
			n = size - offset
		}
		m, err := ra.ReadAt(buffer[:int(n)], offset)
		if m > 0 {
			_, _ = h.Write(buffer[:m])
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if int64(m) < n {
			break
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FilenameMD5 — digest для режима KOReader checksum_method = FILENAME:
// обычный MD5 базового имени файла (каталог отбрасывается, разделители "/"
// или "\\" нормализуются к "/" перед взятием basename).
func FilenameMD5(fileName string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(fileName), "\\", "/"))
	if base == "." || base == "/" {
		base = ""
	}
	sum := md5.Sum([]byte(base))
	return hex.EncodeToString(sum[:])
}

// MD5Hex — lowercase hex MD5 произвольной строки (ключ x-auth-key KOReader
// для заданного открытого пароля).
func MD5Hex(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}
