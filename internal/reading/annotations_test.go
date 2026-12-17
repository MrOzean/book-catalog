package reading

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fakeAnnotationStore — минимальная реализация AnnotationStore для тестов
// валидации сервиса: запоминает вход.
type fakeAnnotationStore struct {
	created Annotation
	patch   AnnotationPatch
	page    PageRequest
}

func (store *fakeAnnotationStore) GetAnnotation(context.Context, uuid.UUID, uuid.UUID) (Annotation, error) {
	return Annotation{}, ErrAnnotationNotFound
}

func (store *fakeAnnotationStore) CreateAnnotation(_ context.Context, _ uuid.UUID, annotation Annotation) (Annotation, error) {
	store.created = annotation
	annotation.ID = uuid.Must(uuid.NewV7())
	return annotation, nil
}

func (store *fakeAnnotationStore) UpdateAnnotation(_ context.Context, _, annotationID uuid.UUID, patch AnnotationPatch, _ time.Time) (Annotation, error) {
	store.patch = patch
	return Annotation{ID: annotationID}, nil
}

func (store *fakeAnnotationStore) DeleteAnnotation(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return nil
}

func (store *fakeAnnotationStore) ListAnnotations(_ context.Context, _, _ uuid.UUID, page PageRequest) (AnnotationPage, error) {
	store.page = page
	return AnnotationPage{}, nil
}

func validAnnotationInput() AnnotationInput {
	return AnnotationInput{
		FileID:        uuid.Must(uuid.NewV7()),
		PublicationID: uuid.Must(uuid.NewV7()),
		Kind:          AnnotationHighlight,
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2!/4,/1:0,/3:10"}`),
		Color:         "#FFCC00",
		Excerpt:       "выделенный фрагмент",
	}
}

func TestCreateAnnotationValidation(t *testing.T) {
	t.Parallel()
	store := &fakeAnnotationStore{}
	service := NewService(&fakeStore{}, store, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())

	cases := []struct {
		name   string
		mutate func(*AnnotationInput)
	}{
		{"empty fileId", func(in *AnnotationInput) { in.FileID = uuid.Nil }},
		{"empty publicationId", func(in *AnnotationInput) { in.PublicationID = uuid.Nil }},
		{"bogus kind", func(in *AnnotationInput) { in.Kind = "scribble" }},
		{"empty locator", func(in *AnnotationInput) { in.Locator = nil }},
		{"locator without type", func(in *AnnotationInput) { in.Locator = json.RawMessage(`{"cfi":"/6"}`) }},
		{"color not hex", func(in *AnnotationInput) { in.Color = "yellow" }},
		{"color with css injection", func(in *AnnotationInput) { in.Color = "#fff;fill:url(evil)" }},
		{"oversized excerpt", func(in *AnnotationInput) { in.Excerpt = strings.Repeat("ё", MaxExcerptSize+1) }},
		{"oversized body", func(in *AnnotationInput) {
			in.Kind = AnnotationNote
			in.Body = strings.Repeat("я", MaxAnnotationBodySize+1)
		}},
		{"bookmark with color", func(in *AnnotationInput) { in.Kind = AnnotationBookmark }},
		{"bookmark with body", func(in *AnnotationInput) {
			in.Kind = AnnotationBookmark
			in.Color = ""
			in.Body = "метка"
		}},
		{"highlight with body", func(in *AnnotationInput) { in.Body = "комментарий" }},
		{"note without body", func(in *AnnotationInput) { in.Kind = AnnotationNote }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			input := validAnnotationInput()
			testCase.mutate(&input)
			if _, err := service.CreateAnnotation(ctx, userID, input); err == nil {
				t.Fatal("CreateAnnotation() error = nil, want validation error")
			} else if _, ok := err.(ValidationError); !ok {
				t.Fatalf("CreateAnnotation() error = %T, want ValidationError", err)
			}
		})
	}
}

func TestCreateAnnotationNormalization(t *testing.T) {
	t.Parallel()
	store := &fakeAnnotationStore{}
	service := NewService(&fakeStore{}, store, nil, time.Minute)

	input := validAnnotationInput()
	input.Kind = " Highlight "
	input.Color = "#FFCC00"
	annotation, err := service.CreateAnnotation(context.Background(), uuid.Must(uuid.NewV7()), input)
	if err != nil {
		t.Fatalf("CreateAnnotation() error = %v", err)
	}
	if annotation.Kind != AnnotationHighlight {
		t.Fatalf("kind = %q, want нормализация в highlight", annotation.Kind)
	}
	// Цвет хранится в нижнем регистре — сравнение и отрисовка детерминированы.
	if annotation.Color != "#ffcc00" {
		t.Fatalf("color = %q, want #ffcc00", annotation.Color)
	}
	if annotation.CreatedAt.IsZero() || !annotation.CreatedAt.Equal(annotation.UpdatedAt) {
		t.Fatalf("timestamps = %v / %v, want серверное «сейчас»", annotation.CreatedAt, annotation.UpdatedAt)
	}
}

func TestUpdateAnnotationValidation(t *testing.T) {
	t.Parallel()
	store := &fakeAnnotationStore{}
	service := NewService(&fakeStore{}, store, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())
	annotationID := uuid.Must(uuid.NewV7())

	if _, err := service.UpdateAnnotation(ctx, userID, uuid.Nil, AnnotationPatch{}); err == nil {
		t.Fatal("UpdateAnnotation(nil id) error = nil, want validation error")
	}
	if _, err := service.UpdateAnnotation(ctx, userID, annotationID, AnnotationPatch{}); err == nil {
		t.Fatal("UpdateAnnotation(empty patch) error = nil, want validation error")
	}
	badColor := "red"
	if _, err := service.UpdateAnnotation(ctx, userID, annotationID, AnnotationPatch{Color: &badColor}); err == nil {
		t.Fatal("UpdateAnnotation(bad color) error = nil, want validation error")
	}

	color := "#00FF00"
	body := "  новая мысль  "
	if _, err := service.UpdateAnnotation(ctx, userID, annotationID, AnnotationPatch{Color: &color, Body: &body}); err != nil {
		t.Fatalf("UpdateAnnotation() error = %v", err)
	}
	if store.patch.Color == nil || *store.patch.Color != "#00ff00" {
		t.Fatalf("patch color = %v, want #00ff00", store.patch.Color)
	}
	if store.patch.Body == nil || *store.patch.Body != "новая мысль" {
		t.Fatalf("patch body = %v, want триммированный текст", store.patch.Body)
	}
}

func TestListAnnotationsValidation(t *testing.T) {
	t.Parallel()
	service := NewService(&fakeStore{}, &fakeAnnotationStore{}, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())

	if _, err := service.ListAnnotations(ctx, userID, uuid.Nil, PageRequest{}); err == nil {
		t.Fatal("ListAnnotations(nil file) error = nil, want validation error")
	}
	if _, err := service.ListAnnotations(ctx, userID, uuid.Must(uuid.NewV7()), PageRequest{Page: 1, Cursor: "abc"}); err == nil {
		t.Fatal("ListAnnotations(page+cursor) error = nil, want validation error")
	}
}
