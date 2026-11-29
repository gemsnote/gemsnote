package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCombinedWorkersCancelAndJoinOnFailure(t *testing.T) {
	failure := errors.New("fixture failure")
	stopped := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- runWorkers(context.Background(), func(ctx context.Context) error { <-ctx.Done(); close(stopped); return ctx.Err() }, func(context.Context) error { return failure })
	}()
	select {
	case err := <-done:
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		select {
		case <-stopped:
		default:
			t.Fatal("other worker still running")
		}
	case <-time.After(time.Second):
		t.Fatal("workers did not stop")
	}
}
func TestCombinedWorkersStopOnSignalContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	worker := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	go func() { done <- runWorkers(ctx, worker, worker) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
}
