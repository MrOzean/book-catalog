package iolimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLimiterSerializesBeyondCapacity(t *testing.T) {
	t.Parallel()

	limiter := New(1)
	release, err := limiter.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}

	// Второй слот занят: Acquire обязан ждать освобождения.
	acquired := make(chan func(), 1)
	go func() {
		second, err := limiter.Acquire(context.Background())
		if err != nil {
			t.Errorf("second Acquire() error = %v", err)
			return
		}
		acquired <- second
	}()

	select {
	case <-acquired:
		t.Fatal("second Acquire() succeeded while the only slot was busy")
	case <-time.After(20 * time.Millisecond):
	}

	release()
	select {
	case second := <-acquired:
		second()
	case <-time.After(time.Second):
		t.Fatal("second Acquire() did not proceed after release")
	}
}

func TestLimiterAcquireHonorsContext(t *testing.T) {
	t.Parallel()

	limiter := New(1)
	release, err := limiter.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := limiter.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestNewClampsNonPositiveParallelism(t *testing.T) {
	t.Parallel()

	limiter := New(0)
	release, err := limiter.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	release()
}
