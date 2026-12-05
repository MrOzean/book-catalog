package jobs

import (
	"context"
	"errors"
	"sync"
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

func TestExclusiveJobQueuesBehindActive(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})
	var mu sync.Mutex
	var finished []Kind

	importJob, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			<-release
			mu.Lock()
			finished = append(finished, KindLibraryImport)
			mu.Unlock()
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	waitForStatus(t, manager, importJob.ID, StatusRunning, 5*time.Second)

	// Неэксклюзивная задача другой библиотеки встаёт в очередь за эксклюзивной.
	cleanup, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run: func(ctx context.Context) (any, error) {
			mu.Lock()
			finished = append(finished, KindLibraryCleanup)
			mu.Unlock()
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit(cleanup) error = %v", err)
	}
	if cleanup.Status != StatusQueued {
		t.Fatalf("cleanup status = %q, want queued", cleanup.Status)
	}
	// Вторая эксклюзивная задача тоже ждёт в очереди.
	reindex, err := manager.Submit(SubmitOptions{
		Kind:      KindSearchReindex,
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			mu.Lock()
			finished = append(finished, KindSearchReindex)
			mu.Unlock()
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit(reindex) error = %v", err)
	}
	if reindex.Status != StatusQueued {
		t.Fatalf("reindex status = %q, want queued", reindex.Status)
	}

	// Пока эксклюзивная задача выполняется, очередь не двигается.
	if got := manager.List(Filter{Status: StatusQueued}); len(got) != 2 {
		t.Fatalf("queued jobs = %d, want 2", len(got))
	}

	close(release)
	waitForJob(t, manager, cleanup.ID, 5*time.Second)
	final := waitForJob(t, manager, reindex.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("reindex status = %q, want succeeded", final.Status)
	}

	// Порядок FIFO: import, затем cleanup, затем reindex.
	mu.Lock()
	defer mu.Unlock()
	want := []Kind{KindLibraryImport, KindLibraryCleanup, KindSearchReindex}
	if len(finished) != len(want) {
		t.Fatalf("finished = %v, want %v", finished, want)
	}
	for i, kind := range want {
		if finished[i] != kind {
			t.Fatalf("finished = %v, want %v", finished, want)
		}
	}
}

func TestNonExclusiveJobsRunInParallel(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})

	first, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	second, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryRefreshAvailability,
		Run: func(ctx context.Context) (any, error) {
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	defer close(release)

	// Обе неэксклюзивные задачи стартуют сразу, без очереди.
	waitForStatus(t, manager, first.ID, StatusRunning, 5*time.Second)
	waitForStatus(t, manager, second.ID, StatusRunning, 5*time.Second)
}

func TestCancelQueuedJob(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})
	var ran atomic.Bool

	blocking, err := manager.Submit(SubmitOptions{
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
	waitForStatus(t, manager, blocking.ID, StatusRunning, 5*time.Second)

	queued, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run: func(ctx context.Context) (any, error) {
			ran.Store(true)
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	canceled, err := manager.Cancel(queued.ID)
	if err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if canceled.Status != StatusCanceled {
		t.Fatalf("status = %q, want canceled", canceled.Status)
	}
	if canceled.FinishedAt == nil {
		t.Error("finishedAt is not set")
	}

	close(release)
	waitForJob(t, manager, blocking.ID, 5*time.Second)
	if ran.Load() {
		t.Error("canceled queued job ran")
	}
}

func TestStopCancelsQueuedJobs(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})

	blocking, err := manager.Submit(SubmitOptions{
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
	waitForStatus(t, manager, blocking.ID, StatusRunning, 5*time.Second)

	queued, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryCleanup,
		Run:  func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go manager.Stop(stopCtx)
	// Stop ждёт выполняющуюся задачу: отпускаем её после начала остановки.
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-stopCtx.Done()

	final, err := manager.Get(queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if final.Status != StatusCanceled {
		t.Errorf("status = %q, want canceled", final.Status)
	}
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

func TestExclusiveJobDoesNotWaitForIndependent(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	releaseHash := make(chan struct{})
	hash, err := manager.Submit(SubmitOptions{
		Kind:        KindLibraryEnrich,
		Independent: true,
		Run: func(ctx context.Context) (any, error) {
			<-releaseHash
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit(hash) error = %v", err)
	}
	waitForStatus(t, manager, hash.ID, StatusRunning, 5*time.Second)

	deletion, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryDelete,
		Exclusive: true,
		Run:       func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit(delete) error = %v", err)
	}
	final := waitForJob(t, manager, deletion.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("delete status = %q, want succeeded; error = %q", final.Status, final.Error)
	}

	close(releaseHash)
	waitForJob(t, manager, hash.ID, 5*time.Second)
}

func TestIndependentJobRunsDuringExclusive(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	releaseImport := make(chan struct{})
	importJob, err := manager.Submit(SubmitOptions{
		Kind:      KindLibraryImport,
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			<-releaseImport
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit(import) error = %v", err)
	}
	waitForStatus(t, manager, importJob.ID, StatusRunning, 5*time.Second)

	hash, err := manager.Submit(SubmitOptions{
		Kind:        KindLibraryEnrich,
		Independent: true,
		Run:         func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit(hash) error = %v", err)
	}
	final := waitForJob(t, manager, hash.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("hash status = %q, want succeeded; error = %q", final.Status, final.Error)
	}

	close(releaseImport)
	waitForJob(t, manager, importJob.ID, 5*time.Second)
}

func TestSerialGroupRunsJobsSequentially(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	releaseFirst := make(chan struct{})
	first, err := manager.Submit(SubmitOptions{
		Kind:        KindLibraryEnrich,
		Independent: true,
		Serial:      string(KindLibraryEnrich),
		Run: func(ctx context.Context) (any, error) {
			<-releaseFirst
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit(first) error = %v", err)
	}
	waitForStatus(t, manager, first.ID, StatusRunning, 5*time.Second)

	// Вторая задача той же группы ждёт в очереди, несмотря на Independent.
	second, err := manager.Submit(SubmitOptions{
		Kind:        KindLibraryEnrich,
		Independent: true,
		Serial:      string(KindLibraryEnrich),
		Run:         func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit(second) error = %v", err)
	}
	// Задача другой группы (без Serial) стартует параллельно.
	other, err := manager.Submit(SubmitOptions{
		Kind:        KindLibraryRefreshAvailability,
		Independent: true,
		Run:         func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit(other) error = %v", err)
	}

	final := waitForJob(t, manager, other.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("other status = %q, want succeeded", final.Status)
	}
	snapshot, err := manager.Get(second.ID)
	if err != nil {
		t.Fatalf("Get(second) error = %v", err)
	}
	if snapshot.Status != StatusQueued {
		t.Fatalf("second status = %q, want queued, пока первая задача группы выполняется", snapshot.Status)
	}

	close(releaseFirst)
	waitForJob(t, manager, first.ID, 5*time.Second)
	final = waitForJob(t, manager, second.ID, 5*time.Second)
	if final.Status != StatusSucceeded {
		t.Fatalf("second status = %q, want succeeded после освобождения группы", final.Status)
	}
}

func TestReportProgressVisibleInJobSnapshot(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, 0)
	release := make(chan struct{})
	reported := make(chan struct{})
	job, err := manager.Submit(SubmitOptions{
		Kind: KindLibraryEnrich,
		Run: func(ctx context.Context) (any, error) {
			ReportProgress(ctx, Progress{Processed: 10, Total: 100, Bytes: 1 << 20})
			close(reported)
			<-release
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	<-reported

	snapshot, err := manager.Get(job.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if snapshot.Progress == nil {
		t.Fatal("Progress = nil, want snapshot")
	}
	if snapshot.Progress.Processed != 10 || snapshot.Progress.Total != 100 || snapshot.Progress.Bytes != 1<<20 {
		t.Fatalf("Progress = %+v, want {10 100 1MiB}", snapshot.Progress)
	}

	close(release)
	waitForJob(t, manager, job.ID, 5*time.Second)
}

// TestReportProgressOutsideJobIsNoop: вызов вне задачи (контекст без
// репортера) не должен паниковать.
func TestReportProgressOutsideJobIsNoop(t *testing.T) {
	t.Parallel()

	ReportProgress(context.Background(), Progress{Processed: 1})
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
