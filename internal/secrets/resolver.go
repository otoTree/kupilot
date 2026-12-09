package secrets

import (
	"context"
	"fmt"
	"strings"
)

type Resolver struct {
	Kubernetes Backend
	Vault      Backend
}

func (r Resolver) Get(ctx context.Context, reference string) ([]byte, error) {
	parsed, err := ParseReference(reference)
	if err != nil {
		return nil, err
	}
	var backend Backend
	switch parsed.Provider {
	case "kubernetes":
		backend = r.Kubernetes
	case "vault":
		backend = r.Vault
	}
	if backend == nil {
		return nil, fmt.Errorf("no Secret backend configured for %s", parsed.Provider)
	}
	value, err := backend.Get(ctx, reference)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), value...), nil
}

type Credential struct {
	Type  string
	Bytes []byte
}

func (r Resolver) Credential(ctx context.Context, typ, reference string) (Credential, error) {
	typ = strings.TrimSpace(typ)
	if typ != "password" && typ != "private_key" && typ != "platform_key" {
		return Credential{}, fmt.Errorf("unsupported credential type %q", typ)
	}
	value, err := r.Get(ctx, reference)
	if err != nil {
		return Credential{}, err
	}
	if len(value) == 0 {
		return Credential{}, fmt.Errorf("credential Secret is empty")
	}
	return Credential{Type: typ, Bytes: value}, nil
}
