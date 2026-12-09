package providers

import "context"

type HostTarget struct {
	Address, Username, CredentialRef, CredentialType, BastionRef, HostKeyFingerprint string
	Port                                                                             int
	Bastion                                                                          *BastionTarget
}

type BastionTarget struct {
	Address, Username, CredentialRef, CredentialType, HostKeyFingerprint string
	Port                                                                 int
}

type CredentialResolver interface {
	Credential(context.Context, string, string) (Credential, error)
}

type Credential struct {
	Type  string
	Bytes []byte
}

type HostCheck struct {
	Name, Status, Message string
}

type SSHRunner interface {
	Test(context.Context, HostTarget) ([]HostCheck, error)
	Run(context.Context, HostTarget, string, map[string]string) (string, error)
	RunInput(context.Context, HostTarget, string, map[string]string, []byte) (string, error)
}

type ClusterProvider interface {
	Apply(context.Context, string, []byte) (string, error)
	Delete(context.Context, string, string, string) error
	Logs(context.Context, string, string, string, int64) ([]byte, error)
}

type DNSRecord struct {
	Name, Type, Value string
	TTL               int
}

type DNSProvider interface {
	Upsert(context.Context, DNSRecord) error
	Lookup(context.Context, string, string) ([]DNSRecord, error)
	Delete(context.Context, DNSRecord) error
}

type VolumeSpec struct {
	Name, StorageClass, AccessMode string
	CapacityBytes                  int64
}

type StorageDriver interface {
	Provision(context.Context, string, VolumeSpec) (string, error)
	Expand(context.Context, string, int64) error
	Delete(context.Context, string, bool) error
}

type AgentTransport interface {
	Command(context.Context, string, string, []byte) (string, error)
}

type Simulator struct {
	Production bool
}

func (s Simulator) Validate() error {
	if s.Production {
		return ErrSimulatorInProduction
	}
	return nil
}
