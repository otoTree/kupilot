package provisioning

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type StepStore interface {
	ClaimProvisioningStep(context.Context, string, int, *string, string) (platform.ProvisioningStep, error)
	CompleteProvisioningStep(context.Context, string, string, string, string, string) error
	SetProvisioningTaskStatus(context.Context, string, string) error
}

type LeasedStepStore interface {
	ClaimProvisioningStepWithLease(context.Context, string, int, *string, string, platform.ProvisioningLease) (platform.ProvisioningStep, error)
	CompleteProvisioningStepWithLease(context.Context, string, string, string, string, string, platform.ProvisioningLease) error
	SetProvisioningTaskStatusWithLease(context.Context, string, string, platform.ProvisioningLease) error
}

type HostExecutor interface {
	Run(context.Context, identity.Principal, string, string, map[string]string) (string, error)
}

type Step struct {
	Order       int
	Name        string
	HostID      *string
	Command     string
	Environment map[string]string
	MaxAttempts int
}

type TaskRunner struct {
	Store         StepStore
	Executor      HostExecutor
	Lease         *platform.ProvisioningLease
	DeferTerminal bool
}

func (r TaskRunner) Run(ctx context.Context, principal identity.Principal, taskID string, steps []Step) error {
	if r.Store == nil || r.Executor == nil || len(steps) == 0 {
		return fmt.Errorf("provisioning task runner is not configured")
	}
	plan := append([]Step(nil), steps...)
	sort.Slice(plan, func(i, j int) bool { return plan[i].Order < plan[j].Order })
	previousOrder := 0
	for _, spec := range plan {
		if spec.Order < 1 || strings.TrimSpace(spec.Name) == "" || strings.TrimSpace(spec.Command) == "" {
			return fmt.Errorf("invalid provisioning step")
		}
		if spec.Order == previousOrder {
			return fmt.Errorf("invalid provisioning step: duplicate order %d", spec.Order)
		}
		previousOrder = spec.Order
		maxAttempts := spec.MaxAttempts
		if maxAttempts < 1 {
			maxAttempts = 1
		}
		for {
			if err := ctx.Err(); err != nil {
				return errors.Join(err, r.persistTaskStatus(taskID, "cancelled"))
			}
			step, err := r.claimStep(ctx, taskID, spec)
			if err != nil {
				if errors.Is(err, platform.ErrProvisioningCancelled) {
					return context.Canceled
				}
				if errors.Is(err, platform.ErrConflict) {
					return err
				}
				return errors.Join(err, r.persistTaskStatus(taskID, "failed"))
			}
			if step.Status == "succeeded" {
				break
			}
			if step.Attempt > maxAttempts {
				exhausted := fmt.Errorf("provisioning step %d exceeded max attempts", spec.Order)
				persistErr := r.completeStep(step.ID, "failed", taskID, "PROVISIONING_MAX_ATTEMPTS_EXCEEDED", exhausted.Error())
				return errors.Join(exhausted, persistErr, r.persistTaskStatus(taskID, "failed"))
			}
			output, runErr := r.Executor.Run(ctx, principal, dereference(spec.HostID), spec.Command, spec.Environment)
			logRef := "provisioning://" + taskID + "/" + uuid.NewString()
			if runErr == nil {
				if err = r.completeStepWithContext(ctx, step.ID, "succeeded", logRef, "", ""); err != nil {
					return errors.Join(err, r.persistTaskStatus(taskID, "failed"))
				}
				_ = output // command output is deliberately never persisted
				break
			}
			if ctx.Err() != nil || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
				cancelErr := r.completeStep(step.ID, "cancelled", taskID, "PROVISIONING_STEP_CANCELLED", "provisioning step cancelled")
				return errors.Join(runErr, cancelErr, r.persistTaskStatus(taskID, "cancelled"))
			}
			errorCode, errorMessage := sanitizeStepError(runErr)
			if err = r.completeStepWithContext(ctx, step.ID, "failed", logRef, errorCode, errorMessage); err != nil {
				return errors.Join(err, r.persistTaskStatus(taskID, "failed"))
			}
			if step.Attempt >= maxAttempts {
				return errors.Join(fmt.Errorf("%s: %s", errorCode, errorMessage), r.persistTaskStatus(taskID, "failed"))
			}
		}
	}
	if r.DeferTerminal {
		return nil
	}
	err := r.setTaskStatus(ctx, taskID, "succeeded")
	if errors.Is(err, platform.ErrProvisioningCancelled) {
		return context.Canceled
	}
	return err
}

func (r TaskRunner) completeStep(stepID, status, taskID, errorCode, errorMessage string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.completeStepWithContext(ctx, stepID, status, "provisioning://"+taskID+"/"+uuid.NewString(), errorCode, errorMessage)
}

func (r TaskRunner) persistTaskStatus(taskID, status string) error {
	if r.DeferTerminal {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := r.setTaskStatus(ctx, taskID, status)
	if status == "cancelled" && errors.Is(err, platform.ErrProvisioningCancelled) {
		return nil
	}
	return err
}

func (r TaskRunner) claimStep(ctx context.Context, taskID string, spec Step) (platform.ProvisioningStep, error) {
	if r.Lease == nil {
		return r.Store.ClaimProvisioningStep(ctx, taskID, spec.Order, spec.HostID, spec.Name)
	}
	store, ok := r.Store.(LeasedStepStore)
	if !ok {
		return platform.ProvisioningStep{}, fmt.Errorf("provisioning store does not support leases")
	}
	return store.ClaimProvisioningStepWithLease(ctx, taskID, spec.Order, spec.HostID, spec.Name, *r.Lease)
}

func (r TaskRunner) completeStepWithContext(ctx context.Context, stepID, status, logRef, errorCode, errorMessage string) error {
	if r.Lease == nil {
		return r.Store.CompleteProvisioningStep(ctx, stepID, status, logRef, errorCode, errorMessage)
	}
	store, ok := r.Store.(LeasedStepStore)
	if !ok {
		return fmt.Errorf("provisioning store does not support leases")
	}
	return store.CompleteProvisioningStepWithLease(ctx, stepID, status, logRef, errorCode, errorMessage, *r.Lease)
}

func (r TaskRunner) setTaskStatus(ctx context.Context, taskID, status string) error {
	if r.Lease == nil {
		return r.Store.SetProvisioningTaskStatus(ctx, taskID, status)
	}
	store, ok := r.Store.(LeasedStepStore)
	if !ok {
		return fmt.Errorf("provisioning store does not support leases")
	}
	return store.SetProvisioningTaskStatusWithLease(ctx, taskID, status, *r.Lease)
}

func dereference(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func sanitizeStepError(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	message := err.Error()
	for _, marker := range []string{"private key", "-----begin", "password", "passphrase", "token", "secret", "authorization", "bearer", "api_key", "apikey", "access_key", "kubeconfig"} {
		if strings.Contains(strings.ToLower(message), strings.ToLower(marker)) {
			return "PROVISIONING_STEP_FAILED", "provisioning step failed"
		}
	}
	if len(message) > 500 {
		message = message[:500]
	}
	return "PROVISIONING_STEP_FAILED", message
}
