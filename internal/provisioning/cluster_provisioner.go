package provisioning

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type ExecutionContextStore interface {
	GetProvisioningExecutionContext(context.Context, identity.Principal, string) (platform.ProvisioningExecutionContext, error)
}

type ProvisioningLeaseStore interface {
	AcquireProvisioningTaskLease(context.Context, string, string, time.Duration) (platform.ProvisioningLease, error)
	RenewProvisioningTaskLease(context.Context, string, platform.ProvisioningLease, time.Duration) (platform.ProvisioningLease, error)
	ReleaseProvisioningTaskLease(context.Context, string, platform.ProvisioningLease) error
}

type ProvisioningOutcomeStore interface {
	ApplyProvisioningResourceOutcome(context.Context, string, string, string, platform.ProvisioningLease) error
}

type AgentHandoff interface {
	Prepare(context.Context, identity.Principal, string, string) error
}

type ClusterProvisioner struct {
	Store       ExecutionContextStore
	Runner      TaskRunner
	WorkerID    string
	LeaseTTL    time.Duration
	Handoff     AgentHandoff
	Environment map[string]string
}

func NewClusterProvisioner(store *platform.Store, executor HostExecutor, workerID string, handoff AgentHandoff) (ClusterProvisioner, error) {
	if store == nil || executor == nil || workerID == "" || handoff == nil {
		return ClusterProvisioner{}, fmt.Errorf("cluster provisioner is not configured")
	}
	bundle, err := NewEmbeddedPlaybookBundle()
	if err != nil {
		return ClusterProvisioner{}, err
	}
	stager, ok := executor.(SSHInputExecutor)
	if !ok {
		return ClusterProvisioner{}, fmt.Errorf("cluster provisioner executor does not support secure input staging")
	}
	tools, err := NewEmbeddedToolBundle()
	if err != nil {
		return ClusterProvisioner{}, err
	}
	playbook := PlaybookExecutor{Delegate: executor, Bundle: bundle}
	toolStaging := ToolStagingExecutor{Delegate: playbook, Stager: stager, Bundle: tools}
	isolation := IsolatedExecutor{Delegate: toolStaging}
	preflight := PreflightExecutor{Delegate: isolation}
	return ClusterProvisioner{
		Store:    store,
		Runner:   TaskRunner{Store: store, Executor: preflight},
		WorkerID: workerID,
		LeaseTTL: 30 * time.Second,
		Handoff:  handoff,
	}, nil
}

func (p ClusterProvisioner) RunTask(ctx context.Context, principal identity.Principal, taskID string) error {
	if p.Store == nil || p.Runner.Store == nil || p.Runner.Executor == nil {
		return fmt.Errorf("cluster provisioner is not configured")
	}
	runner := p.Runner
	var activeLease *platform.ProvisioningLease
	stopLease := func() error { return nil }
	if p.WorkerID != "" {
		leaseStore, ok := p.Store.(ProvisioningLeaseStore)
		if !ok {
			return fmt.Errorf("cluster provisioner store does not support leases")
		}
		ttl := p.LeaseTTL
		if ttl == 0 {
			ttl = 30 * time.Second
		}
		lease, err := leaseStore.AcquireProvisioningTaskLease(ctx, taskID, p.WorkerID, ttl)
		if err != nil {
			return err
		}
		runner.Lease = &lease
		activeLease = &lease
		if _, ok := p.Store.(ProvisioningOutcomeStore); ok {
			runner.DeferTerminal = true
		}
		stop := make(chan struct{})
		done := make(chan struct{})
		heartbeatError := make(chan error, 1)
		go func() {
			defer close(done)
			ticker := time.NewTicker(ttl / 3)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					if _, err := leaseStore.RenewProvisioningTaskLease(ctx, taskID, lease, ttl); err != nil {
						heartbeatError <- err
						return
					}
				}
			}
		}()
		stopLease = func() error {
			close(stop)
			<-done
			var renewErr error
			select {
			case renewErr = <-heartbeatError:
			default:
			}
			releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return errors.Join(renewErr, leaseStore.ReleaseProvisioningTaskLease(releaseCtx, taskID, lease))
		}
	}
	applyOutcome := func(outcome, errorCode string) error {
		if activeLease == nil {
			return nil
		}
		store, ok := p.Store.(ProvisioningOutcomeStore)
		if !ok {
			return fmt.Errorf("cluster provisioner store does not support resource outcomes")
		}
		outcomeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return store.ApplyProvisioningResourceOutcome(outcomeCtx, taskID, outcome, errorCode, *activeLease)
	}
	execution, err := p.Store.GetProvisioningExecutionContext(ctx, principal, taskID)
	if err != nil {
		return errors.Join(err, stopLease())
	}
	hosts := make([]ClusterHost, 0, len(execution.Hosts))
	for _, item := range execution.Hosts {
		hosts = append(hosts, ClusterHost{Host: item.Host, Role: item.Role})
	}
	steps, err := BuildRKE2Plan(execution.Cluster, hosts)
	if err != nil {
		_ = runner.persistTaskStatus(taskID, "failed")
		return errors.Join(err, applyOutcome("failed", "PROVISIONING_PLAN_INVALID"), stopLease())
	}
	for index := range steps {
		if steps[index].Command == HostPreflightCommand || len(p.Environment) == 0 {
			continue
		}
		if steps[index].Environment == nil {
			steps[index].Environment = map[string]string{}
		}
		for key, value := range p.Environment {
			steps[index].Environment[key] = value
		}
	}
	runErr := runner.Run(ctx, principal, taskID, steps)
	if runErr == nil && p.Handoff != nil {
		runErr = p.Handoff.Prepare(ctx, principal, taskID, execution.Cluster.ID)
	}
	outcome, errorCode := "succeeded", ""
	if runErr != nil {
		outcome, errorCode = "failed", "PROVISIONING_EXECUTION_FAILED"
		if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) || errors.Is(runErr, platform.ErrProvisioningCancelled) {
			outcome, errorCode = "cancelled", "PROVISIONING_CANCELLED"
		}
	}
	return errors.Join(runErr, applyOutcome(outcome, errorCode), stopLease())
}
