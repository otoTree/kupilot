package releaseworker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
)

type Queue interface {
	ClaimNextReleaseWork(context.Context, string, time.Duration) (platform.ReleaseWorkItem, bool, error)
	EnqueueReleaseApply(context.Context, platform.ReleaseWorkItem, time.Duration) (string, error)
}

type Worker struct {
	Queue        Queue
	WorkerID     string
	LeaseTTL     time.Duration
	CommandTTL   time.Duration
	PollInterval time.Duration
	ErrorBackoff time.Duration
	Log          *slog.Logger
}

func (w Worker) Run(ctx context.Context) error {
	if w.Queue == nil || w.WorkerID == "" {
		return errors.New("release worker is not configured")
	}
	leaseTTL := positiveDuration(w.LeaseTTL, 30*time.Second)
	commandTTL := positiveDuration(w.CommandTTL, 10*time.Minute)
	pollInterval := positiveDuration(w.PollInterval, time.Second)
	errorBackoff := positiveDuration(w.ErrorBackoff, 2*time.Second)
	log := w.Log
	if log == nil {
		log = slog.Default()
	}
	for {
		item, found, err := w.Queue.ClaimNextReleaseWork(ctx, w.WorkerID, leaseTTL)
		if err != nil {
			log.Error("claim release work", "error", err)
			if err := wait(ctx, errorBackoff); err != nil {
				return err
			}
			continue
		}
		if !found {
			if err := wait(ctx, pollInterval); err != nil {
				return err
			}
			continue
		}
		commandID, err := w.Queue.EnqueueReleaseApply(ctx, item, commandTTL)
		if err == nil {
			log.Info("release apply queued", "release_id", item.ReleaseID, "command_id", commandID)
			continue
		}
		if errors.Is(err, platform.ErrReleaseLease) {
			log.Info("release lease replaced", "release_id", item.ReleaseID)
			continue
		}
		log.Error("enqueue release apply", "release_id", item.ReleaseID, "error", err)
		if err := wait(ctx, errorBackoff); err != nil {
			return err
		}
	}
}

func positiveDuration(value, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return value
}

func wait(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
