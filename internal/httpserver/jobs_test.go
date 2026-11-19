package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/jobs"
)

func TestListJobsEndpoint(t *testing.T) {
	t.Parallel()

	jobsManager := jobs.NewManager(testLogger(), 0)
	libraryID := uuid.Must(uuid.NewV7())
	completed, err := jobsManager.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindLibraryCleanup,
		LibraryID: libraryID,
		Run:       func(ctx context.Context) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	waitForHTTPJob(t, jobsManager, completed.ID)

	handler := New(testLogger(), Dependencies{Jobs: jobsManager}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/jobs?kind=library.cleanup", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body jobs.JobPage
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Kind != jobs.KindLibraryCleanup {
		t.Errorf("jobs = %+v", body.Items)
	}
}

func TestListJobsRejectsInvalidLibraryID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Jobs: jobs.NewManager(testLogger(), 0)}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/jobs?libraryId=not-a-uuid", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestJobStatusEndpoint(t *testing.T) {
	t.Parallel()

	jobsManager := jobs.NewManager(testLogger(), 0)
	job, err := jobsManager.Submit(jobs.SubmitOptions{
		Kind: jobs.KindSearchReindex,
		Run:  func(ctx context.Context) (any, error) { return "ok", nil },
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	waitForHTTPJob(t, jobsManager, job.ID)

	handler := New(testLogger(), Dependencies{Jobs: jobsManager}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/jobs/status?jobId="+job.ID.String(), nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.ID != job.ID || body.Status != jobs.StatusSucceeded {
		t.Errorf("job = %+v", body)
	}
}

func TestJobStatusRequiresJobID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Jobs: jobs.NewManager(testLogger(), 0)}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/jobs/status", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestJobStatusReturnsNotFound(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Jobs: jobs.NewManager(testLogger(), 0)}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/jobs/status?jobId="+uuid.Must(uuid.NewV7()).String(), nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestCancelJobEndpoint(t *testing.T) {
	t.Parallel()

	jobsManager := jobs.NewManager(testLogger(), 0)
	started := make(chan struct{})
	job, err := jobsManager.Submit(jobs.SubmitOptions{
		Kind: jobs.KindSearchReindex,
		Run: func(ctx context.Context) (any, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	<-started

	handler := New(testLogger(), Dependencies{Jobs: jobsManager}).Handler()
	requestBody := []byte(`{"jobId":"` + job.ID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/jobs/cancel", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.ID != job.ID {
		t.Errorf("job = %+v", body)
	}

	final := waitForHTTPJob(t, jobsManager, job.ID)
	if final.Status != jobs.StatusCanceled {
		t.Errorf("job status = %q, want canceled", final.Status)
	}
}

func TestCancelJobReturnsNotFound(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Jobs: jobs.NewManager(testLogger(), 0)}).Handler()
	requestBody := []byte(`{"jobId":"` + uuid.Must(uuid.NewV7()).String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/jobs/cancel", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

// waitForHTTPJob дожидается завершения задачи менеджера из HTTP-тестов.
func waitForHTTPJob(t *testing.T, manager *jobs.Manager, id uuid.UUID) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := manager.Get(id)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", id, err)
		}
		switch job.Status {
		case jobs.StatusSucceeded, jobs.StatusFailed, jobs.StatusCanceled:
			return job
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("job %s did not finish within 5s", id)
	return jobs.Job{}
}
