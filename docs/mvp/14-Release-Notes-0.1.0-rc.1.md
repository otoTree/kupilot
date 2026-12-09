# KubePilot 0.1.0-rc.1 开发候选说明

本候选用于本地开发和后续真实基础设施验证，不是生产验证版本。

主要内容：

- OIDC、租户上下文、RBAC 缓存、幂等、ETag、Audit/Outbox 和 Operation/SSE。
- 主机、凭证引用、集群 Provisioning Operation 的运营 API。
- 制品、发布、生产审批基础、回滚新建 Release、域名和普通应用卷 API。
- Web 企业交付工作台以及开发 OIDC Headless Playwright 主线。
- Compose 隔离、kind 首装/重装、Helm standalone/kubernetes、Migrator 和依赖 readiness。
- 安全、故障恢复、性能容量、N→N+1、迁移中断与 Helm 回退自动门。
- 13 个固定运行镜像的离线归档、逐镜像 SPDX SBOM、目标平台 config digest 锁、总校验清单、离线 values 和 Linux `kubepilotctl`。
- 独立端口的桌面与 Pixel 7 Playwright、真实 kind Agent 主线和五身份 OIDC 职责分离主线。
- 显式 Kubernetes context、权限 0600、单项 1 MiB 上限和凭证脱敏的诊断包。
- 原生交叉编译和 BuildKit 缓存支持的 Linux amd64 正式重建包；本地复用镜像不能冒充正式候选。
- `make test-release-candidate` 统一执行代码、数据库、浏览器、kind、安全、性能、升级、故障、诊断和制品门。

限制与外部验证见 `13-外部验证与未闭环清单.md`。

状态：`release_candidate_awaiting_external_validation`，不是 `production_validated`。
