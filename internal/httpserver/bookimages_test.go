package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/bookimages"
	"bookcatalog/internal/content"
)

type fakeBookImages struct {
	refs     []bookimages.ImageRef
	resource content.Cover
	err      error
}

func (fake *fakeBookImages) Index(_ context.Context, _ uuid.UUID) ([]bookimages.ImageRef, error) {
	return fake.refs, fake.err
}

func (fake *fakeBookImages) Resource(_ context.Context, _ uuid.UUID, _ string) (content.Cover, error) {
	return fake.resource, fake.err
}

func TestBookResourcesReturnsIndexWithoutName(t *testing.T) {
	t.Parallel()

	service := &fakeBookImages{refs: []bookimages.ImageRef{{ID: "cover", Num: -1}, {ID: "1", Num: 1}}}
	handler := New(testLogger(), Dependencies{BookImages: service}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/publications/resource?fileId="+fileID.String(), nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var body struct {
		Items []bookimages.ImageRef `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0].ID != "cover" || body.Items[1].Num != 1 {
		t.Errorf("items = %+v", body.Items)
	}
}

func TestBookResourcesReturnsBytesWithName(t *testing.T) {
	t.Parallel()

	service := &fakeBookImages{resource: content.Cover{Data: []byte{0xff, 0xd8}, ContentType: "image/jpeg"}}
	handler := New(testLogger(), Dependencies{BookImages: service}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(
		http.MethodGet, "/api/v1/publications/resource?fileId="+fileID.String()+"&name=cover", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if response.Body.Len() != 2 || response.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("body = %d bytes, content-type = %q", response.Body.Len(), response.Header().Get("Content-Type"))
	}
}

func TestBookResourcesMapsNotFound(t *testing.T) {
	t.Parallel()

	service := &fakeBookImages{err: bookimages.ErrNotFound}
	handler := New(testLogger(), Dependencies{BookImages: service}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(
		http.MethodGet, "/api/v1/publications/resource?fileId="+fileID.String()+"&name=x", nil))

	if response.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", response.Code)
	}
	if !errors.Is(service.err, bookimages.ErrNotFound) {
		t.Errorf("unexpected fake error: %v", service.err)
	}
}

func TestBookResourcesRejectsMissingFileID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{BookImages: &fakeBookImages{}}).Handler()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/publications/resource", nil))
	if response.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", response.Code)
	}
}
