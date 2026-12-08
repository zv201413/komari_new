package metricstore

import (
	"context"
	"errors"
	"testing"
)

func TestFlushQueuedBoundsPendingAcrossWriteFailures(t *testing.T) {
	ctx := context.Background()
	queue := make(chan int, reportBatchQueueSize)
	enqueue := func(offset int) {
		for i := range cap(queue) {
			queue <- offset + i
		}
	}
	enqueue(0)

	var pending []int
	unavailable := errors.New("database unavailable")
	fail := func(context.Context, *[]int) error { return unavailable }
	if err := flushQueued(ctx, queue, &pending, fail, false); !errors.Is(err, unavailable) {
		t.Fatalf("expected write error, got %v", err)
	}
	enqueue(cap(queue))
	for range 3 {
		flushQueued(ctx, queue, &pending, fail, false)
		if len(pending) != cap(queue) || len(queue) != cap(queue) {
			t.Fatalf("pending=%d, queued=%d", len(pending), len(queue))
		}
	}

	written := 0
	succeed := func(_ context.Context, batch *[]int) error {
		for _, value := range *batch {
			if value != written {
				t.Fatalf("sample %d arrived at position %d", value, written)
			}
			written++
		}
		*batch = nil
		return nil
	}
	if err := flushQueued(ctx, queue, &pending, succeed, true); err != nil {
		t.Fatal(err)
	}
	if written != 2*reportBatchQueueSize || len(queue) != 0 {
		t.Fatalf("written=%d, queued=%d", written, len(queue))
	}
}
