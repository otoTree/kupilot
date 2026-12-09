package dnsworker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
)

type Queue interface {
	ClaimNextExposureDNS(context.Context, string, time.Duration) (platform.ExposureDNSWork, bool, error)
	ReconcileExposureDNSWork(context.Context, platform.ExposureDNSWork, providers.DNSProvider, string) error
}

type Worker struct {
	Queue                                Queue
	Provider                             providers.DNSProvider
	WorkerID, GatewayTarget              string
	LeaseTTL, PollInterval, ErrorBackoff time.Duration
	Log                                  *slog.Logger
}

func (w Worker) Run(ctx context.Context) error {
	if w.Queue == nil || w.Provider == nil || w.WorkerID == "" || w.GatewayTarget == "" {
		return errors.New("DNS worker is not configured")
	}
	log := w.Log
	if log == nil {
		log = slog.Default()
	}
	for {
		item, found, err := w.Queue.ClaimNextExposureDNS(ctx, w.WorkerID, duration(w.LeaseTTL, 30*time.Second))
		if err != nil {
			log.Error("claim DNS work", "error", err)
			if err = wait(ctx, duration(w.ErrorBackoff, 2*time.Second)); err != nil {
				return err
			}
			continue
		}
		if !found {
			if err = wait(ctx, duration(w.PollInterval, time.Second)); err != nil {
				return err
			}
			continue
		}
		if err = w.Queue.ReconcileExposureDNSWork(ctx, item, w.Provider, w.GatewayTarget); err != nil {
			if !errors.Is(err, platform.ErrReleaseLease) {
				log.Error("reconcile Exposure DNS", "exposure_id", item.ExposureID, "error", err)
			}
			continue
		}
		log.Info("Exposure DNS reconciled", "exposure_id", item.ExposureID)
	}
}

func duration(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}
func wait(ctx context.Context, value time.Duration) error {
	timer := time.NewTimer(value)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
