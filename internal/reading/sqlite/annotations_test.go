package readingsqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
)

// testAnnotation собирает выделение с дефолтным локатором.
func testAnnotation(fileID, publicationID uuid.UUID, kind reading.AnnotationKind) reading.Annotation {
	now := time.Now().UTC()
	return reading.Annotation{
		FileID:        fileID,
		PublicationID: publicationID,
		Kind:          kind,
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2!/4,/1:0,/3:10"}`),
		Color:         "#ffcc00",
		Excerpt:       "выделенный фрагмент",
		CreatedAt:     now,
		UpdatedAt:     now,
		DeviceID:      "device-a",
	}
}

func TestAnnotationCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())

	created, err := store.CreateAnnotation(ctx, userID, testAnnotation(fileID, publicationID, reading.AnnotationHighlight))
	if err != nil {
		t.Fatalf("CreateAnnotation() error = %v", err)
	}
	if created.ID == uuid.Nil || created.Version != 1 {
		t.Fatalf("created annotation = id %s version %d, want uuidv7/1", created.ID, created.Version)
	}

	// Правка цвета: версия инкрементируется, остальное на месте.
	newColor := "#00ff00"
	updated, err := store.UpdateAnnotation(ctx, userID, created.ID, reading.AnnotationPatch{
		Color:    &newColor,
		DeviceID: "device-b",
	}, time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatalf("UpdateAnnotation() error = %v", err)
	}
	if updated.Color != newColor || updated.Version != 2 || updated.DeviceID != "device-b" {
		t.Fatalf("updated annotation = color %q version %d device %q", updated.Color, updated.Version, updated.DeviceID)
	}
	if updated.Excerpt != created.Excerpt || string(updated.Locator) != string(created.Locator) {
		t.Fatalf("update touched immutable fields: %+v", updated)
	}

	// Заметка: текст правится, пустым быть не может.
	note, err := store.CreateAnnotation(ctx, userID, reading.Annotation{
		FileID: fileID, PublicationID: publicationID, Kind: reading.AnnotationNote,
		Locator: json.RawMessage(`{"type":"cfi","cfi":"/6/4"}`), Body: "первая мысль",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateAnnotation(note) error = %v", err)
	}
	empty := ""
	if _, err := store.UpdateAnnotation(ctx, userID, note.ID, reading.AnnotationPatch{Body: &empty}, time.Now().UTC()); err == nil {
		t.Fatal("UpdateAnnotation(empty note body) error = nil, want validation error")
	} else {
		var validationErr reading.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("UpdateAnnotation(empty body) error = %T, want ValidationError", err)
		}
	}
	// Добавление текста к выделению превращает его в заметку, сохраняя цвет.
	noteText := "мысль к выделению"
	upgraded, err := store.UpdateAnnotation(ctx, userID, created.ID, reading.AnnotationPatch{Body: &noteText}, time.Now().UTC())
	if err != nil {
		t.Fatalf("UpdateAnnotation(body on highlight) error = %v", err)
	}
	if upgraded.Kind != reading.AnnotationNote || upgraded.Body != noteText || upgraded.Color != newColor {
		t.Fatalf("upgraded annotation = kind %q body %q color %q, want note with color", upgraded.Kind, upgraded.Body, upgraded.Color)
	}
	// Закладке ни текст, ни цвет не положены.
	bookmark, err := store.CreateAnnotation(ctx, userID, reading.Annotation{
		FileID: fileID, PublicationID: publicationID, Kind: reading.AnnotationBookmark,
		Locator:   json.RawMessage(`{"type":"cfi","cfi":"/6/8"}`),
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateAnnotation(bookmark) error = %v", err)
	}
	if _, err := store.UpdateAnnotation(ctx, userID, bookmark.ID, reading.AnnotationPatch{Color: &newColor}, time.Now().UTC()); err == nil {
		t.Fatal("UpdateAnnotation(color on bookmark) error = nil, want validation error")
	}
	if _, err := store.UpdateAnnotation(ctx, userID, bookmark.ID, reading.AnnotationPatch{Body: &noteText}, time.Now().UTC()); err == nil {
		t.Fatal("UpdateAnnotation(body on bookmark) error = nil, want validation error")
	}

	// Удаление; повторное — ErrAnnotationNotFound.
	if err := store.DeleteAnnotation(ctx, userID, created.ID, time.Now().UTC()); err != nil {
		t.Fatalf("DeleteAnnotation() error = %v", err)
	}
	if err := store.DeleteAnnotation(ctx, userID, created.ID, time.Now().UTC()); !errors.Is(err, reading.ErrAnnotationNotFound) {
		t.Fatalf("DeleteAnnotation(twice) error = %v, want ErrAnnotationNotFound", err)
	}
	if _, err := store.UpdateAnnotation(ctx, userID, created.ID, reading.AnnotationPatch{Color: &newColor}, time.Now().UTC()); !errors.Is(err, reading.ErrAnnotationNotFound) {
		t.Fatalf("UpdateAnnotation(deleted) error = %v, want ErrAnnotationNotFound", err)
	}
}

func TestAnnotationListPaginationAndIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)

	userID := uuid.Must(uuid.NewV7())
	otherID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())

	base := time.Now().UTC().Truncate(time.Millisecond)
	const total = 5
	for index := 0; index < total; index++ {
		annotation := testAnnotation(fileID, publicationID, reading.AnnotationHighlight)
		annotation.CreatedAt = base.Add(time.Duration(index) * time.Second)
		annotation.UpdatedAt = annotation.CreatedAt
		annotation.Excerpt = fmt.Sprintf("фрагмент %d", index)
		if _, err := store.CreateAnnotation(ctx, userID, annotation); err != nil {
			t.Fatalf("CreateAnnotation(%d) error = %v", index, err)
		}
	}

	// Page-режим: total и порядок создания.
	page, err := store.ListAnnotations(ctx, userID, fileID, reading.PageRequest{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("ListAnnotations(page) error = %v", err)
	}
	if page.Total != total || !page.HasMore || len(page.Items) != 2 {
		t.Fatalf("page = total %d hasMore %v items %d", page.Total, page.HasMore, len(page.Items))
	}
	if page.Items[0].Excerpt != "фрагмент 0" || page.Items[1].Excerpt != "фрагмент 1" {
		t.Fatalf("page order = %q, %q; want порядок создания", page.Items[0].Excerpt, page.Items[1].Excerpt)
	}

	// Cursor-режим: keyset ASC проходит всю ленту без пропусков и дублей.
	seen := make([]string, 0, total)
	cursor := ""
	for {
		result, err := store.ListAnnotations(ctx, userID, fileID, reading.PageRequest{PageSize: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListAnnotations(cursor) error = %v", err)
		}
		for _, item := range result.Items {
			seen = append(seen, item.Excerpt)
		}
		if !result.HasMore {
			break
		}
		cursor = result.NextCursor
	}
	if len(seen) != total {
		t.Fatalf("cursor walk seen %d items, want %d", len(seen), total)
	}
	for index, excerpt := range seen {
		if excerpt != fmt.Sprintf("фрагмент %d", index) {
			t.Fatalf("cursor walk order[%d] = %q", index, excerpt)
		}
	}

	// Изоляция: другой пользователь не видит и не удаляет чужие аннотации.
	other, err := store.ListAnnotations(ctx, otherID, fileID, reading.PageRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListAnnotations(other) error = %v", err)
	}
	if other.Total != 0 || len(other.Items) != 0 {
		t.Fatalf("other user page = total %d items %d, want пусто", other.Total, len(other.Items))
	}
	foreign, err := store.ListAnnotations(ctx, userID, fileID, reading.PageRequest{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("ListAnnotations(owner) error = %v", err)
	}
	if err := store.DeleteAnnotation(ctx, otherID, foreign.Items[0].ID, time.Now().UTC()); !errors.Is(err, reading.ErrAnnotationNotFound) {
		t.Fatalf("DeleteAnnotation(foreign) error = %v, want ErrAnnotationNotFound", err)
	}
}
