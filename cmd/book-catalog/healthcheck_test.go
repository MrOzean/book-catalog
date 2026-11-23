package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bookcatalog/internal/config"
)

func TestCheckHealth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		wantError  bool
	}{
		{name: "healthy", statusCode: http.StatusOK},
		{name: "database unavailable", statusCode: http.StatusServiceUnavailable, wantError: true},
		{name: "not found", statusCode: http.StatusNotFound, wantError: true},
		{name: "only exact 200 is healthy", statusCode: http.StatusNoContent, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.statusCode)
			}))
			defer server.Close()

			err := checkHealth(context.Background(), server.Client(), server.URL+"/healthz")
			if (err != nil) != test.wantError {
				t.Fatalf("checkHealth error = %v, wantError = %v", err, test.wantError)
			}
		})
	}
}

func TestCheckHealthHonorsContextTimeout(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	err := checkHealth(ctx, server.Client(), server.URL+"/healthz")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
}

func TestCheckHealthRejectsInvalidURL(t *testing.T) {
	t.Parallel()

	if err := checkHealth(context.Background(), http.DefaultClient, "://invalid"); err == nil {
		t.Fatal("expected invalid URL error")
	}
}

func TestRunHealthcheckValidatesArguments(t *testing.T) {
	t.Parallel()

	if err := runHealthcheck([]string{"-timeout=0s"}, config.Config{HTTPPort: 8080}); err == nil {
		t.Fatal("expected non-positive timeout error")
	}
	if err := runHealthcheck([]string{"unexpected"}, config.Config{HTTPPort: 8080}); err == nil {
		t.Fatal("expected positional argument error")
	}
}
