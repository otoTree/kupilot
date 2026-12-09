package provisioning

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
)

type workerQueue struct {
	mu    sync.Mutex
	items []platform.ProvisioningQueueItem
	err   error
}

func (q *workerQueue) NextProvisioningTask(context.Context) (platform.ProvisioningQueueItem, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		err := q.err
		q.err = nil
		return platform.ProvisioningQueueItem{}, false, err
	}
	if len(q.items) == 0 {
		return platform.ProvisioningQueueItem{}, false, nil
	}
	item := q.items[0]
	q.items = q.items[1:]
	return item, true, nil
}

type workerProcessor struct {
	calls  chan platform.ProvisioningQueueItem
	errors []error
	mu     sync.Mutex
}

func (p *workerProcessor) RunTask(_ context.Context, item platform.ProvisioningQueueItem) error {
	p.calls <- item
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.errors) == 0 {
		return nil
	}
	err := p.errors[0]
	p.errors = p.errors[1:]
	return err
}

func TestWorkerPollsProcessesAndStopsWithContext(t *testing.T) {
	queue := &workerQueue{items: []platform.ProvisioningQueueItem{{TaskID: "task-1"}, {TaskID: "task-2"}}}
	processor := &workerProcessor{calls: make(chan platform.ProvisioningQueueItem, 2), errors: []error{platform.ErrProvisioningLeaseHeld, nil}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: queue, Processor: processor, PollInterval: time.Millisecond, ErrorBackoff: time.Millisecond}).Run(ctx)
	}()
	for expected := range []string{"task-1", "task-2"} {
		select {
		case item := <-processor.calls:
			if item.TaskID != []string{"task-1", "task-2"}[expected] {
				t.Fatalf("unexpected task order: %+v", item)
			}
		case <-time.After(time.Second):
			t.Fatal("worker did not process queued task")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("worker did not stop with context: %v", err)
	}
}

func TestWorkerRecoversFromPollingError(t *testing.T) {
	queue := &workerQueue{err: errors.New("database unavailable"), items: []platform.ProvisioningQueueItem{{TaskID: "task-after-error"}}}
	processor := &workerProcessor{calls: make(chan platform.ProvisioningQueueItem, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: queue, Processor: processor, PollInterval: time.Millisecond, ErrorBackoff: time.Millisecond}).Run(ctx)
	}()
	select {
	case item := <-processor.calls:
		if item.TaskID != "task-after-error" {
			t.Fatalf("unexpected task: %+v", item)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not recover from poll error")
	}
	cancel()
	<-done
}
