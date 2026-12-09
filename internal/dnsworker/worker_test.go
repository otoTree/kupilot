package dnsworker

import (
	"context"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
)

type queueStub struct {
	claimed    bool
	reconciled chan platform.ExposureDNSWork
}

func (q *queueStub) ClaimNextExposureDNS(context.Context, string, time.Duration) (platform.ExposureDNSWork, bool, error) {
	if q.claimed {
		return platform.ExposureDNSWork{}, false, nil
	}
	q.claimed = true
	return platform.ExposureDNSWork{ExposureID: "10000000-0000-0000-0000-000000000001", FQDN: "app.example.test", WorkerID: "worker", Generation: 1}, true, nil
}
func (q *queueStub) ReconcileExposureDNSWork(_ context.Context, item platform.ExposureDNSWork, _ providers.DNSProvider, _ string) error {
	q.reconciled <- item
	return nil
}

func TestWorkerClaimsAndReconcilesDNS(t *testing.T) {
	queue := &queueStub{reconciled: make(chan platform.ExposureDNSWork, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: queue, Provider: providers.NewFakeDNSProvider(), WorkerID: "worker", GatewayTarget: "gateway.example.test", PollInterval: time.Millisecond}).Run(ctx)
	}()
	select {
	case item := <-queue.reconciled:
		if item.ExposureID == "" {
			t.Fatal("worker reconciled an empty item")
		}
		cancel()
	case <-time.After(time.Second):
		t.Fatal("worker did not reconcile claimed DNS work")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop with context")
	}
}
