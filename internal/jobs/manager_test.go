package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSubmitRunsJobInBackground(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	ran := make(chan struct{}, 1)

	job, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryImport,
		Run: func(ctx context.Context) (any, error) {
			ran <- struct{}{}
			return "done", nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if job.Status != StatusQueued && job.Status != StatusRunning {
		t.Fatalf("status = %q, want queued or running", job.Status)
	}
	if job.ID == uuid.Nil {
		t.Error("job ID is zero")
	}

	<-ran
	final := waitForJob(t, manager, job.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	if final.Result != "done" {
		t.Errorf("result = %v, want done", final.Result)
	}
	if final.StartedAt == nil || final.FinishedAt == nil {
		t.Errorf("timestamps not set: %+v", final)
	}
}

func TestSubmitRecordsFailure(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	job, err := manager.Submit(SubmitOptions{
		Kind:      KindSearchReindex,
		LibraryID: uuid.Must(uuid.NewV7()),
		Run: func(ctx context.Context) (any, error) {
			return nil, errors.New("index locked")
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	final := waitForJob(t, manager, job.ID, 5*time.Second)
	if final.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", final.Status)
	}
	if final.Error != "index locked" {
		t.Errorf("error = %q, want %q", final.Error, "index locked")
	}
}

func TestSubmitRejectsDuplicateActiveKey(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})
	key := "library.import:" + uuid.Must(uuid.NewV7()).String()

	_, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryImport,
		Key:  key,
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	conflicting, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryImport,
		Key:  key,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	})
	if !errors.Is(err, ErrJobAlreadyRunning) {
		t.Fatalf("Submit() error = %v, want ErrJobAlreadyRunning", err)
	}
	if conflicting.Status != StatusRunning && conflicting.Status != StatusQueued {
		t.Errorf("returned job status = %q, want active", conflicting.Status)
	}

	close(release)
}

func TestSubmitRejectsDuplicateByLibraryKey(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	libraryID := uuid.Must(uuid.NewV7())
	release := make(chan struct{})

	_, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		LibraryID: libraryID,
		Key:       "library.import:" + libraryID.String(),
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	conflicting, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		LibraryID: libraryID,
		Key:       "library.import:" + libraryID.String(),
		Run: func(ctx context.Context) (any, error) {
			return nil, nil
		},
	})
	if !errors.Is(err, ErrJobAlreadyRunning) {
		t.Fatalf("Submit() error = %v, want ErrJobAlreadyRunning", err)
	}
	if conflicting.Status != StatusRunning && conflicting.Status != StatusQueued {
		t.Errorf("returned job status = %q, want active", conflicting.Status)
	}

	close(release)
}

func TestSubmitAllowsSameKeyAfterCompletion(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	key := "library.import:" + uuid.Must(uuid.NewV7()).String()

	first, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryImport,
		Key:  key,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	waitForJob(t, manager, first.ID, 5*time.Second)

	second, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryImport,
		Key:  key,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit() after completion error = %v", err)
	}
	if second.ID == first.ID {
		t.Error("second job reuses first ID")
	}
}

func TestGetReturnsNotFound(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	if _, err := manager.Get(uuid.Must(uuid.NewV7())); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Get() error = %v, want ErrJobNotFound", err)
	}
}

func TestListFiltersAndSorts(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	libraryID := uuid.Must(uuid.NewV7())

	completed, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryCleanup,
		LibraryID: libraryID,
		Run:       func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	waitForJob(t, manager, completed.ID, 5*time.Second)

	release := make(chan struct{})
	running, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		LibraryID: libraryID,
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	defer close(release)
	waitForStatus(t, manager, running.ID, StatusRunning, 5*time.Second)

	all := manager.List(Filter{})
	if len(all) != 2 {
		t.Fatalf("List() = %d jobs, want 2", len(all))
	}
	// Новые первыми: запущенная задача создана позже завершённой.
	if all[0].ID != running.ID {
		t.Errorf("List()[0] = %s, want newest %s", all[0].ID, running.ID)
	}

	byKind := manager.List(Filter{Kind: KindLibraryCleanup})
	if len(byKind) != 1 || byKind[0].ID != completed.ID {
		t.Errorf("List(kind) = %+v", byKind)
	}
	byStatus := manager.List(Filter{Status: StatusRunning})
	if len(byStatus) != 1 || byStatus[0].ID != running.ID {
		t.Errorf("List(status) = %+v", byStatus)
	}
	limited := manager.List(Filter{Limit: 1})
	if len(limited) != 1 {
		t.Errorf("List(limit) = %d jobs, want 1", len(limited))
	}
}

func TestCancelRunningJob(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	started := make(chan struct{})
	var observedCanceled atomic.Bool

	job, err := manager.Submit(SubmitOptions{
		Kind: KindSearchReindex,
		Run: func(ctx context.Context) (any, error) {
			close(started)
			<-ctx.Done()
			observedCanceled.Store(errors.Is(ctx.Err(), context.Canceled))
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	<-started

	if _, err := manager.Cancel(job.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	final := waitForJob(t, manager, job.ID, 5*time.Second)
	if final.Status != StatusCanceled {
		t.Fatalf("status = %q, want canceled", final.Status)
	}
	if !observedCanceled.Load() {
		t.Error("job context was not canceled")
	}
}

func TestCancelUnknownJob(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	if _, err := manager.Cancel(uuid.Must(uuid.NewV7())); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Cancel() error = %v, want ErrJobNotFound", err)
	}
}

func TestStopCancelsActiveJobs(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	job, err := manager.Submit(SubmitOptions{
		Kind: KindSearchReindex,
		Run: func(ctx context.Context) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	manager.Stop(ctx)

	final, err := manager.Get(job.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if final.Status != StatusCanceled {
		t.Errorf("status = %q, want canceled", final.Status)
	}
}

func TestExclusiveJobSerializesWithOthers(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})

	importJob, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	// Неэксклюзивная задача другой библиотеки тоже ждёт эксклюзивную.
	if _, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	}); !errors.Is(err, ErrJobAlreadyRunning) {
		t.Fatalf("Submit(cleanup) error = %v, want ErrJobAlreadyRunning", err)
	}
	// Вторая эксклюзивная задача тоже отклоняется.
	if _, err := manager.Submit(SubmitOptions{
		Kind:      KindSearchReindex,
		Exclusive: true,
		Run:       func(ctx context.Context) (any, error) { return nil, nil },
	}); !errors.Is(err, ErrJobAlreadyRunning) {
		t.Fatalf("Submit(reindex) error = %v, want ErrJobAlreadyRunning", err)
	}

	close(release)
	waitForJob(t, manager, importJob.ID, 5*time.Second)

	// После завершения новые задачи ставятся.
	cleanup, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit(cleanup) after completion error = %v", err)
	}
	waitForJob(t, manager, cleanup.ID, 5*time.Second)
}

func TestPruneKeepsOnlyRecentCompletedJobs(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 3)
	for range 5 {
		job, err := manager.Submit(SubmitOptions{
			Kind: KindLibraryCleanup,
			Run:  func(ctx context.Context) (any, error) { return nil, nil },
		})
		if err != nil {
			t.Fatalf("Submit() error = %v", err)
		}
		waitForJob(t, manager, job.ID, 5*time.Second)
	}

	if got := len(manager.List(Filter{})); got != 3 {
		t.Errorf("List() = %d jobs, want 3 after prune", got)
	}
}

func waitForJob(t *testing.T, manager *Manager, id uuid.UUID, timeout time.Duration) Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job, err := manager.Get(id)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", id, err)
		}
		switch job.Status {
		case StatusSucceeded, StatusFailed, StatusCanceled:
			return job
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("job %s did not finish within %s", id, timeout)
	return Job{}
}

func waitForStatus(t *testing.T, manager *Manager, id uuid.UUID, status Status, timeout time.Duration) Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job, err := manager.Get(id)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", id, err)
		}
		if job.Status == status {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("job %s did not reach status %q within %s", id, status, timeout)
	return Job{}
}
