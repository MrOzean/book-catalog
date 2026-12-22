package httpserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// TestGetNextInSeries проверяет endpoint «следующий том серии»: 200 с
// публикацией, 204 без тела при отсутствии следующего тома, 400/404 на
// кривые входные данные.
func TestGetNextInSeries(t *testing.T) {
	t.Parallel()

	nextID := uuid.Must(uuid.NewV7())
	cases := []struct {
		name       string
		query      string
		importer   *fakeImporter
		wantStatus int
	}{
		{
			name:  "next found",
			query: "?id=" + uuid.Must(uuid.NewV7()).String(),
			importer: &fakeImporter{nextPublication: catalog.Publication{
				ID:           nextID,
				Title:        "Том 2",
				SeriesName:   "Серия",
				SeriesNumber: "2",
			}},
			wantStatus: http.StatusOK,
		},
		{
			name:       "no next",
			query:      "?id=" + uuid.Must(uuid.NewV7()).String(),
			importer:   &fakeImporter{},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "missing id",
			query:      "",
			importer:   &fakeImporter{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid uuid",
			query:      "?id=not-a-uuid",
			importer:   &fakeImporter{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "publication not found",
			query:      "?id=" + uuid.Must(uuid.NewV7()).String(),
			importer:   &fakeImporter{nextErr: catalog.ErrPublicationNotFound},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unexpected error",
			query:      "?id=" + uuid.Must(uuid.NewV7()).String(),
			importer:   &fakeImporter{nextErr: errors.New("database unavailable")},
			wantStatus: http.StatusInternalServerError,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			handler := New(testLogger(), Dependencies{Importer: tc.importer}).Handler()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/next-in-series"+tc.query, nil)
			handler.ServeHTTP(response, request)
			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", response.Code, tc.wantStatus, response.Body.String())
			}
		})
	}
}
