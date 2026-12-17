package reading

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
)

// fakeStore — минимальная реализация Store для тестов валидации сервиса:
// запоминает вход и возвращает заготовленные результаты.
type fakeStore struct {
	savedProgress Progress
	saveResult    SaveProgressResult
	markChange    MarkChange
	events        EventPage
	pageRequest   PageRequest
}

func (store *fakeStore) SaveProgress(_ context.Context, _ uuid.UUID, progress Progress, _ time.Duration, _ time.Time) (SaveProgressResult, error) {
	store.savedProgress = progress
	if store.saveResult.Progress.FileID == uuid.Nil {
		store.saveResult.Progress = progress
	}
	return store.saveResult, nil
}

func (store *fakeStore) GetProgress(context.Context, uuid.UUID, uuid.UUID) (Progress, error) {
	return Progress{}, ErrProgressNotFound
}

func (store *fakeStore) ListProgressByPublication(context.Context, uuid.UUID, uuid.UUID) ([]Progress, error) {
	return nil, nil
}

func (store *fakeStore) DeleteProgress(context.Context, uuid.UUID, uuid.UUID) (MarkChange, error) {
	return store.markChange, nil
}

func (store *fakeStore) DeleteProgressAt(_ context.Context, _ uuid.UUID, input DeleteProgressInput, _ hlc.Timestamp, _ time.Time) (DeleteProgressResult, error) {
	return DeleteProgressResult{
		Progress:    Progress{FileID: input.FileID},
		Applied:     true,
		MarkChanged: store.markChange.MarkChanged,
	}, nil
}

func (store *fakeStore) ListContinue(_ context.Context, _ uuid.UUID, page PageRequest) (ProgressPage, error) {
	store.pageRequest = page
	return ProgressPage{}, nil
}

func (store *fakeStore) LastProgressByPublications(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]Progress, error) {
	return nil, nil
}

func (store *fakeStore) SetStatus(_ context.Context, _ uuid.UUID, record StatusRecord) (MarkChange, error) {
	return MarkChange{MarkChanged: record.Status == StatusDone, PublicationID: record.PublicationID}, nil
}

func (store *fakeStore) GetStatus(context.Context, uuid.UUID, uuid.UUID) (StatusRecord, error) {
	return StatusRecord{}, ErrStatusNotFound
}

func (store *fakeStore) ListStatuses(_ context.Context, _ uuid.UUID, _ Status, page PageRequest) (StatusPage, error) {
	store.pageRequest = page
	return StatusPage{}, nil
}

func (store *fakeStore) ListEvents(_ context.Context, _ uuid.UUID, page PageRequest) (EventPage, error) {
	store.pageRequest = page
	return store.events, nil
}

func (store *fakeStore) ReadSet(context.Context, uuid.UUID) (map[uuid.UUID]struct{}, error) {
	return nil, nil
}

func (store *fakeStore) ReadUsersByPublications(context.Context, []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	return nil, nil
}

func (store *fakeStore) ReadStatusSets(context.Context, uuid.UUID) (map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, error) {
	return nil, nil, nil, nil
}

func (store *fakeStore) ReadStatusUsersByPublications(context.Context, []uuid.UUID) (map[uuid.UUID]StatusUsers, error) {
	return nil, nil
}

// fakeNotifier фиксирует уведомления об изменении read_marks.
type fakeNotifier struct {
	publications []uuid.UUID
}

func (notifier *fakeNotifier) ReadUsersChanged(_ context.Context, publicationID uuid.UUID) {
	notifier.publications = append(notifier.publications, publicationID)
}

func validProgressInput() ProgressInput {
	return ProgressInput{
		FileID:        uuid.Must(uuid.NewV7()),
		PublicationID: uuid.Must(uuid.NewV7()),
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2!/4"}`),
		Fraction:      0.5,
	}
}

func TestPutProgressValidation(t *testing.T) {
	t.Parallel()
	service := NewService(&fakeStore{}, nil, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())

	cases := []struct {
		name   string
		mutate func(*ProgressInput)
	}{
		{"empty fileId", func(in *ProgressInput) { in.FileID = uuid.Nil }},
		{"empty publicationId", func(in *ProgressInput) { in.PublicationID = uuid.Nil }},
		{"empty locator", func(in *ProgressInput) { in.Locator = nil }},
		{"locator not json", func(in *ProgressInput) { in.Locator = json.RawMessage(`cfi`) }},
		{"locator without type", func(in *ProgressInput) { in.Locator = json.RawMessage(`{"cfi":"/6"}`) }},
		{"oversized locator", func(in *ProgressInput) {
			padding := make([]byte, MaxLocatorSize)
			for index := range padding {
				padding[index] = 'x'
			}
			in.Locator = json.RawMessage(`{"type":"cfi","pad":"` + string(padding) + `"}`)
		}},
		{"fraction below zero", func(in *ProgressInput) { in.Fraction = -0.1 }},
		{"fraction above one", func(in *ProgressInput) { in.Fraction = 1.1 }},
		{"oversized deviceId", func(in *ProgressInput) {
			device := make([]byte, maxDeviceIDLength+1)
			for index := range device {
				device[index] = 'd'
			}
			in.DeviceID = string(device)
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			input := validProgressInput()
			testCase.mutate(&input)
			if _, _, err := service.PutProgress(ctx, userID, input); err == nil {
				t.Fatal("PutProgress() error = nil, want validation error")
			} else if _, ok := err.(ValidationError); !ok {
				t.Fatalf("PutProgress() error = %T, want ValidationError", err)
			}
		})
	}
}

func TestPutProgressNotifiesOnMarkChange(t *testing.T) {
	t.Parallel()
	store := &fakeStore{saveResult: SaveProgressResult{MarkChanged: true, Applied: true}}
	notifier := &fakeNotifier{}
	service := NewService(store, nil, notifier, time.Minute)

	input := validProgressInput()
	if _, _, err := service.PutProgress(context.Background(), uuid.Must(uuid.NewV7()), input); err != nil {
		t.Fatalf("PutProgress() error = %v", err)
	}
	if len(notifier.publications) != 1 || notifier.publications[0] != input.PublicationID {
		t.Fatalf("notifications = %v, want publication %s", notifier.publications, input.PublicationID)
	}
}

func TestPutStatusValidationAndNone(t *testing.T) {
	t.Parallel()
	service := NewService(&fakeStore{}, nil, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())

	if _, err := service.PutStatus(ctx, userID, StatusInput{PublicationID: publicationID, Status: "bogus"}); err == nil {
		t.Fatal("PutStatus(bogus) error = nil, want validation error")
	}

	record, err := service.PutStatus(ctx, userID, StatusInput{PublicationID: publicationID, Status: StatusNone})
	if err != nil {
		t.Fatalf("PutStatus(none) error = %v", err)
	}
	if record.Status != StatusNone {
		t.Fatalf("none status record = %+v", record)
	}

	record, err = service.PutStatus(ctx, userID, StatusInput{PublicationID: publicationID, Status: StatusDone})
	if err != nil {
		t.Fatalf("PutStatus(done) error = %v", err)
	}
	if record.Status != StatusDone || record.UpdatedAt.IsZero() {
		t.Fatalf("done status record = %+v", record)
	}
}

func TestPageRequestValidation(t *testing.T) {
	t.Parallel()
	service := NewService(&fakeStore{}, nil, nil, time.Minute)
	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())

	if _, err := service.ListEvents(ctx, userID, PageRequest{Page: 2, Cursor: "abc"}); err == nil {
		t.Fatal("ListEvents(page+cursor) error = nil, want validation error")
	}
	if _, err := service.ListStatuses(ctx, userID, StatusNone, PageRequest{}); err == nil {
		t.Fatal("ListStatuses(none) error = nil, want validation error")
	}
	if _, err := service.ListContinue(ctx, userID, PageRequest{PageSize: MaxPageSize + 1}); err == nil {
		t.Fatal("ListContinue(oversized pageSize) error = nil, want validation error")
	}
}

func TestDeleteProgressNotifiesOnMarkChange(t *testing.T) {
	t.Parallel()
	publicationID := uuid.Must(uuid.NewV7())
	store := &fakeStore{markChange: MarkChange{MarkChanged: true, PublicationID: publicationID}}
	notifier := &fakeNotifier{}
	service := NewService(store, nil, notifier, time.Minute)

	if err := service.DeleteProgress(context.Background(), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())); err != nil {
		t.Fatalf("DeleteProgress() error = %v", err)
	}
	if len(notifier.publications) != 1 || notifier.publications[0] != publicationID {
		t.Fatalf("notifications = %v, want publication %s", notifier.publications, publicationID)
	}
}
