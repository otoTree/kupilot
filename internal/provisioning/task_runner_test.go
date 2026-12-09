package provisioning

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type recordedCompletion struct {
	stepID       string
	status       string
	logRef       string
	errorCode    string
	errorMessage string
}

type memoryStepStore struct {
	steps       map[int]platform.ProvisioningStep
	completions []recordedCompletion
	statuses    []string
	claimErr    error
	statusErr   map[string]error
}

func newMemoryStepStore() *memoryStepStore {
	return &memoryStepStore{steps: map[int]platform.ProvisioningStep{}, statusErr: map[string]error{}}
}

func (s *memoryStepStore) ClaimProvisioningStep(_ context.Context, taskID string, order int, hostID *string, name string) (platform.ProvisioningStep, error) {
	if s.claimErr != nil {
		return platform.ProvisioningStep{}, s.claimErr
	}
	step, ok := s.steps[order]
	if !ok {
		step = platform.ProvisioningStep{ID: fmt.Sprintf("step-%d", order), TaskID: taskID, HostID: hostID, StepOrder: order, Name: name}
	}
	if step.Status == "succeeded" {
		return step, nil
	}
	step.Status = "running"
	step.Attempt++
	s.steps[order] = step
	return step, nil
}

func (s *memoryStepStore) CompleteProvisioningStep(_ context.Context, stepID, status, logRef, errorCode, errorMessage string) error {
	s.completions = append(s.completions, recordedCompletion{stepID: stepID, status: status, logRef: logRef, errorCode: errorCode, errorMessage: errorMessage})
	for order, step := range s.steps {
		if step.ID == stepID {
			step.Status = status
			s.steps[order] = step
			return nil
		}
	}
	return platform.ErrNotFound
}

func (s *memoryStepStore) SetProvisioningTaskStatus(_ context.Context, _ string, status string) error {
	s.statuses = append(s.statuses, status)
	return s.statusErr[status]
}

type executorResult struct {
	output string
	err    error
}

type scriptedHostExecutor struct {
	results  []executorResult
	commands []string
	cancel   context.CancelFunc
}

func (e *scriptedHostExecutor) Run(ctx context.Context, _ identity.Principal, _ string, command string, _ map[string]string) (string, error) {
	e.commands = append(e.commands, command)
	if e.cancel != nil {
		e.cancel()
		return "", ctx.Err()
	}
	if len(e.results) == 0 {
		return "", errors.New("unexpected executor invocation")
	}
	result := e.results[len(e.commands)-1]
	return result.output, result.err
}

func TestTaskRunnerRetriesSanitizesAndDiscardsOutput(t *testing.T) {
	store := newMemoryStepStore()
	executor := &scriptedHostExecutor{results: []executorResult{
		{err: errors.New("remote rejected password=hunter2 token=abc")},
		{output: "command output containing hunter2"},
	}}
	runner := TaskRunner{Store: store, Executor: executor}
	err := runner.Run(context.Background(), identity.Principal{}, "task-1", []Step{{Order: 1, Name: "install", Command: "install", MaxAttempts: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if store.steps[1].Attempt != 2 || store.steps[1].Status != "succeeded" {
		t.Fatalf("unexpected retried step: %+v", store.steps[1])
	}
	if len(store.completions) != 2 || store.completions[0].errorMessage != "provisioning step failed" {
		t.Fatalf("failure was not sanitized: %+v", store.completions)
	}
	persisted := fmt.Sprintf("%+v", store.completions)
	for _, forbidden := range []string{"hunter2", "token=abc", "command output"} {
		if strings.Contains(persisted, forbidden) {
			t.Fatalf("persisted completion contains %q: %s", forbidden, persisted)
		}
	}
	if len(store.statuses) != 1 || store.statuses[0] != "succeeded" {
		t.Fatalf("unexpected task statuses: %+v", store.statuses)
	}
}

func TestTaskRunnerStopsAfterMaxAttemptsWithSafeError(t *testing.T) {
	store := newMemoryStepStore()
	executor := &scriptedHostExecutor{results: []executorResult{
		{err: errors.New("connection refused")},
		{err: errors.New("PRIVATE KEY material leaked")},
	}}
	err := (TaskRunner{Store: store, Executor: executor}).Run(context.Background(), identity.Principal{}, "task-2", []Step{{Order: 1, Name: "install", Command: "install", MaxAttempts: 2}})
	if err == nil || !strings.Contains(err.Error(), "provisioning step failed") || strings.Contains(err.Error(), "PRIVATE KEY") {
		t.Fatalf("unexpected terminal error: %v", err)
	}
	if len(executor.commands) != 2 || len(store.completions) != 2 || store.statuses[len(store.statuses)-1] != "failed" {
		t.Fatalf("max-attempt state mismatch: commands=%d completions=%+v statuses=%+v", len(executor.commands), store.completions, store.statuses)
	}
}

func TestTaskRunnerCancellationPersistsTerminalState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := newMemoryStepStore()
	executor := &scriptedHostExecutor{cancel: cancel}
	err := (TaskRunner{Store: store, Executor: executor}).Run(ctx, identity.Principal{}, "task-3", []Step{{Order: 1, Name: "install", Command: "install"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	if len(store.completions) != 1 || store.completions[0].status != "cancelled" {
		t.Fatalf("step cancellation was not persisted: %+v", store.completions)
	}
	if len(store.statuses) != 1 || store.statuses[0] != "cancelled" {
		t.Fatalf("task cancellation was not persisted: %+v", store.statuses)
	}
}

func TestTaskRunnerSkipsSucceededStepsAndSortsPlan(t *testing.T) {
	store := newMemoryStepStore()
	store.steps[1] = platform.ProvisioningStep{ID: "step-1", TaskID: "task-4", StepOrder: 1, Name: "preflight", Status: "succeeded", Attempt: 1}
	executor := &scriptedHostExecutor{results: []executorResult{{output: "ok"}}}
	err := (TaskRunner{Store: store, Executor: executor}).Run(context.Background(), identity.Principal{}, "task-4", []Step{
		{Order: 2, Name: "install", Command: "second"},
		{Order: 1, Name: "preflight", Command: "first"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(executor.commands) != 1 || executor.commands[0] != "second" {
		t.Fatalf("succeeded step was replayed or plan was not sorted: %+v", executor.commands)
	}
	if store.steps[1].Attempt != 1 {
		t.Fatalf("succeeded step attempt changed: %+v", store.steps[1])
	}
}

func TestTaskRunnerRejectsDuplicateOrderAndDoesNotOverwriteConflict(t *testing.T) {
	store := newMemoryStepStore()
	executor := &scriptedHostExecutor{results: []executorResult{{output: "ok"}}}
	runner := TaskRunner{Store: store, Executor: executor}
	if err := runner.Run(context.Background(), identity.Principal{}, "task-5", []Step{{Order: 1, Name: "one", Command: "one"}, {Order: 1, Name: "two", Command: "two"}}); err == nil || !strings.Contains(err.Error(), "duplicate order") {
		t.Fatalf("duplicate step order was accepted: %v", err)
	}
	store.claimErr = platform.ErrConflict
	if err := runner.Run(context.Background(), identity.Principal{}, "task-5", []Step{{Order: 1, Name: "one", Command: "one"}}); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("expected claim conflict, got %v", err)
	}
	if len(store.statuses) != 0 {
		t.Fatalf("concurrent claim conflict overwrote task status: %+v", store.statuses)
	}
}

func TestTaskRunnerCancellationWinsFinalSuccess(t *testing.T) {
	store := newMemoryStepStore()
	store.statusErr["succeeded"] = platform.ErrProvisioningCancelled
	executor := &scriptedHostExecutor{results: []executorResult{{output: "ok"}}}
	err := (TaskRunner{Store: store, Executor: executor}).Run(context.Background(), identity.Principal{}, "task-6", []Step{{Order: 1, Name: "install", Command: "install"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation did not win final success: %v", err)
	}
}
