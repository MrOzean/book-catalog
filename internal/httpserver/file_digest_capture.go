package httpserver

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/kosync"
)

// Горячий расчёт дайджеста KOSync на лету при скачивании файла: перехватываем
// тело HTTP-ответа и прогоняем его через PartialMD5Sampler параллельно с
// отправкой клиенту. Клиенту уходят те же байты без изменений, диск и архивы
// повторно не читаются, MD5 обновляется только для 12 окон (≤12 КиБ суммарно).
// Сохраняется в media_file_digests фоновой записью после отдачи.
//
// Считаем дайджест ТОЛЬКО для полного тела ответа (status 200, не HEAD, без
// Range и с числом записанных байтов == Content-Length): иначе дайджест от
// куска файла или усечённой по обрыву соединения отдачи дал бы ложное
// сопоставление в каталоге.

type fileDigestCapture struct {
	http.ResponseWriter
	sampler     *kosync.PartialMD5Sampler
	status      int
	wroteHeader bool
	bytes       int64
	expectedLen int64
	hasExpected bool
	eligible    bool
}

func wrapFileDigestCapture(w http.ResponseWriter, r *http.Request) *fileDigestCapture {
	eligible := r.Method != http.MethodHead && r.Header.Get("Range") == ""
	return &fileDigestCapture{
		ResponseWriter: w,
		status:         http.StatusOK,
		eligible:       eligible,
	}
}

// Unwrap позволяет http.ResponseController / net/http найти исходный writer.
func (c *fileDigestCapture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *fileDigestCapture) WriteHeader(status int) {
	if !c.wroteHeader {
		c.wroteHeader = true
		c.status = status
		if status != http.StatusOK {
			c.eligible = false
		}
		if raw := c.Header().Get("Content-Length"); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				c.expectedLen = n
				c.hasExpected = true
			}
		}
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *fileDigestCapture) Write(p []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if c.eligible {
		if c.sampler == nil {
			c.sampler = kosync.NewPartialMD5Sampler()
		}
		_, _ = c.sampler.Write(p)
		c.bytes += int64(len(p))
	}
	return c.ResponseWriter.Write(p)
}

// digest возвращает partialMD5 тела, только если ушло ровно полное тело 200 OK.
func (c *fileDigestCapture) digest() (string, bool) {
	if !c.eligible || c.status != http.StatusOK || c.sampler == nil || c.bytes == 0 {
		return "", false
	}
	if c.hasExpected && c.expectedLen != c.bytes {
		return "", false
	}
	return c.sampler.Hex(), true
}

// recordCapturedFileDigest запускает фоновую запись вычисленного дайджеста
// (если мост KOSync включён и ответ был полным).
func (s *Server) recordCapturedFileDigest(capture *fileDigestCapture, fileID uuid.UUID, convertTo string) {
	if s.deps.KOSync == nil || capture == nil {
		return
	}
	digest, ok := capture.digest()
	if !ok {
		return
	}
	kind := catalog.DigestKindPartial
	if convertTo == "fb2" {
		kind = catalog.DigestKindPartialFB2
	}
	s.deps.KOSync.RecordServedFileAsync(fileID, kind, digest)
}
