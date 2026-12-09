# KubePilot Compatibility Matrix

> Status: Sprint 0 candidate baseline. Exact RKE2/k3s patch versions require remote Ubuntu amd64 verification.

| Component | MVP baseline | Verification |
| --- | --- | --- |
| Developer host | macOS ARM64 + Docker Desktop | verified locally |
| Production host OS | Ubuntu Server 24.04 LTS amd64 | awaiting user-run external validation |
| Kubernetes production | RKE2, exact patch pinned per release | awaiting user-run external validation |
| Kubernetes standalone | k3s `v1.32.7+k3s1` | implemented; awaiting user-run Ubuntu external validation |
| Local Kubernetes | kindest/node v1.36.1, digest `sha256:3489c7…ebd5` | image download pending; version pinned |
| Container runtime | containerd | awaiting user-run external validation |
| Public DNS | AliDNS | pending provider test zone |
| Bare-metal storage | Longhorn optional | awaiting user-run three-node validation |
| Database | PostgreSQL 16 | verified image available locally |
| Cache | Redis 7 | verified image available locally |
| Messaging | NATS JetStream 2.11 | pending compose smoke test |

Floating `latest` and `stable` tags are prohibited in release artifacts.
