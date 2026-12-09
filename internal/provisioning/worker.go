package provisioning

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
)

type ProvisioningQueue interface {
	NextProvisioningTask(context.Context) (platform.ProvisioningQueueItem, bool, error)
}

type ProvisioningTaskProcessor interface {
	RunTask(context.Context, platform.ProvisioningQueueItem) error
}

type Worker struct {
	Queue        ProvisioningQueue
	Processor    ProvisioningTaskProcessor
	Log          *slog.Logger
	PollInterval time.Duration
	ErrorBackoff time.Duration
}

func (w Worker) Run(ctx context.Context) error {
	if w.Queue == nil || w.Processor == nil {
		return errors.New("provisioning worker is not configured")
	}
	pollInterval := w.PollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	errorBackoff := w.ErrorBackoff
	if errorBackoff <= 0 {
		errorBackoff = 2 * time.Second
	}
	log := w.Log
	if log == nil {
		log = slog.Default()
	}
	for {
		item, found, err := w.Queue.NextProvisioningTask(ctx)
		if err != nil {
			log.Error("poll provisioning task", "error", err)
			if err := waitContext(ctx, errorBackoff); err != nil {
				return err
			}
			continue
		}
		if !found {
			if err := waitContext(ctx, pollInterval); err != nil {
				return err
			}
			continue
		}
		err = w.Processor.RunTask(ctx, item)
		if err == nil {
			log.Info("provisioning task completed", "task_id", item.TaskID)
			continue
		}
		if errors.Is(err, platform.ErrProvisioningLeaseHeld) || errors.Is(err, platform.ErrProvisioningLeaseLost) {
			log.Info("provisioning task claimed by another worker", "task_id", item.TaskID)
			continue
		}
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return ctx.Err()
		}
		log.Error("provisioning task failed", "task_id", item.TaskID, "error", err)
	}
}

func waitContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type ClusterTaskProcessor struct {
	Provisioner ClusterProvisioner
}

func (p ClusterTaskProcessor) RunTask(ctx context.Context, item platform.ProvisioningQueueItem) error {
	return p.Provisioner.RunTask(ctx, item.Principal, item.TaskID)
}
