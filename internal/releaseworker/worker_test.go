package releaseworker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
)

type queueStub struct {
	mu       sync.Mutex
	items    []platform.ReleaseWorkItem
	claimErr error
	queued   chan string
}

func (q *queueStub) ClaimNextReleaseWork(context.Context, string, time.Duration) (platform.ReleaseWorkItem, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.claimErr != nil {
		err := q.claimErr
		q.claimErr = nil
		return platform.ReleaseWorkItem{}, false, err
	}
	if len(q.items) == 0 {
		return platform.ReleaseWorkItem{}, false, nil
	}
	item := q.items[0]
	q.items = q.items[1:]
	return item, true, nil
}

func (q *queueStub) EnqueueReleaseApply(_ context.Context, item platform.ReleaseWorkItem, _ time.Duration) (string, error) {
	q.queued <- item.ReleaseID
	return "command-1", nil
}

func TestWorkerRecoversFromClaimFailureAndQueuesRelease(t *testing.T) {
	queue := &queueStub{claimErr: errors.New("database unavailable"), items: []platform.ReleaseWorkItem{{ReleaseID: "release-1"}}, queued: make(chan string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: queue, WorkerID: "worker-1", PollInterval: time.Millisecond, ErrorBackoff: time.Millisecond}).Run(ctx)
	}()
	select {
	case id := <-queue.queued:
		if id != "release-1" {
			t.Fatalf("unexpected release %s", id)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not recover and queue release")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("worker did not stop with context: %v", err)
	}
}
