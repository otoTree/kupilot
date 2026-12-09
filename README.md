# KubePilot

KubePilot 是面向企业的托管 Kubernetes 应用交付平台。仓库当前包含身份与权限底座、运营域主机/集群接口、企业域制品/发布/域名/卷纵向链路，以及可重复的 Compose、kind、Helm 和发布材料自动化。

## 本地开发

本地只使用现有 Docker Desktop、Docker Compose 和 kind，不创建任何 Ubuntu 虚拟机。

```bash
cp .env.example .env.local
make doctor
make dev-up
make test-unit
make test-integration
make test-e2e-local
```

KubePilot 使用独立 Compose 项目 `kupilot-dev` 和高位端口，不占用其他项目的 `5432/6379/9000/9001`。

常用命令：

```bash
make dev-down
make dev-reset
make kind-up
make kind-down
make generate
make test-backup-restore
make release-artifacts
```

详细设计见 [MVP 研发材料](./docs/mvp/00-MVP研发材料索引与补齐计划.md)。
当前实现与待验证项见 [开发进度与验证状态](./docs/mvp/12-开发进度与验证状态.md)。
