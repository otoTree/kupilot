package provisioning

import (
	"context"
	"fmt"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/kubepilot/kubepilot/internal/providers"
)

type SSHExecutor struct {
	Store  *platform.Store
	Runner providers.SSHRunner
}

func (e SSHExecutor) Target(ctx context.Context, principal identity.Principal, hostID string) (providers.HostTarget, error) {
	if e.Store == nil || e.Runner == nil {
		return providers.HostTarget{}, fmt.Errorf("SSH executor is not configured")
	}
	host, err := e.Store.GetHost(ctx, principal, hostID)
	if err != nil {
		return providers.HostTarget{}, err
	}
	credential, err := e.Store.GetCredentialProfile(ctx, principal, host.CredentialProfileID)
	if err != nil {
		return providers.HostTarget{}, err
	}
	target := providers.HostTarget{Address: host.Address, Port: host.SSHPort, Username: host.Username, CredentialRef: credential.SecretRef, CredentialType: credential.Type, HostKeyFingerprint: host.HostKeyFingerprint}
	if host.BastionProfileID == nil {
		return target, nil
	}
	bastion, err := e.Store.GetBastionProfile(ctx, principal, *host.BastionProfileID)
	if err != nil {
		return providers.HostTarget{}, err
	}
	bastionCredential, err := e.Store.GetCredentialProfile(ctx, principal, bastion.CredentialProfileID)
	if err != nil {
		return providers.HostTarget{}, err
	}
	target.BastionRef = bastion.ID
	target.Bastion = &providers.BastionTarget{Address: bastion.Address, Port: bastion.SSHPort, Username: bastion.Username, CredentialRef: bastionCredential.SecretRef, CredentialType: bastionCredential.Type, HostKeyFingerprint: bastion.HostKeyFingerprint}
	return target, nil
}

func (e SSHExecutor) Test(ctx context.Context, principal identity.Principal, hostID string) ([]providers.HostCheck, error) {
	target, err := e.Target(ctx, principal, hostID)
	if err != nil {
		return nil, err
	}
	return e.Runner.Test(ctx, target)
}

func (e SSHExecutor) Run(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string) (string, error) {
	target, err := e.Target(ctx, principal, hostID)
	if err != nil {
		return "", err
	}
	return e.Runner.Run(ctx, target, command, env)
}

func (e SSHExecutor) RunInput(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string, input []byte) (string, error) {
	target, err := e.Target(ctx, principal, hostID)
	if err != nil {
		return "", err
	}
	return e.Runner.RunInput(ctx, target, command, env, input)
}
