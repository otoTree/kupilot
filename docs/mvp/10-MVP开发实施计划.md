# KubePilot MVP 开发实施计划

> 版本：v0.2  
> 日期：2026-07-21  
> 计划周期：18 周，9 个双周迭代（含 Sprint 0）  
> 适用前提：空项目起步，8～10 人核心团队  
> 上游材料：[MVP 研发材料索引](./00-MVP研发材料索引与补齐计划.md)

## 1. 开发启动结论

KubePilot 已具备开始 MVP 开发的条件：产品边界、租户和运营职责、应用交付主流程、部署架构、网络、普通应用卷、权限原则、数据模型、API、状态机、Agent 协议、测试和运维基线已经形成。

当前仍未确定的具体组件补丁版本属于 Sprint 0 技术验证结果，不再是产品方向阻塞项。

本计划以“先完成可运行的纵向链路，再扩展页面与高级能力”为原则。任何迭代都必须交付可验证软件，不以文档完成或页面数量作为唯一进度。

当前实际进度见 [开发进度与验证状态](./12-开发进度与验证状态.md)。迭代是否完成以本文件的退出条件为准，不能以部分页面或单个接口可运行代替。

## 2. MVP 目标

18 周结束时，系统至少能够完成：

```text
一条命令安装中央管理平台
    -> 运营录入主机并自动构建 RKE2 集群
    -> Cluster Agent 自动注册并同步资源
    -> 开通企业、项目、测试和生产环境
    -> 接收外部 CI 的不可变镜像
    -> 运维发布到测试环境
    -> 测试人员提交验证结论
    -> 运维提交生产申请
    -> 审批人审批
    -> 运维执行生产发布
    -> 观察、报告或回滚
    -> 为应用配置域名/TLS和普通持久卷
    -> 全过程权限隔离和审计
```

## 3. 明确排除项

以下能力不进入 18 周 MVP：

- 租户 PostgreSQL/MySQL 自助数据库服务。
- 金丝雀和蓝绿发布。
- 多集群 GSLB 自动容灾。
- GitOps 和完整 CI 构建系统。
- 多云 DNS Provider；P0 只实现 AliDNS。
- Ceph 一键安装；裸机可选 Longhorn。
- 租户 VolumeSnapshot、定时快照和应用一致性备份。
- 复杂计费、支付、发票和收入分析。
- Cilium Cluster Mesh、Submariner 和 Service Mesh。
- Windows Worker、ARM64 和非 Ubuntu 自动建集群。

新增以上范围必须经过变更评审，并明确替换掉哪个现有 P0 工作项。

## 4. 团队配置

### 4.1 推荐团队

| 角色 | 人数 | 主要职责 |
| --- | --- | --- |
| 产品负责人 | 1 | 范围、验收、客户场景和优先级 |
| 技术负责人/架构师 | 1 | 架构、契约、代码评审和关键风险 |
| Go 控制面工程师 | 2 | API、领域模型、任务、发布、权限 |
| Agent/平台工程师 | 1～2 | Agent、Provisioner、Ansible、Kubernetes Controller |
| 前端工程师 | 2 | 租户控制台、运营控制台和交互状态 |
| SRE/交付工程师 | 1 | 安装、Helm、CI/CD、可观测、升级和备份 |
| 测试/质量工程师 | 1～2 | 自动化、E2E、安全、故障和性能测试 |
| 产品设计 | 0.5～1 | 原型补齐、页面状态和设计验收 |

推荐核心投入为 9～11 人。8 人可以执行，但测试、设计和 SRE 需要有人兼任。

### 4.2 小团队换算

| 团队规模 | 预计周期 | 调整建议 |
| --- | --- | --- |
| 9～11 人 | 18 周 | 按本计划执行 |
| 6～8 人 | 22～26 周 | 网络/存储延后一迭代，减少并行工作流 |
| 4～5 人 | 30 周以上 | 先交付 cluster + release 内部版本，不承诺完整企业 MVP |

## 5. 工作流划分

### 5.1 控制面

- IAM、Tenant、Project、Environment。
- Application、Artifact、Release、Approval。
- Placement、Quota、Operation、Audit、Outbox。
- Exposure、Domain、ApplicationVolume。

### 5.2 集群与 Agent

- 主机、凭证引用和跳板机。
- 主机预检、Task Runner 和 RKE2/k3s 构建。
- Agent 注册、mTLS、心跳、命令和资源同步。
- Kubernetes Server-Side Apply、日志和受控会话。

### 5.3 Web 控制台

- 企业租户页面。
- 运营主机、集群和租户页面。
- 异步任务、权限、空态、错误和高风险确认。

### 5.4 平台交付

- Helm Chart、install.sh、kubepilotctl。
- 联网/离线包。
- PostgreSQL、Redis、NATS、对象存储。
- 指标、日志、Trace、备份和升级。

### 5.5 质量与安全

- 单元、集成、契约和 E2E。
- 多租户越权和 Agent 安全。
- 故障注入、性能和容量。
- 安装、升级、备份与恢复演练。

## 6. 建议仓库结构

首期建议使用 Monorepo，统一契约和版本：

```text
kupilot/
├── apps/
│   └── web/                    # React 控制台
├── cmd/
│   ├── api-server/
│   ├── agent-hub/
│   ├── provisioner/
│   ├── worker/
│   ├── scheduler/
│   └── kubepilotctl/
├── agent/
│   └── cluster-agent/
├── internal/
│   ├── iam/
│   ├── tenant/
│   ├── application/
│   ├── release/
│   ├── placement/
│   ├── infrastructure/
│   ├── network/
│   ├── storage/
│   └── audit/
├── api/
│   ├── openapi/
│   └── proto/
├── migrations/
├── deploy/
│   ├── helm/
│   └── offline/
├── playbooks/
├── tests/
│   ├── integration/
│   ├── contract/
│   └── e2e/
└── docs/
```

MVP 使用模块化单体控制面和独立进程，不在一开始拆成大量微服务。

## 7. 迭代计划

### Sprint 0：工程和技术验证（第 1～2 周）

目标：消除影响架构的技术不确定性，建立所有团队可提交代码的基础。

主要任务：

- 初始化 Monorepo、分支策略、CI、Lint、单元测试和制品构建。
- 建立 Go、React、OpenAPI、Protobuf 和数据库迁移框架。
- 建立本地开发环境和 CI Kind/k3d 环境。
- 完成最小 API、Web 和 PostgreSQL 连通。
- 完成 Agent mTLS 注册/心跳 Spike。
- 冻结 RKE2 和 k3s 候选补丁版本；真实 Ubuntu amd64 验证延期为外部验收。
- 验证 AliDNS API、cert-manager DNS-01。
- 验证 Longhorn 三节点安装、PVC 创建、Pod 重建和扩容。
- 形成首版 `compatibility-matrix.md` 和架构 ADR。

退出条件：

- 主分支 CI 全绿。
- 数据库迁移可自动执行和回退测试环境。
- Web 可以调用带 request_id 的 API。
- Agent 使用一次性 Token 注册并发送心跳。
- 确定 RKE2/k3s 候选精确版本和镜像摘要，并标记 `awaiting_external_validation`。
- AliDNS 与 Longhorn Spike 有书面结论。

### Sprint 1：平台领域底座（第 3～4 周）

目标：建立租户隔离、权限、异步任务和审计的公共底座。

主要任务：

- User、Tenant、Member、Role、Permission。
- Project、Environment、Application 基础模型。
- OIDC 和本地 bootstrap 管理员。
- TenantContext 和服务端授权框架。
- Operation、Idempotency-Key、乐观锁和事务 Outbox。
- AuditEvent 追加写入和 request_id/trace_id。
- Web 登录、全局框架、租户/环境上下文。
- 单元、数据库集成和跨租户测试。

退出条件：

- 租户 A 无法读取或写入租户 B 数据。
- 权限修改可以主动失效缓存。
- 异步 Operation 可查询和订阅进度。
- 所有写操作产生审计记录。

### Sprint 2：安装与运行底座（第 5～6 周）

目标：在全新服务器上安装可运行的 KubePilot 控制面。

主要任务：

- Helm Chart、standalone 安装器和 k3s 内置模式。
- kubepilotctl status、verify、diagnose。
- PostgreSQL、Redis、NATS、对象存储连接配置。
- 控制面进程健康检查、指标、日志和 Trace。
- PostgreSQL 备份与恢复脚本基线。
- 离线镜像锁文件和离线包构建框架。
- 初始管理员安全交付流程。

退出条件：

- 安装器逻辑、离线包、CI smoke 和可重复执行测试通过；真实 Ubuntu 安装结果等待外部验收。
- 重复安装不破坏数据库。
- `kubepilotctl status/verify` 可定位依赖异常。
- 完成一次平台 PostgreSQL 备份和恢复演练。

### Sprint 3：主机连接与集群构建（第 7～8 周）

目标：运营人员从页面录入主机并自动构建标准 RKE2 集群。

主要任务：

- Host、CredentialProfile、BastionProfile。
- Vault/KMS 引用和短期凭证租用。
- SSH 密码、私钥、平台密钥和 ProxyJump。
- SSH Host Key 指纹校验。
- 主机连接测试和系统/网络/磁盘预检。
- ProvisioningTask、Step 和隔离 Task Runner。
- 版本化 RKE2 Playbook 和三节点构建。
- 运营主机管理和集群创建任务页面。

退出条件：

- Provisioning 状态机、SSH/Runner 接口、幂等与失败恢复测试通过；三节点 RKE2 真实结果等待外部验收。
- 失败步骤可定位、可重试且日志脱敏。
- 重复提交不重复初始化节点。
- 构建取消后有明确清理结果。

### Sprint 4：Agent 纳管与资源同步（第 9～10 周）

目标：自动构建和已有 Kubernetes 集群均能通过 Agent 纳管。

主要任务：

- 一次性注册 Token、mTLS 证书和轮换。
- gRPC Stream、心跳、sequence 和消息去重。
- Deployment、StatefulSet、Pod、Service、PVC、Event 摘要同步。
- Agent capabilities：K8s、CNI、CSI、Gateway。
- 断线重连、全量重同步和旧 ResourceVersion 处理。
- Cluster、NamespaceBinding 和运营集群详情。
- Agent 最小 RBAC 和安全测试。

退出条件：

- 新集群构建完成后 Agent 自动注册。
- Agent 重启或断网后能够恢复且不重复命令。
- Secret 值、真实凭证不上传控制面。
- 租户侧无法看到主机和真实集群控制面信息。

### Sprint 5：测试环境应用发布（第 11～12 周）

目标：完成不可变制品到测试环境的第一条应用交付链路。

主要任务：

- Artifact 登记、镜像摘要、Commit、扫描和签名元数据。
- Application 环境状态和 Release 草稿。
- PlacementTarget、Quota 和 PlacementReservation。
- 发布预检和不可变 ReleaseSnapshot。
- Agent `apply_release`、滚动发布和状态观察。
- 应用中心、详情、发布向导和测试发布结果。
- 基础 Pod 日志、Event 和指标查询。

退出条件：

- CI Bot 可登记制品但不能执行生产发布。
- 运维可把同一摘要发布到测试环境。
- 配额不足、Agent 离线和镜像不可访问时明确阻断。
- 发布失败不会留下未释放 Reservation。

### Sprint 6：生产审批、报告与回滚（第 13～14 周）

目标：完成企业 B2B 交付的核心治理闭环。

主要任务：

- 测试人员提交验证结论。
- 生产发布申请和 Approval。
- 申请、审批、执行职责分离。
- 发布窗口、二次预检和执行命令。
- 观察状态、暂停、继续、失败和回滚。
- 不可变 ReleaseReport。
- 交付中心、审批详情、发布报告和审计跳转。
- 开发只读权限完整验证。

退出条件：

- 开发人员无法发布或回滚。
- 运维不能批准自己的生产申请。
- 未批准、过期或内容变化的 Release 无法执行。
- 回滚恢复旧版本并产生新记录。
- 完整主线 E2E 自动化通过。

### Sprint 7：网络访问与普通应用卷（第 15～16 周）

目标：让生产应用具备可用入口和基础持久化能力。

主要任务：

- Exposure、Gateway/HTTPRoute 和 Service 编排。
- AliDNS Provider、自动域名和自定义域名验证。
- cert-manager DNS-01、TLS 状态和续期告警。
- DNS、TLS、Gateway、Backend 独立健康诊断。
- StorageProfile、ApplicationVolume 和 VolumeBinding。
- 动态 PVC、已有 PVC、RWO/RWX 能力校验。
- Longhorn 可选裸机配置。
- 扩容、Retain、解绑和永久删除保护。
- 网络访问和配置与存储页面接入真实接口。

退出条件：

- 公网应用通过域名和 TLS 访问且不暴露 Node/Pod IP。
- 自定义域名完成所有权验证。
- Pod 重建后 PVC 数据保留。
- 多副本 Deployment 与 RWO 冲突被阻断。
- VolumeSnapshot 不向租户开放但能力可以识别。

### Sprint 8：加固与首批试用（第 17～18 周）

目标：从功能可用提升到可以进入受控生产试用。

主要任务：

- 完整 E2E、契约、越权和安全测试。
- Agent、NATS、PostgreSQL、CSI、DNS 故障注入。
- API、Agent 连接、资源同步和并发发布压测。
- 联网、离线、重复安装和中断恢复。
- N 到 N+1 升级、应用回退和数据库恢复演练。
- 诊断包、告警、Runbook 和发布说明。
- 原型与实际页面设计验收。
- 首批试用环境部署和问题清单。

退出条件：

- [测试与验收方案](./08-MVP测试与验收方案.md)中的发布准入全部满足。
- 无 P0/P1 阻断缺陷。
- 无已知跨租户、凭证泄露和审批绕过问题。
- 安装、升级、备份、恢复和故障处理完成演练。
- 产品负责人、技术负责人、测试和 SRE 共同签署试用准入。

## 8. 里程碑

| 里程碑 | 时间 | 可演示结果 |
| --- | --- | --- |
| M0 工程可开发 | 第 2 周 | CI、API、Web、Agent 心跳和版本冻结 |
| M1 平台可安装 | 第 6 周 | 新服务器一键安装、状态、诊断和恢复 |
| M2 集群可交付 | 第 10 周 | 三台主机自动创建集群并由 Agent 纳管 |
| M3 测试环境可发布 | 第 12 周 | 外部镜像发布到测试环境 |
| M4 企业交付闭环 | 第 14 周 | 验证、生产审批、发布、报告和回滚 |
| M5 网络与存储可用 | 第 16 周 | 域名/TLS、PVC、扩容和保留 |
| M6 首批试用 | 第 18 周 | 通过安全、故障、升级和恢复准入 |

## 9. 关键依赖

```mermaid
flowchart LR
    Eng[Sprint 0 工程底座] --> IAM[Sprint 1 IAM/租户]
    Eng --> Install[Sprint 2 安装]
    Install --> Provision[Sprint 3 集群构建]
    IAM --> Agent[Sprint 4 Agent 纳管]
    Provision --> Agent
    Agent --> TestRelease[Sprint 5 测试发布]
    IAM --> TestRelease
    TestRelease --> ProdFlow[Sprint 6 生产治理]
    ProdFlow --> NetworkStorage[Sprint 7 网络与存储]
    NetworkStorage --> Hardening[Sprint 8 加固]
```

API、数据库迁移、状态机和权限矩阵在每个迭代开始前完成对应部分评审，不能等开发完成后补文档。

## 10. Epic 清单

| Epic | 内容 | 首个交付 Sprint |
| --- | --- | --- |
| E00 工程效能 | Monorepo、CI、代码质量、契约生成 | S0 |
| E01 身份与租户 | OIDC、Tenant、Project、Environment、RBAC | S1 |
| E02 平台运行 | 安装、依赖、观测、备份、升级 | S2 |
| E03 主机与集群 | SSH、预检、Task Runner、RKE2 | S3 |
| E04 Agent | 注册、mTLS、命令和资源同步 | S4 |
| E05 应用交付 | Artifact、Release、Placement、滚动发布 | S5 |
| E06 企业治理 | Test、Approval、职责分离、Report、Rollback | S6 |
| E07 网络访问 | Gateway、AliDNS、TLS、诊断 | S7 |
| E08 普通应用卷 | StorageProfile、PVC、扩容、Retain | S7 |
| E09 质量安全 | E2E、越权、故障、性能、恢复 | 全程，S8 收口 |

## 11. Definition of Done

任何功能进入 Done 必须同时满足：

- 需求和状态转移已明确。
- OpenAPI/Protobuf 契约已更新。
- 数据库迁移可重复执行。
- 服务端权限和租户隔离完成。
- 关键写操作具备幂等和审计。
- 单元和集成测试通过。
- 前端具备加载、空态、错误和无权限状态。
- 指标、日志和请求 ID 可用于排障。
- 运维或用户文档已更新。
- 没有新增未登记的 P0/P1 缺陷。

仅完成前端页面或仅完成后端接口均不算完成。

## 12. 质量策略

- 每个 Pull Request 执行 Lint、单元测试、迁移测试和契约兼容检查。
- 每日执行核心集成测试。
- 每个 Sprint 执行对应纵向 E2E。
- S3 起每周执行自动建集群测试。
- S5 起每日执行测试环境发布。
- S6 起每日执行完整审批发布链路。
- S8 冻结新功能，只处理质量、性能和交付问题。

## 13. 风险与应对

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 自动建集群组合过多 | 延误 S3/S4 | P0 只支持 Ubuntu 24.04 + 锁定 RKE2 |
| Agent 权限过大 | 严重安全风险 | 命令白名单、命名空间 RBAC、签名和安全测试 |
| Provisioner 不幂等 | 重试破坏节点 | 版本化步骤、输入摘要、锁和清理状态 |
| AliDNS/证书传播不稳定 | 域名长时间处理中 | 独立状态、退避、诊断和人工恢复 |
| Longhorn 性能/稳定性不足 | PVC 体验不稳定 | 仅可选，压测；云/已有集群优先原生 CSI |
| 原型缺少异常状态 | 前端返工 | 按页面交互规范在 Sprint 前补齐 |
| 团队被 P1 功能分散 | 主线延期 | 变更必须替换现有 P0，不允许只增加 |
| 测试集中到最后 | S8 无法收口 | QA 从 Sprint 0 参与，E2E 随功能增长 |

## 14. 管理节奏

- 每日：15 分钟跨工作流同步阻塞项。
- 每周：架构/契约评审，聚焦跨模块变化。
- 每两周：Sprint Review 必须演示真实纵向结果。
- 每两周：范围审查，清理偷偷进入的 P1 能力。
- 每月：安全和故障演练回顾。
- 里程碑：产品、技术、QA、SRE 四方准入。

## 15. 度量指标

项目过程关注：

- 核心 E2E 通过率。
- P0/P1 缺陷数量和平均关闭时间。
- 契约破坏次数。
- 自动建集群成功率。
- Agent 在线率和重连成功率。
- 发布成功率和回滚恢复时间。
- 安装和升级成功率。
- 备份恢复演练结果。

不使用代码行数、页面数量和提交次数评价 MVP 完成度。

## 16. 第一周启动清单

第一个工作周必须完成：

1. 任命产品负责人、技术负责人和各工作流 Owner。
2. 建立 Monorepo 和开发分支策略。
3. 建立 Go/React 项目骨架。
4. 确定数据库迁移工具。
5. 确定 OpenAPI 和 Protobuf 生成流程。
6. 准备可交付给外部验收使用的 Ubuntu 24.04 单机/三节点测试脚本、检查清单和结果模板。
7. 创建 RKE2、k3s、AliDNS、Longhorn 四个技术验证任务。
8. 建立 P0 Epic 和 Sprint 0 看板。
9. 将 P1/P2 需求放入独立 Backlog，不进入当前 Sprint。
10. 确定每周可演示环境和自动化测试环境负责人。

真实 Ubuntu amd64、三节点 RKE2 和 Longhorn 验证不再阻塞代码迭代。相关功能在外部测试完成前统一标记为“实现完成、待外部验证”，不得宣称生产已验证。

## 17. 开工准入

满足以下条件即可正式进入 Sprint 0：

- 团队 Owner 已确认。
- 开发、测试和目标主机环境可用。
- 九份 MVP 工程材料作为当前基线。
- 五项冻结技术决策没有重新开放。
- P0 排除项获得产品负责人确认。
- Sprint 0 技术 Spike 有负责人和完成日期。
