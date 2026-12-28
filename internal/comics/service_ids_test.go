package comics

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type seriesByIDRepo struct {
	fakeComicRepo
	byID       map[uuid.UUID]catalog.ComicSeries
	seriesErr  error
	issuesErr  error
	gotIssueID uuid.UUID
}

func (r seriesByIDRepo) ListComicSeriesByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error) {
	// Возвращаем в обратном порядке, чтобы проверить восстановление порядка сервисом.
	out := make([]catalog.ComicSeries, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if s, ok := r.byID[ids[i]]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r seriesByIDRepo) GetComicSeries(_ context.Context, id uuid.UUID) (catalog.ComicSeries, error) {
	if r.seriesErr != nil {
		return catalog.ComicSeries{}, r.seriesErr
	}
	if s, ok := r.byID[id]; ok {
		return s, nil
	}
	return catalog.ComicSeries{}, catalog.ErrSeriesNotFound
}

func (r seriesByIDRepo) ListComicSeriesIssues(_ context.Context, id uuid.UUID) ([]catalog.Publication, error) {
	if r.issuesErr != nil {
		return nil, r.issuesErr
	}
	return []catalog.Publication{{ID: uuid.New(), Title: id.String()}}, nil
}

func TestListSeriesByIDsAndListSeriesIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s1 := catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), Name: "One"}
	s2 := catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), Name: "Two"}
	s3 := catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), Name: "Three"}
	repo := seriesByIDRepo{byID: map[uuid.UUID]catalog.ComicSeries{s1.ID: s1, s2.ID: s2, s3.ID: s3}}
	svc := NewService(repo, nil, nil)

	got, err := svc.ListSeriesByIDs(ctx, []uuid.UUID{s2.ID, s1.ID, s2.ID, uuid.New(), s3.ID})
	if err != nil || len(got) != 3 || got[0].ID != s2.ID || got[1].ID != s1.ID || got[2].ID != s3.ID {
		t.Fatalf("ListSeriesByIDs = %+v err=%v, want [s2 s1 s3]", got, err)
	}
	empty, err := svc.ListSeriesByIDs(ctx, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("ListSeriesByIDs(nil) = %#v err=%v, want non-nil empty", empty, err)
	}

	issues, err := svc.ListSeriesIssues(ctx, s1.ID)
	if err != nil || len(issues) != 1 {
		t.Fatalf("ListSeriesIssues found = %+v err=%v", issues, err)
	}
	if _, err := svc.ListSeriesIssues(ctx, uuid.New()); !errors.Is(err, catalog.ErrSeriesNotFound) {
		t.Fatalf("ListSeriesIssues missing err = %v, want ErrSeriesNotFound", err)
	}
}
