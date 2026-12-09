# KubePilot 产品需求与技术架构文档

> 文档版本：v0.7  
> 文档日期：2026-07-21  
> 原型来源：`/Users/hjr/Downloads/ gaibian.pen` 中的 KubePilot 用户控制台与运营控制台  
> 文档性质：基于原型反推。标记为“原型明确”的内容可直接追溯到页面；标记为“架构补全”的内容是使产品可落地所必需的能力；标记为“建议增强”的内容需产品评审后进入范围。
> 存储专项：普通应用卷与后续租户数据库服务的详细设计见 [KubePilot 数据库与有状态存储方案](./KubePilot-数据库与有状态存储方案.md)。
> MVP 工程材料：API、数据库、状态机、Agent、权限、交互、支持矩阵、测试和运维规格见 [MVP 研发材料索引与补齐计划](./mvp/00-MVP研发材料索引与补齐计划.md)。

## 1. 产品概述

### 1.1 产品定位

KubePilot 是面向企业客户的 B2B 托管应用交付平台。平台运营方持有并管理服务器、Kubernetes 集群、网络入口和公共资源池；企业租户购买套餐与资源额度，在平台分配的测试、预发和生产运行环境中完成应用发布、审批、观察、回滚和审计。企业无需持有 kubeconfig、SSH 凭证或真实集群管理权限。

KubePilot 以“应用交付”为租户主视角，将平台成熟的 CI/CD、发布策略、环境隔离、质量门禁和审计经验产品化。租户可以在被授权的区域、逻辑集群或运行环境之间选择部署目标，但真实集群的创建、升级、容量和故障处理始终由平台运营方负责。

平台包含两个相互隔离的工作台：

- 租户控制台：供企业客户管理项目、应用、环境、交付流水线、发布审批、监控、配置、网络访问、成员和审计数据。
- 运营控制台：供平台运营方管理主机、集群、资源池、容量调度、租户分配、套餐定额、域名网关、计量和账单。

### 1.2 产品目标

1. 将镜像制品、测试验证、发布申请、审批、执行、观察和回滚收敛到可视化交付流程。
2. 允许企业在套餐授权的环境、区域和逻辑集群中部署应用，同时隐藏真实主机和集群控制面。
3. 明确开发、测试、运维、审批和审计职责，生产发布支持职责分离。
4. 将测试、预发和生产环境在资源、配置、密钥、网络、权限与发布策略上强隔离。
5. 支持平台运营方统一连接服务器、构建和维护集群，并对租户应用进行容量调度。
6. 通过单条命令完成中央管理平台安装，并支持联网、离线、单机和已有 Kubernetes 等交付环境。
7. 建立从套餐权益、资源预留、用量计量到租户账单的商业化闭环。
8. 对制品、申请、审批、部署、配置变更和回滚提供完整审计链路与发布报告。

### 1.3 核心成功指标

| 方向 | 指标 | 建议目标 |
| --- | --- | --- |
| 交付效率 | 从选择镜像到发起部署的中位时长 | 小于 5 分钟 |
| 发布质量 | 平台发起发布的成功率 | 大于 98% |
| 交付合规 | 生产发布通过审批与策略门禁的覆盖率 | 100% |
| 制品一致性 | 测试验证后以同一镜像摘要晋升生产的比例 | 100% |
| 故障恢复 | 可回滚发布的平均恢复时间 | 小于 10 分钟 |
| 平台稳定性 | 控制台 API 月可用性 | 不低于 99.9% |
| 数据时效 | 集群资源状态同步延迟 | 95% 小于 15 秒 |
| 集群交付 | 满足前置条件的标准集群一次构建成功率 | 大于 95% |
| 自动化 | 从主机连接通过到 3 节点集群可用 | 典型环境小于 30 分钟 |
| 平台交付 | 全新服务器执行安装命令到控制台可访问 | 联网环境小于 15 分钟 |
| 商业化 | 月度用量账单自动生成率 | 100% |
| 安全合规 | 高风险操作审计覆盖率 | 100% |

## 2. 用户与权限角色

### 2.1 租户侧角色

| 角色 | 主要职责 | 默认权限建议 |
| --- | --- | --- |
| 企业管理员 | 管理企业项目、成员、角色、环境策略和审批规则 | 租户治理权限，不含真实集群和平台资源池权限 |
| 运维工程师 / 发布经理 | 创建发布、选择环境/区域/逻辑集群、执行发布、暂停、继续和回滚 | 应用交付写权限；生产操作受审批和策略约束 |
| 发布审批人 | 审核生产发布的版本、变更、风险、窗口和回滚方案 | 审批或驳回，不默认拥有执行权限 |
| 测试人员 | 查看测试环境、流水线和发布结果，提交验证结论 | 测试确认权限，不允许生产部署 |
| 开发人员 | 查看所属应用、制品、流水线、日志、监控和发布报告 | 默认只读；不得执行部署、回滚或修改生产配置 |
| 审计人员 | 查看发布、审批、权限变更和审计记录 | 全租户只读，禁止终端和 Secret 明文访问 |
| CI Bot / 服务账号 | 上报构建制品、测试和扫描结果 | 最小权限、短期凭证、不能绕过人工或策略审批 |

### 2.2 运营侧角色

| 角色 | 主要职责 |
| --- | --- |
| 运营管理员 | 租户开通、停用、模拟登录、套餐和平台配置 |
| 客户经理 | 查看负责租户、套餐、资源水位和扩容需求 |
| 财务人员 | 查看计量结果、生成账单、导出数据和维护支付状态 |
| 平台 SRE | 管理主机、集群、资源池、容量调度、网关、告警和工单 |
| 运营审计员 | 只读查看运营操作与跨租户访问记录 |

### 2.3 权限模型

采用“平台角色 + 租户角色 + 环境/资源范围”的四层权限模型：

- 平台层：区分运营控制台和租户控制台，禁止租户身份访问运营接口。
- 租户层：所有业务数据必须携带 `tenant_id`，服务端强制校验，不能只依赖前端过滤。
- 环境层：测试、预发、生产分别授权；拥有测试发布权限不代表拥有生产发布权限。
- 资源层：权限范围可限定到项目、应用、运行环境、区域、逻辑集群和操作类型。
- Kubernetes 层：平台权限最终映射为受控的 Kubernetes ServiceAccount、Role/ClusterRole 与 RoleBinding。
- 生产职责分离：可配置发起人、审批人、执行人不能是同一人；CI Bot 不允许自行批准生产发布。
- 高风险操作：生产部署、Secret 查看、Pod 终端、删除资源、回滚、租户停用、模拟登录需要二次确认或审批。

租户侧默认职责矩阵：

| 角色 | 查看应用/报告 | 提交测试结论 | 创建发布申请 | 审批生产发布 | 执行已批准发布 | 回滚 | 管理成员与环境策略 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 企业管理员 | 是 | 否 | 否 | 否 | 否 | 否 | 是 |
| 运维工程师 / 发布经理 | 是 | 否 | 是 | 否 | 是 | 是，受高风险策略约束 | 否 |
| 发布审批人 | 是 | 否 | 否 | 是 | 否 | 否 | 否 |
| 测试人员 | 是 | 是 | 否 | 否 | 否 | 否 | 否 |
| 开发人员 | 是，只读 | 否 | 否 | 否 | 否 | 否 | 否 |
| 审计人员 | 是，只读 | 否 | 否 | 否 | 否 | 否 | 否 |

企业管理员可创建自定义角色，但不得授予超出租户、项目、环境和逻辑目标边界的权限。生产环境可选强制三权分立；测试与预发环境可由企业策略允许运维自动执行。

## 3. 产品范围与优先级

### 3.1 版本范围

| 优先级 | 定义 | 主要内容 |
| --- | --- | --- |
| P0 / MVP | 平台可投入首批租户生产使用 | 企业项目与应用、测试/生产环境、镜像制品接入、普通应用卷、可视化 CD、严格 RBAC、发布申请与审批、滚动发布、发布报告、监控日志、配置密钥、网络访问、审计；运营侧一键安装、主机连接、RKE2/k3s 建集群、资源池、租户定额与放置调度；不包含租户数据库服务 |
| P1 | 完成企业级交付和商业化闭环 | 金丝雀/蓝绿发布、自动指标门禁、发布日历、多集群全局流量、计量计费、套餐权益、告警通知、容量治理 |
| P2 | 提升规模化运营与治理能力 | GitOps、成本优化、收入分析、工单、策略治理、跨集群服务网络与调度 |

### 3.2 原型页面追踪

| 原型页面 | 反推能力 | 优先级 |
| --- | --- | --- |
| 01 概览仪表盘 | 环境上下文、资源水位、应用/Pod 状态、最近发布、活跃告警、套餐定额 | P0 |
| 02 应用管理 | 工作负载查询、状态筛选、命名空间筛选、资源摘要 | P0 |
| 03 应用详情 | Pod、日志、终端、监控、事件、YAML、配置、发布历史、回滚 | P0 |
| 04 发布向导 | 不可变制品、目标环境、资源请求、发布策略、健康门禁、生产审批和配额预检 | P0/P1 |
| 05 监控与日志 | 指标时间窗、实时日志、级别过滤、Pod 过滤 | P0 |
| 06 运行环境 | 企业查看测试/预发/生产环境、区域、逻辑目标、资源配额和容量状态；不展示真实集群与节点 | P0 |
| 07 配置与存储 | ConfigMap、Secret、普通应用卷、PVC、逻辑存储等级、扩容、保留和删除保护 | P0 |
| 08 团队与权限 | 企业管理员、开发只读、测试验证、运维发布、生产审批、审计只读和权限矩阵 | P0 |
| 09 审计日志 | 操作人、动作、资源、结果、IP、保留周期 | P0 |
| 12 网络访问 | 集群内、企业内网、公网访问，自动/自定义域名、TLS、入口与源站保护状态 | P0/P1 |
| 13 交付中心 | 发布申请、生产审批、执行进度、测试验证、回滚结果、发布日历和报告入口 | P0/P1 |
| OPS-01 运营总览 | MRR、套餐分布、重点租户资源和月费 | P1 |
| OPS-02 租户管理 | 开通、停用、状态、套餐、资源和费用 | P0 |
| OPS-03 租户详情与定额 | ResourceQuota 下发、实体定额、套餐、计费预览 | P0/P1 |
| OPS-04 套餐管理 | 额度模板、功能开关、定价、使用租户 | P1 |
| OPS-05 计量与计费 | 账单周期、超额费、账单状态、CSV 导出 | P1 |
| OPS-06 主机管理 | SSH/密钥/跳板机连接、主机预检、状态和真实集群归属 | P0 |
| OPS-07 集群创建向导 | RKE2/k3s 模板、节点角色、网络参数、预检和自动构建 | P0 |

原型导航中仍未提供独立页面的模块包括：收入分析、告警与工单、系统设置等。这些模块不应在 MVP 中被默认视为已完成设计。

主机连接、自动建集群和真实集群管理归运营控制台，不向企业租户开放。企业租户的 P0 主线是“制品接入 → 测试发布 → 验证 → 生产申请 → 审批 → 发布 → 观察 → 报告/回滚”。多集群统一域名与高级流量治理作为 P1。

### 3.3 MVP 已冻结技术基线

| 决策项 | MVP 基线 |
| --- | --- |
| 操作系统 | 平台自动建集群统一 Ubuntu Server 24.04 LTS x86_64；其他 OS 后续适配 |
| Kubernetes | 生产使用 RKE2，standalone/开发使用 k3s；每个 KubePilot 版本锁定精确补丁版本，禁止使用浮动 latest/stable |
| 公共 DNS | 首期实现 AliDNS，DNS Provider 保持可插拔；DNSPod 等放入后续 |
| CSI 与存储 | 云上使用云 CSI；已有集群使用现有 StorageClass；平台自建裸机可选 Longhorn；Ceph 作为 P1/专项方案 |
| VolumeSnapshot | P0 只做能力发现与数据模型预留；租户快照、恢复和备份策略放入 P1 |

具体兼容版本、安装参数和验证结果以 [基础设施支持矩阵](./mvp/07-基础设施支持矩阵.md) 及每个版本的发布清单为准。

## 4. 租户控制台需求

### 4.1 全局框架与运行环境上下文（P0）

- 展示产品名称、当前用户、企业、项目和当前运行环境。
- 支持在开发、测试、预发和生产环境间切换；切换后应用、配置、指标、日志和权限范围同步变化。
- 只展示平台分配给该企业的区域、逻辑集群或资源池名称，不展示真实节点、控制面地址、SSH 或 kubeconfig。
- 支持搜索应用、Pod、Service 等资源，并按权限过滤结果。
- 展示当前套餐和 CPU、内存、存储、Pod、席位等额度及用量。
- 当用量达到 80%、90%、100% 时提供不同等级提示，并可发起扩容申请。

验收要点：

- 用户无法通过修改 URL 或请求参数访问未授权项目、环境或逻辑集群。
- 切换环境后，列表、指标、配置、告警和发布目标不得混用其他环境数据。

### 4.2 概览仪表盘（P0，原型明确）

- 汇总运行中应用、Pod、活跃告警和环境配额使用情况，不向租户展示真实节点数量与状态。
- 展示 CPU、内存、存储、网络 I/O 的 24 小时、7 天、30 天趋势。
- 展示 Pod 状态分布，包括 Running、Pending、Failed 等。
- 展示最近发布：应用、版本、策略、状态、时间和进度。
- 展示活跃告警并可跳转到对应应用或 Pod；真实节点故障由运营控制台处理。
- 展示套餐额度与扩容入口。

### 4.3 应用管理（P0，原型明确）

- 以应用/工作负载为主列表，首期支持 Deployment、StatefulSet、DaemonSet、CronJob。
- 展示应用名称、工作负载类型、命名空间、健康状态、Pod 就绪数、镜像版本、CPU/内存用量。
- 支持按运行环境、被授权逻辑集群、命名空间、状态、工作负载类型和关键字筛选。
- 状态至少包含 Running、Updating、Degraded、CrashLoop、Pending、Stopped。
- 支持进入详情、发起部署、扩缩容、重启和删除；删除需高风险确认。
- 应用对象需要与底层多个 Kubernetes 资源建立归属关系，避免只展示单一 Deployment。
- 应用详情必须展示测试、预发和生产各环境当前版本，突出环境版本差异和待晋升制品。

架构补全：需要定义稳定的“应用”标识，建议使用平台 Application CRD 或标准标签 `kubepilot.io/application-id` 关联 Workload、Service、Ingress、ConfigMap 和发布记录。

### 4.4 应用详情与排障（P0，原型明确）

- 概览：副本、重启次数、运行时长、镜像、发布策略、Service 和创建时间。
- Pod 实例：状态、重启次数、CPU、内存、区域/逻辑目标、容器和健康探针结果；真实节点标识仅运营侧可见。
- 日志：选择 Pod/容器、实时跟随、时间范围、关键字、级别和下载。
- 终端：进入指定 Pod/容器执行命令；必须权限校验、限时会话和全量审计。
- 监控：应用、Pod 和容器级 CPU、内存、网络、磁盘及请求指标。
- 事件：展示 Kubernetes Event，按时间和原因聚合重复事件。
- YAML：默认只读；编辑时使用服务端校验、差异预览和 Server-Side Apply。
- 配置：查看挂载的 ConfigMap、Secret、PVC、Service 和 Ingress。
- 发布历史：版本、操作者、时间、策略、结果、变更摘要和回滚入口。
- 回滚：回滚前显示目标版本、镜像、配置差异和影响；执行后生成新的发布记录。

### 4.5 交付中心、发布申请与流水线（P0/P1）

租户侧的核心能力是将已经构建并验证的镜像制品安全地晋升到测试和生产环境。P0 默认接入 GitLab CI、Jenkins、GitHub Actions 或其他 CI 系统产生的镜像、测试与扫描结果，不在首期重新实现完整代码编译系统。

#### 4.5.1 制品与环境晋升

- Artifact 以镜像摘要为不可变标识，标签仅用于展示，不得在不同环境重新解析为不同镜像。
- 同一制品按“测试 → 预发 → 生产”晋升，生产发布必须使用已经通过前置环境验证的同一摘要。
- 展示构建来源、Git Commit、镜像仓库、SBOM、漏洞扫描、测试结果和制品签名。
- 制品状态包括待验证、验证通过、阻断、已废弃和已发布。

#### 4.5.2 可视化交付流水线

标准流水线阶段：

1. 接收制品：校验镜像可访问、签名、扫描和构建元数据。
2. 测试环境部署：由运维执行或按策略自动执行。
3. 自动/人工验证：收集测试报告、探针、日志和指标结果。
4. 生产发布申请：填写目标环境、区域、逻辑集群、发布窗口和回滚方案。
5. 生产审批：审批人查看版本差异、配置差异、风险与验证报告。
6. 执行发布：滚动、金丝雀或蓝绿。
7. 发布观察：在观察窗口检查健康、错误率、延迟和资源水位。
8. 完成或回滚：生成不可变发布报告。

流水线必须可视化展示每个阶段的状态、执行人、开始/结束时间、日志、输入输出、失败原因和可执行动作。

#### 4.5.3 角色与动作限制

- 开发人员只能查看制品、流水线、部署结果、日志、监控和报告，不能执行发布与回滚。
- 测试人员可以提交测试结论，但不能批准或执行生产发布。
- 运维人员可以创建发布申请、执行被批准的发布、暂停、继续和回滚。
- 发布审批人可以审批或驳回生产申请；默认不自动获得执行权限。
- 企业管理员定义环境策略、审批规则、发布窗口和紧急发布权限。

#### 4.5.4 发布目标选择

- 企业选择环境、区域、可用性等级和平台授权的逻辑集群；不选择真实服务器。
- 默认提供“平台自动调度”，由 Placement Service 根据套餐、资源余量、集群健康、区域、维护状态和合规条件选择真实集群。
- 专业运维人员可在被分配的逻辑集群中指定目标，但不能查看或修改真实集群控制面。
- 发布提交时先预留容量，防止并发发布争抢同一资源。

发布向导分为四步：

1. 选择制品：项目、应用、不可变镜像摘要、构建来源、测试/扫描/签名结果和源环境。
2. 目标环境：测试/预发/生产、区域、逻辑集群/自动调度、副本、资源请求与限制、配置引用及访问类型。
3. 发布策略：滚动更新、金丝雀或蓝绿，配置策略参数、健康门禁和观察窗口。
4. 审批确认：展示制品与环境差异、配额、权限、审批链、发布窗口、域名网关预检和回滚方案；生产环境提交审批而非直接部署。

域名、TLS、路径、来源限制等详细网络参数在“网络访问”页面维护，发布向导只选择已验证的访问配置或创建待完善草稿。

发布策略：

| 策略 | 实现 | 优先级 |
| --- | --- | --- |
| 滚动更新 | Kubernetes Deployment RollingUpdate，支持 maxSurge、maxUnavailable、minReadySeconds、progressDeadlineSeconds | P0 |
| 金丝雀发布 | 建议使用 Argo Rollouts，按副本或流量权重分阶段放量 | P1 |
| 蓝绿部署 | 建议使用 Argo Rollouts 或双 Deployment + Service 切换 | P1 |

发布门禁：

- 发布前校验镜像可访问、资源配额、命名冲突、策略参数、权限和必需配置。
- 对内网或公网应用，发布前校验 Gateway、负载均衡器、DNS Zone、域名占用和证书签发能力。
- 发布中监听 Pod 就绪、探针、事件、关键指标和超时。
- 失败时可自动暂停；是否自动回滚由应用策略决定。
- 所有发布动作生成不可变发布记录和审计事件。
- 建议支持幂等请求，避免用户重复点击导致重复发布。
- 发布结束自动生成报告，至少包含制品、环境、目标区域、逻辑集群、申请人、审批人、执行人、阶段耗时、指标变化、配置差异和最终结果。

### 4.6 监控、日志与告警（P0/P1）

- 支持 15 分钟、1 小时、6 小时、24 小时及自定义时间范围。
- 指标包括 CPU、内存、网络吞吐、重启次数、副本就绪率；接入业务指标后可扩展 QPS、延迟和错误率。
- 日志支持实时流、历史查询、Pod/容器选择、Error/Warn/Info 过滤、关键字检索与上下文行。
- 告警可关联租户、集群、命名空间、应用和资源对象。
- P1 支持告警规则、静默、认领、关闭以及邮件、企业微信、钉钉、Webhook 通知。
- 原型中的“实时数据流”不能直接等同于无限日志保留；日志保留周期和费用需由套餐定义。

### 4.7 运行环境与资源配额（P0）

租户不管理真实集群。平台将真实集群、命名空间、网关和资源额度组合为企业可理解的逻辑运行环境。

#### 4.7.1 环境模型

- 默认支持开发、测试、预发和生产环境；企业管理员可在平台允许范围内调整名称和启用状态。
- 每个环境绑定允许使用的区域、逻辑集群、资源配额、网络类型、域名规则、配置与密钥范围。
- 测试与生产使用独立命名空间、配置、Secret、域名和发布权限；高等级套餐可映射到专属集群或专属节点池。
- 环境状态展示可用、容量紧张、维护中、只读和不可用，不展示节点 IP、etcd 或 Kubernetes 控制面。

#### 4.7.2 部署目标

- 企业可以选择环境、区域、可用性等级和被授权的逻辑集群。
- “平台自动调度”作为默认选项；运维人员可在有权限时选择具体逻辑集群。
- 平台展示逻辑目标的可用额度、健康等级、维护窗口、支持的发布策略和网络能力。
- 真实集群映射、节点资源和放置结果仅对运营控制台可见。

#### 4.7.3 资源配额

- 展示套餐总额度、各环境已分配额度、已使用、已预留和可用余额。
- 发布前检查 CPU、内存、存储、Pod、域名和其他权益；通过后创建短期 PlacementReservation。
- 发布完成后预留转为实际用量；失败或取消后释放预留，防止并发超卖。
- 额度不足时向企业运维展示可操作原因和扩容申请入口，不暴露底层集群容量细节。

### 4.8 配置、密钥与存储（P0）

- ConfigMap：列表、查看、创建、编辑、版本历史、挂载引用和未使用检测。
- Secret：列表和引用关系；值默认脱敏，查看明文需单独权限并记录审计。
- 普通应用卷：支持 `emptyDir`、动态创建 PVC、挂载已有 PVC、ConfigMap 和 Secret 卷。
- 应用卷字段包括容量、访问模式、挂载路径、逻辑存储等级、绑定状态、关联应用和保留策略。
- 租户选择“标准持久盘、高性能持久盘、共享文件”等 StorageProfile，不直接接触真实 StorageClass、云卷 ID 和存储管理地址。
- 运营侧维护 StorageProfile 到各集群 StorageClass 的映射，以及 CSI 的扩容、快照、RWX、拓扑和加密能力。
- Deployment 多副本不得默认共享 RWO PVC；每副本独立卷必须使用 StatefulSet 和 `volumeClaimTemplates`。
- 第一期支持受控扩容但不支持 PVC 缩容；生产卷默认 Retain，解绑和永久删除必须二次确认并审计。
- 变更配置时显示受影响工作负载；支持选择是否触发滚动重启。
- 禁止在平台业务库中长期保存 Kubernetes Secret 明文。

第一期只交付普通应用卷管理，不提供企业自助创建 PostgreSQL、MySQL 等租户数据库服务。数据库 Operator、主从切换、时间点恢复和跨区域数据库容灾按照 [KubePilot 数据库与有状态存储方案](./KubePilot-数据库与有状态存储方案.md) 在后续阶段独立建设。平台自身 PostgreSQL 属于控制面基础设施，第一期仍必须具备备份、恢复和升级保护。

### 4.9 网络、域名与服务暴露（P0/P1，原型明确）

#### 4.9.1 设计原则

- 平台不得直接暴露 Node IP、Pod IP 或 Kubernetes API 地址。
- 域名必须解析到可访问入口，因此“隐藏 IP”定义为不暴露源站和节点 IP；公网场景由 CDN/WAF/反向代理对外提供地址。
- 跨集群不等同于必须走公网：能够使用 VPC Peering、专线、VPN、SD-WAN 或 PrivateLink 时优先走私网；确实无法建立私网时才使用公网 TLS/mTLS。
- 南北向用户流量与东西向服务通信分开治理，不能用同一套公开域名替代集群间服务网络。
- 平台产品模型基于 Kubernetes Gateway API；对存量环境允许适配 Ingress。

#### 4.9.2 应用访问类型

| 访问类型 | 平台动作 | 域名与入口 | 优先级 |
| --- | --- | --- | --- |
| 仅集群内 | 创建 ClusterIP Service | 使用 Kubernetes 集群内 DNS，不创建外部入口 | P0 |
| 企业内网 | 创建 Internal LoadBalancer、Gateway/Route | 私有 DNS 指向内网负载均衡器 | P0 |
| 公网访问 | 创建公网 Gateway/Route，可接入 WAF/CDN | 公共 DNS 指向 WAF/CDN 或公网负载均衡器，强制 HTTPS | P0 |
| 多集群访问 | 在多个集群创建入口并配置全局流量策略 | 一个全局域名指向 GSLB/全局负载均衡 | P1 |

协议首期支持 HTTP/HTTPS；TCP/UDP 暴露作为 P1，且必须明确端口、来源网段和负载均衡器类型。

#### 4.9.3 域名池与自动分配

- 平台运营方配置公共和私有 Domain Zone，并绑定 DNS 服务商连接。
- 自动域名建议采用 `{application}.{environment}.{tenant}.{root-domain}`，例如 `payment.prod.acme.apps.example.com`。
- 域名生成前必须执行标准化、长度、保留字、租户唯一性和冲突检查。
- 平台分配域名后创建 DNS 记录、Gateway、HTTPRoute/Ingress 和证书申请，并持续检查解析、证书和后端健康。
- 删除应用时域名先进入冷却期，再释放回域名池，避免域名快速复用造成流量或证书安全问题。
- DNS 服务商首期至少支持一个标准连接器和“生成记录、人工确认”模式；云厂商连接器通过统一接口扩展。

#### 4.9.4 自定义域名

- 租户可绑定自有域名，例如 `pay.acme.com`。
- 平台生成 TXT 校验记录；只有完成域名所有权验证后，才允许创建路由和签发证书。
- 自定义域名需记录验证状态、验证时间、到期时间、DNS 目标和使用应用。
- 同一域名不能跨租户复用；通配符域名需要更高权限和单独安全确认。

#### 4.9.5 TLS 证书

- 每个业务集群安装 cert-manager，默认通过 ACME DNS-01 自动签发和续期证书。
- 支持 Let’s Encrypt、企业内部 CA、云证书服务和客户上传证书。
- 证书私钥保留在实际终止 TLS 的集群或密钥服务，不保存到普通业务数据库。
- 平台展示证书颁发者、覆盖域名、有效期、续期状态和使用网关，并在到期前告警。
- 不建议将一个平台级通配符证书私钥分发到所有租户和集群；优先按租户、域名或集群签发。

#### 4.9.6 公网源站保护

公网 HTTP/HTTPS 推荐链路：

```text
用户 → 公共 DNS → CDN/WAF/全局入口 → 公网 Gateway → Service → Pod
```

- 直接暴露公网 LoadBalancer 时，其公网 VIP 可以被解析和访问，但 Node IP 与 Pod IP 仍不得暴露。
- 启用 CDN/WAF 后，DNS 只对外暴露代理入口；源站安全组、云防火墙或 NetworkPolicy 仅允许代理出口网段访问，防止绕过 WAF 直连源站。
- 支持 WAF、DDoS 防护、来源 IP/CIDR 白名单、速率限制、请求体限制和安全响应头等策略。
- 对 TCP/UDP 服务无法承诺隐藏公网入口 IP，只能通过四层代理、访问控制和加密降低风险。

#### 4.9.7 多集群全局访问（P1）

- 一个应用可绑定多个集群部署目标，并共用一个全局域名。
- 支持按地域、权重、主备和健康状态分流；集群不健康时自动摘除。
- 支持多集群灰度发布，流量权重变化和应用版本变化必须作为同一发布计划审计。
- GSLB 连接器适配 Route53、Cloudflare Load Balancing、阿里云 DNS GTM、腾讯云等；产品层不绑定单一厂商。
- DNS TTL、健康检查周期、故障摘除阈值和恢复阈值必须可配置，并向用户说明 DNS 缓存导致的切换延迟。

#### 4.9.8 跨集群服务通信（P2）

- 优先通过 VPC Peering、专线、VPN、SD-WAN 或 PrivateLink 建立私网互通。
- 服务发现和东西向通信可选 Cilium Cluster Mesh、Submariner 或 Service Mesh，多集群身份认证使用 mTLS。
- 无私网条件时可通过受控公网 Gateway 通信，但必须使用服务身份、mTLS、来源限制和审计，不允许直接暴露 Pod/Node 端口。
- 跨集群网络必须检测 Pod CIDR、Service CIDR 和 DNS 域冲突。

#### 4.9.9 管理与诊断

- 管理 Service、Gateway/Ingress、HTTPRoute、Endpoint、NetworkPolicy、域名、证书和流量策略。
- 展示访问地址、解析状态、入口 IP、后端 Pod、证书、WAF/CDN 和健康状态。
- 连通性诊断覆盖 DNS 解析、TLS 握手、Gateway 路由、Service Endpoint 和后端健康；必须限制目标范围和命令能力。
- 域名、DNS、证书、Gateway 和全局流量的创建、变更与删除全部写入审计日志。

### 4.10 团队与权限（P0）

- 成员邀请、停用、移除、团队归属、最近活跃和状态管理。
- 角色管理和权限矩阵，支持系统角色与租户自定义角色。
- 支持 OIDC 登录；P1 支持 SAML、LDAP/AD 与 SCIM 同步。
- 服务账号支持创建、轮换和吊销 Token，默认采用短期凭证。
- 权限变更实时生效，缓存必须能主动失效。

### 4.11 审计日志（P0）

- 记录时间、操作人、身份类型、动作、资源对象、结果、来源 IP、User-Agent、请求 ID 和变更摘要。
- 支持时间、操作人、操作类型、结果、资源和 IP 筛选。
- 租户侧默认保留 90 天；不同套餐可配置更长周期。
- 审计记录只允许追加，不允许业务管理员编辑或删除。
- Pod 终端需额外记录会话开始/结束、目标容器和命令审计策略。

## 5. 运营控制台需求

### 5.1 运营总览（P1）

- 展示活跃租户、套餐分布、月度经常性收入 MRR、订阅收入、超额用量收入。
- 展示重点租户 CPU、内存、席位、套餐和预计月费。
- 支持按月份、套餐、客户经理和租户状态筛选。
- 财务指标必须来自结算快照，不能直接使用实时资源指标计算历史账单。

### 5.2 租户生命周期（P0）

- 状态包括待开通、活跃、已停用、已关闭。
- 开通租户时创建租户标识、初始管理员、套餐权益、默认定额和审计上下文。
- 停用租户时禁止新写操作和新发布，但保留只读访问与数据导出窗口。
- “模拟登录”必须使用受控的身份代理：展示醒目标识、限制高风险操作并记录运营人员真实身份。
- 支持客户经理、合同信息和服务到期日等运营字段（架构补全）。

### 5.3 主机、集群与平台资源池（P0/P1）

真实基础设施仅由平台运营方管理：

- 主机池字段包括名称、IP/域名、SSH 端口、操作系统、CPU、内存、磁盘、地域、可用区、资源池和状态。
- 支持 SSH 密码、私钥、平台生成密钥、跳板机和反向 Bootstrap Agent 接入。
- 集群构建前检查系统、sudo、时间、Swap、内核、端口、网络、CIDR、磁盘和残留运行时。
- 生产默认采用 RKE2 高可用集群，开发或边缘场景可采用 k3s；集群模板和 Playbook 必须版本化。
- 构建过程包括系统初始化、容器运行时、控制面、Worker、CNI、CSI、Gateway、Metrics、Cluster Agent 和健康检查。
- P0 支持新增/移除 Worker、节点封锁驱逐、Agent 升级和连接修复；P1 支持控制面扩容、Kubernetes 升级、证书轮换和 etcd 备份恢复。
- 集群归属平台资源池，状态和容量只在运营侧展示；租户只能看到被分配的逻辑运行环境。

### 5.4 容量、放置调度与租户定额（P0/P1）

- 管理 CPU、内存、存储、Pod、命名空间、成员、集群和应用数量定额。
- P1 可增加公网域名、自定义域名、公网负载均衡器、WAF/CDN 流量和跨集群入口数量定额。
- 资源定额下发为 Kubernetes ResourceQuota；建议同时下发 LimitRange。
- 调高定额可立即生效；调低时若低于当前用量必须阻止或进入整改流程。
- 定额变更需要记录变更前后值、原因、操作者和生效结果。
- 平台资源池需要校验租户定额总和与底层实际可售资源，避免超卖失控。
- Placement Service 根据环境、区域、可用性、套餐、集群健康、维护状态、资源余量和合规标签选择真实集群。
- 调度前创建 PlacementReservation；部署成功转为实际占用，失败、超时或取消后自动释放。
- 支持共享集群的命名空间隔离和 Enterprise 专属集群/节点池，但两者均由平台 SRE 管理。

### 5.5 套餐与权益（P1）

- 套餐包含基础价格、计费周期、额度模板、功能开关、日志/审计保留周期和 SLA。
- 原型套餐：Starter、Pro、Enterprise；Enterprise 支持自定义定额。
- 功能开关包括滚动发布、监控告警、公网暴露、自定义域名、WAF/CDN、金丝雀、多集群全局入口、专属客户经理和 SLA。
- 套餐版本必须不可变；修改套餐时创建新版本，已有租户可选择保持旧版本或迁移。
- 套餐变更需定义立即生效或下一计费周期生效，并处理按比例计费。

### 5.6 计量与计费（P1）

- 按计费周期生成租户账单，区分套餐费、超额费、增值服务和调整项。
- 用量维度至少包括 CPU 核时、内存 GiB 时、存储 GiB 月、日志量、集群数和席位数；P1 可增加公网出站流量、CDN 流量、WAF 请求数、全局流量入口和证书增值服务。
- 计量数据经过采集、去重、聚合、封账后才能进入账单。
- 账单状态包括草稿、待支付、已支付、已逾期、已作废。
- 支持 CSV 导出；对接支付、发票和财务系统作为后续集成。
- 货币计算使用定点小数，严禁使用二进制浮点数。

## 6. 核心业务流程

### 6.1 企业应用交付与生产晋升

```mermaid
sequenceDiagram
    actor Dev as 开发人员
    participant CI as 外部 CI / Registry
    actor Ops as 企业运维
    actor Approver as 发布审批人
    participant KP as KubePilot 交付控制面
    participant Place as Placement Service
    participant Agent as Cluster Agent
    participant K8s as Kubernetes

    Dev->>CI: 提交代码并生成不可变镜像
    CI->>KP: 上报镜像摘要、测试、扫描与签名结果
    Ops->>KP: 选择测试环境并创建发布
    KP->>Place: 检查额度并选择实际集群
    Place-->>KP: 返回逻辑目标和资源预留
    KP->>Agent: 部署同一镜像摘要到测试环境
    Agent->>K8s: 执行发布并回传状态
    Ops->>KP: 提交生产晋升申请
    Approver->>KP: 审核环境差异、风险和回滚方案
    KP->>Agent: 在批准窗口执行生产发布
    Agent-->>KP: 回传阶段、指标与事件
    KP-->>Dev: 提供只读发布结果与报告
    KP-->>Ops: 完成发布或提供回滚动作
```

生产环境必须复用测试验证过的同一镜像摘要。开发人员可以查看全部结果，但无权触发部署或回滚。

### 6.2 平台裸机自动构建与纳管

```mermaid
sequenceDiagram
    actor Admin as 平台 SRE
    participant Web as 运营控制台
    participant CP as 平台控制面
    participant Runner as 隔离任务 Runner
    participant Host as 裸机服务器
    participant Agent as 集群 Agent
    participant K8s as Kubernetes API

    Admin->>Web: 录入主机和 SSH/密钥/跳板机配置
    Web->>CP: 测试连接并执行主机预检
    CP->>Runner: 创建短期隔离任务
    Runner->>Host: SSH 检查 sudo、系统、网络和资源
    Host-->>Runner: 返回脱敏预检结果
    Admin->>Web: 分配节点角色并确认创建
    CP->>Runner: 下发集群模板和短期凭证
    Runner->>Host: 安装 RKE2/k3s 并组建集群
    Runner->>K8s: 安装 CNI、存储、Ingress 和 Agent
    Agent->>CP: mTLS 注册并上报集群信息
    CP->>Agent: 下发权限与同步任务
    Agent->>K8s: 建立 Informer 并同步资源
    Runner-->>CP: 销毁临时凭证并完成任务
    CP-->>Web: 集群进入已纳管状态
```

对于已有 Kubernetes 集群，跳过主机连接和集群构建步骤，管理员执行一次性 Helm 命令安装 Agent 后直接进入 mTLS 注册和资源同步阶段。

对于中央平台无法主动访问的内网服务器，服务器先通过一次性命令安装 Bootstrap Agent，再由 Bootstrap Agent 建立出站连接并执行同一套预检和构建计划。

### 6.3 发布与回滚

```mermaid
flowchart LR
    A[选择应用与镜像] --> B[权限、镜像、配额预检]
    B -->|失败| C[返回可操作错误]
    B -->|通过| D[创建不可变发布记录]
    D --> E[Agent 执行发布]
    E --> F{健康门禁通过?}
    F -->|是| G[完成并写入审计]
    F -->|否| H[暂停发布并告警]
    H --> I{策略允许自动回滚?}
    I -->|是| J[生成回滚发布]
    I -->|否| K[等待人工继续或回滚]
```

### 6.4 租户开通、计量与账单

```mermaid
flowchart LR
    A[运营开通租户] --> B[绑定套餐版本]
    B --> C[生成权益和默认定额]
    C --> D[下发 ResourceQuota]
    D --> E[周期采集资源用量]
    E --> F[去重与小时/月度聚合]
    F --> G[计费周期封账]
    G --> H[计算套餐费与超额费]
    H --> I[生成账单]
    I --> J[导出或对接财务系统]
```

## 7. 核心数据模型

| 实体 | 关键字段 | 说明 |
| --- | --- | --- |
| Tenant | id、slug、status、plan_subscription_id | 租户边界 |
| User / Identity | id、idp_subject、status | 人员或外部身份 |
| Team | id、tenant_id、name | 团队归属 |
| Role / Permission | scope、action、resource_type | 平台与租户 RBAC |
| Project | id、tenant_id、name、status | 企业项目边界 |
| Environment | id、project_id、type、region_policy、status | 开发/测试/预发/生产运行环境 |
| Artifact | id、application_id、image_digest、commit、scan_status | 不可变镜像或发布制品 |
| Pipeline / PipelineRun | id、application_id、stages、status、run_id | CI/CD 流水线定义与运行实例 |
| Approval | id、release_id、approver、decision、decided_at | 发布审批与职责分离 |
| PlacementTarget | id、environment_id、logical_cluster_id、region、capabilities | 企业可选择的逻辑部署目标 |
| PlacementReservation | id、release_id、target_id、resources、expires_at | 部署前短期资源预留 |
| Host | id、platform_scope、address、os、arch、status | 平台运营方持有的裸机或虚拟机资源 |
| CredentialProfile | id、platform_scope、type、secret_ref、scope | 平台 SSH/密钥连接配置，只保存密钥系统引用 |
| BastionProfile | id、platform_scope、host、credential_ref | 平台跳板机连接配置 |
| ClusterTemplate | id、distribution、version、network、addons | 平台 k3s/RKE2 集群模板 |
| ProvisioningTask | id、platform_scope、cluster_id、status、idempotency_key | 平台集群构建或变更任务 |
| ProvisioningStep | task_id、host_id、step、status、sanitized_log_ref | 可重试的主机级执行步骤 |
| Cluster | id、platform_scope、agent_id、template_id、version、status | 平台运营方持有的真实集群 |
| NamespaceBinding | environment_id、cluster_id、namespace、quota | 运行环境到真实命名空间的映射 |
| Application | id、project_id、name、owner_team、status | 企业应用抽象，不直接等同于集群 |
| WorkloadRef | application_id、api_version、kind、name、uid | Kubernetes 对象映射 |
| StorageProfile | name、class_mapping、access_modes、capabilities | 租户可见的逻辑存储等级及集群映射 |
| ApplicationVolume | application_id、environment_id、type、capacity、mount_path、retention | 普通应用卷声明 |
| VolumeBinding | volume_id、cluster_id、namespace、pvc_name、pv_uid、status | 平台卷与 Kubernetes PVC/PV 映射 |
| Release | id、application_id、environment_id、artifact_id、strategy、status、revision | 不可变发布记录 |
| ReleaseSnapshot | release_id、manifest、image_digest、config_refs | 发布快照与回滚依据 |
| ReleaseReport | release_id、stage_results、metrics_delta、operator、result | 发布完成报告 |
| Exposure | id、application_id、environment_id、type、protocol、port、status | 应用的集群内、内网、公网或多集群暴露配置 |
| DomainZone | id、tenant_scope、visibility、root_domain、provider_id | 公共或私有域名池 |
| DNSProvider | id、type、secret_ref、capabilities | DNS/GSLB 服务商连接，只保存凭证引用 |
| DomainBinding | id、exposure_id、fqdn、ownership_status、cooldown_until | 自动或自定义域名绑定 |
| GatewayBinding | id、cluster_id、gateway_ref、route_ref、origin_address | 集群入口与路由映射 |
| Certificate | id、domain_binding_id、issuer、secret_ref、expires_at、status | TLS 证书元数据和密钥引用 |
| GlobalTrafficPolicy | id、domain_binding_id、strategy、targets、health_policy | 多集群全局流量策略 |
| NetworkConnection | id、type、source_cluster、target_cluster、status | VPN/专线/集群网格等跨集群连接 |
| QuotaPolicy | tenant_id、environment_id、resource、limit、effective_at | 租户和环境定额 |
| Plan / PlanVersion | price、entitlements、quota_template | 套餐和不可变版本 |
| UsageSample | tenant_id、metric、value、timestamp、source_id | 原始计量样本 |
| UsageAggregate | period、metric、quantity、sealed_at | 聚合与封账数据 |
| Invoice | tenant_id、period、amount、status | 账单 |
| AuditEvent | actor、action、resource、result、request_id | 追加式审计 |
| Alert | source、severity、status、labels | 告警实例 |

所有租户业务表必须能够通过直接字段或项目/环境关系追溯到 `tenant_id`；关键唯一索引包含租户维度。Host、Cluster、CredentialProfile 等平台资源不属于租户表，通过 Environment、NamespaceBinding 和 PlacementTarget 建立分配关系。连接凭证只保存 Vault/KMS 中的 `secret_ref`。集群同步对象保存 Kubernetes UID 和 ResourceVersion，防止对象重建后错误关联。

## 8. 技术架构

### 8.1 架构原则

1. Kubernetes 操作由 Go 控制面和集群 Agent 完成，前端不得直接持有 kubeconfig。
2. 集群 Agent 主动向平台建立出站连接，降低防火墙和私网接入成本。
3. 主机、真实集群、SSH 和 Cluster Agent 仅属于平台运营域；租户 API 不提供集群创建或节点管理能力。
4. 企业交付以不可变 Artifact、Environment、Release 和 Approval 为核心，测试到生产只允许晋升同一制品摘要。
5. SSH 或 Bootstrap Agent 只用于主机初始化和集群生命周期任务；集群建成后的常规管理优先通过 Cluster Agent 完成。
6. 每个主机任务在隔离 Runner 中执行，使用短期凭证，日志脱敏，任务结束后销毁执行环境。
7. 平台数据库保存业务状态、策略和快照；Kubernetes API 是实时运行状态的事实来源。
8. 所有写操作具备租户校验、环境校验、权限校验、幂等键、审计和可追踪请求 ID。
9. 域名、DNS、证书、Gateway 和全局流量策略由平台声明式编排；公网入口不得直接暴露 Node/Pod/Kubernetes API。
10. MVP 优先采用模块化单体控制面与独立异步 Worker，达到规模阈值后再拆分微服务。

### 8.2 总体架构图

```mermaid
flowchart TB
    subgraph Client[访问层]
        TenantWeb[租户控制台]
        OpsWeb[运营控制台]
        CLI[CLI / CI 集成]
    end

    subgraph ControlPlane[KubePilot 控制面]
        Gateway[API Gateway / BFF]
        IAM[IAM 与权限]
        TenantSvc[租户、套餐与权益]
        AppSvc[项目、应用与环境]
        ArtifactSvc[制品与供应链元数据]
        PipelineSvc[交付流水线与发布]
        ApprovalSvc[审批、策略与报告]
        PlacementSvc[容量预留与放置调度]
        ClusterSvc[集群与 Agent Hub]
        ProvisionSvc[主机与集群构建]
        DomainSvc[域名、网关与流量]
        Runner[隔离任务 Runner]
        ObsSvc[监控、日志与告警]
        BillingSvc[计量与计费]
        AuditSvc[审计与通知]
        Worker[异步任务 Worker]
    end

    subgraph Data[平台数据层]
        PG[(PostgreSQL)]
        Redis[(Redis)]
        NATS[(NATS JetStream)]
        Object[(S3 / MinIO)]
        Vault[(Vault / KMS)]
    end

    subgraph Observability[可观测数据]
        Prom[Prometheus / Thanos]
        Loki[Loki]
        OTel[OpenTelemetry Collector]
    end

    subgraph Managed[纳管 Kubernetes 集群]
        Agent[KubePilot Agent]
        KAPI[Kubernetes API]
        Ingress[Gateway / Ingress]
        Cert[cert-manager]
        Rollouts[Argo Rollouts 可选]
    end

    subgraph Network[域名与流量入口]
        PublicDNS[公共 DNS / GSLB]
        PrivateDNS[私有 DNS]
        Edge[CDN / WAF / 全局入口]
    end

    subgraph Hosts[待构建服务器]
        Bastion[跳板机 可选]
        RawHost[裸机 / 虚拟机]
        Bootstrap[Bootstrap Agent 可选]
    end

    TenantWeb --> Gateway
    OpsWeb --> Gateway
    CLI --> Gateway
    Gateway --> IAM
    Gateway --> TenantSvc
    Gateway --> AppSvc
    Gateway --> ArtifactSvc
    Gateway --> PipelineSvc
    Gateway --> ApprovalSvc
    PipelineSvc --> PlacementSvc
    Gateway --> ClusterSvc
    Gateway --> ProvisionSvc
    Gateway --> DomainSvc
    Gateway --> ObsSvc
    Gateway --> BillingSvc
    AppSvc --> NATS
    ArtifactSvc --> NATS
    PipelineSvc --> NATS
    ApprovalSvc --> NATS
    PlacementSvc --> NATS
    ProvisionSvc --> NATS
    ProvisionSvc --> Vault
    ProvisionSvc --> Runner
    DomainSvc --> Vault
    Runner -->|SSH/密钥| Bastion
    Bastion --> RawHost
    Runner -->|直接 SSH| RawHost
    Bootstrap -->|出站 mTLS| ProvisionSvc
    RawHost --> Bootstrap
    Runner -->|安装| Agent
    ClusterSvc <-->|mTLS gRPC/WebSocket| Agent
    DomainSvc -->|DNS API| PublicDNS
    DomainSvc -->|Private DNS API| PrivateDNS
    PublicDNS --> Edge
    Edge --> Ingress
    PrivateDNS --> Ingress
    Agent --> Ingress
    Agent --> Cert
    Agent --> KAPI
    Agent --> Rollouts
    OTel --> Prom
    OTel --> Loki
    ObsSvc --> Prom
    ObsSvc --> Loki
    IAM --> PG
    TenantSvc --> PG
    AppSvc --> PG
    BillingSvc --> PG
    AuditSvc --> PG
    Worker --> NATS
    Worker --> Object
    Gateway --> Redis
```

### 8.3 推荐技术栈

| 层级 | 推荐技术 | 选择理由 |
| --- | --- | --- |
| Web 前端 | React + TypeScript + Vite | 适合复杂管理后台，组件生态成熟 |
| 状态与请求 | TanStack Query、Zustand、React Router | 分离服务端状态与轻量本地状态 |
| 图表与终端 | ECharts、xterm.js、Monaco Editor | 指标图表、Pod 终端、YAML 编辑 |
| 控制面后端 | Go、Gin/Chi、gRPC | 与 Kubernetes 生态一致，适合高并发流式连接 |
| Kubernetes SDK | client-go、controller-runtime、dynamic client | Informer、控制循环与 CRD 支持 |
| 主机自动化 | Ansible Runner + 版本化 Playbook | SSH 连接、系统预检、RKE2/k3s 安装与幂等重试 |
| Kubernetes 发行版 | 生产默认 RKE2；单机/开发默认 k3s | 简化私有化、离线和高可用集群交付 |
| 凭证管理 | Vault 或云 KMS/Secrets Manager | SSH 密码、私钥、注册 Token 加密与短期租用 |
| 发布能力 | 原生 Deployment；P1 接入 Argo Rollouts | 覆盖滚动、金丝雀、蓝绿 |
| 流水线编排 | P0 接入外部 CI 制品；可选 Tekton/Argo Workflows 执行交付阶段 | 可视化阶段、重试、审批和结果归档 |
| 制品供应链 | OCI Registry/Harbor 连接器、Cosign、SBOM 与漏洞扫描结果接入 | 保证测试到生产的制品不可变与可追溯 |
| 策略与审批 | 内置策略引擎；P1 可接 OPA | 环境权限、发布窗口、职责分离和质量门禁 |
| 应用入口 | Kubernetes Gateway API；兼容 Ingress；默认可选 Envoy Gateway/NGINX | 统一内网、公网和多集群路由模型 |
| DNS 自动化 | 平台 DNS Provider 接口；可复用 ExternalDNS 能力 | 自动创建公共/私有 DNS 记录并适配云厂商 |
| TLS 证书 | cert-manager + ACME DNS-01/企业 CA | 自动签发、续期和证书状态管理 |
| 公网防护 | 云 WAF/CDN 或兼容反向代理 | 隔离源站、限流和安全防护 |
| 跨集群网络 | VPC/VPN/专线优先；P2 可选 Cilium Cluster Mesh、Submariner、Service Mesh | 区分用户入口与东西向服务通信 |
| 主数据库 | PostgreSQL | 事务、JSONB、租户数据和计费数据 |
| 缓存与会话 | Redis | 权限缓存、短期状态、分布式限流 |
| 消息与任务 | NATS JetStream | 部署简单，适合事件、任务和状态传播 |
| 对象存储 | S3 兼容存储 / MinIO | 导出文件、归档、发布制品和长期审计归档 |
| 应用持久存储 | CSI + 云块存储/Ceph RBD；共享文件按需使用 CephFS/NFS | 普通应用 PVC、动态供应、扩容和拓扑感知；租户数据库服务后续独立建设 |
| 指标 | Prometheus + Thanos（规模化后） | Kubernetes 标准指标体系和长期存储 |
| 日志 | Loki + Promtail/Alloy | 与 Kubernetes 标签体系结合，成本可控 |
| 链路 | OpenTelemetry | 统一 Trace、Metric、Log 上下文 |
| 身份 | OIDC；可接 Keycloak/企业 IdP | 支持企业单点登录和身份联邦 |
| 安装与部署 | `install.sh` + `kubepilotctl` + Helm；单机模式使用 k3s；GitOps 可选 Argo CD | 对外提供一条命令，对内保持可升级、可检查的标准化交付 |

### 8.4 服务模块划分

MVP 建议部署为 6 类进程，而不是立即拆成大量微服务：

- `api-server`：REST/BFF、IAM、项目、环境、应用、制品、审批、域名、套餐和审计写入。
- `agent-hub`：Agent 注册、心跳、mTLS 长连接、命令下发和状态流。
- `provisioner`：主机连接测试、预检、集群计划、凭证租用和任务状态机。
- `task-runner`：按任务临时创建的隔离执行容器，运行版本化 Ansible Playbook。
- `worker`：流水线与发布编排、报告生成、用量聚合、账单、通知和导出任务。
- `scheduler`：Placement、资源预留回收、周期同步、定额下发、计量封账和数据清理。

代码内部按领域模块隔离；当 Agent 长连接、日志查询或计费任务成为瓶颈时，可独立拆分对应服务。

### 8.5 企业应用交付架构

```mermaid
flowchart LR
    CI[GitLab/Jenkins/GitHub Actions] --> Artifact[Artifact Service]
    Registry[OCI Registry / Harbor] --> Artifact
    Artifact --> Pipeline[Pipeline Service]
    Pipeline --> Policy[Policy & Approval]
    Policy --> Placement[Placement & Reservation]
    Placement --> Release[Release Orchestrator]
    Release --> Agent[Cluster Agent]
    Agent --> K8s[Kubernetes Workload]
    K8s --> Observe[Prometheus / Loki / Events]
    Observe --> Release
    Release --> Report[Release Report]
    Report --> Audit[Audit Event Store]
```

- Artifact Service 接收外部 CI 上报的镜像摘要、Commit、测试、扫描、SBOM 和签名结果。
- Environment Service 管理测试、预发和生产环境差异，禁止生产直接引用未经前置环境验证的制品。
- Pipeline Service 保存阶段模板与运行状态；P0 重点实现 CD，可通过连接器读取外部 CI 结果。
- Approval/Policy 检查角色、职责分离、发布窗口、扫描门槛、测试结论、配置差异和紧急发布条件。
- Placement 在企业可见的逻辑目标与平台真实集群之间完成映射、容量预留和失败释放。
- Release Orchestrator 通过 Agent 执行滚动发布，并在观察期采集指标、日志和事件；P1 接入 Argo Rollouts。
- Report Service 生成面向开发、测试、运维和审计的只读发布报告。

### 8.6 主机连接与集群构建架构

- `provisioner` 只编排任务，不直接在 API 进程中执行 SSH 命令。
- 每个构建任务创建独立 `task-runner` Pod，设置租户、网络、CPU/内存、超时和并发限制。
- Runner 从 Vault/KMS 获取短期凭证，运行固定版本、经过签名的 Ansible Playbook；禁止管理员提交任意 Shell 脚本。
- SSH 支持密码、用户私钥、平台生成密钥和 ProxyJump 跳板机；默认要求记录并校验 SSH Host Key 指纹。
- 平台生成密钥时只展示公钥供服务器授权；私钥在密钥系统内生成或加密保存，并在集群建成后按策略吊销。
- 任务状态机至少包括 Pending、Prechecking、Ready、Running、Paused、Failed、Succeeded、Cancelled。
- 每个步骤具备输入摘要、目标主机、超时、重试策略、幂等标识和清理动作。
- 任务日志在进入消息队列、对象存储和前端前统一脱敏，过滤密码、私钥、Token、Registry 凭证和 Kubernetes Join Token。
- Bootstrap Agent 使用一次性 Token 注册，通过出站 mTLS 获取构建计划，适用于 NAT 或防火墙后的服务器；完成 Cluster Agent 安装后应自动卸载或转为受限维护模式。
- 集群模板和 Playbook 必须版本化；已创建集群保留使用版本，以支持一致的扩容、升级和恢复。

### 8.7 集群 Agent 设计

- Agent 使用 Helm 安装，每个纳管集群一套，可部署为 Deployment。
- 使用一次性注册码完成首次注册，随后签发短周期客户端证书并自动轮换。
- Agent 通过出站 mTLS gRPC 流连接 Agent Hub；网络受限时可回退为 HTTPS 长轮询。
- 使用 Shared Informer 监听授权范围内的资源变化，将摘要和事件增量上报。
- 接收控制面的期望状态，使用 Server-Side Apply 操作 Kubernetes API。
- 对 Pod exec、日志流等临时会话建立带权限和超时控制的反向通道。
- Agent ServiceAccount 遵循最小权限；集群级和命名空间级能力可分开授权。
- 命令具备 `command_id`、租户、目标集群、过期时间和签名，Agent 进行幂等处理。

### 8.8 多租户与环境隔离

- 平台数据隔离：共享 PostgreSQL 库表、强制 `tenant_id`、仓储层自动注入租户条件；高安全场景可使用 PostgreSQL Row-Level Security。
- Kubernetes 隔离：默认一个租户对应一个或多个命名空间；Enterprise 可绑定专属集群。
- 环境隔离：测试、预发和生产使用独立 NamespaceBinding、配置、Secret、域名与权限策略。
- 资源隔离：ResourceQuota + LimitRange；P1 增加 NetworkPolicy 和准入策略。
- 权限隔离：租户 RBAC 映射到允许的集群和命名空间，所有 Agent 命令携带授权上下文。
- 观测隔离：Prometheus/Loki 查询必须注入 tenant、cluster、namespace 标签条件，禁止用户提交任意后端查询表达式绕过隔离。

### 8.9 可观测架构

- Kubernetes 指标通过 Prometheus 或云厂商托管 Prometheus 采集。
- 多集群场景可使用 Thanos Query/Federation 统一查询，并以 tenant/cluster 标签隔离。
- 日志由 Grafana Alloy/Promtail 或 OpenTelemetry Collector 发送到 Loki。
- 控制面自身必须具备 RED 指标、分布式追踪、结构化日志和统一 request_id。
- 告警规则可由 PrometheusRule 或平台规则服务管理；平台保存业务状态，告警引擎负责计算。
- 日志查询和终端属于高成本、高风险能力，需要并发限制、查询时间窗限制和审计。

### 8.10 网络、域名与多集群流量架构

#### 8.10.1 单集群访问路径

```mermaid
flowchart LR
    User[用户] --> DNS{域名解析}
    DNS -->|内网域名| PrivateLB[Internal LoadBalancer]
    DNS -->|公网域名| Edge[CDN / WAF]
    Edge --> PublicLB[Public LoadBalancer]
    PrivateLB --> Gateway[Gateway / Ingress]
    PublicLB --> Gateway
    Gateway --> Service[Kubernetes Service]
    Service --> Pod[Pod]
```

- 仅集群内应用停留在 Service 层，不创建 DNS、LoadBalancer 或 Gateway Route。
- 内网应用使用私有 DNS 和 Internal LoadBalancer，入口地址仅在企业网络内可达。
- 公网应用优先使用 CDN/WAF 代理入口；如果直接解析到 Public LoadBalancer，需要明确向用户展示其公网 VIP 可见。
- Gateway Route 以租户、命名空间和应用作为所有权标签，Agent 只允许在授权范围内修改。

#### 8.10.2 域名编排流程

```mermaid
sequenceDiagram
    actor User as 应用管理员
    participant Web as KubePilot
    participant Domain as Domain Service
    participant DNS as DNS Provider
    participant Agent as Cluster Agent
    participant Cert as cert-manager
    participant GW as Gateway

    User->>Web: 选择访问类型和自动/自定义域名
    Web->>Domain: 提交 Exposure 配置
    Domain->>Domain: 校验权限、域名冲突和 Provider 能力
    Domain->>DNS: 创建或验证 DNS 记录
    Domain->>Agent: 下发 Service、Gateway 和 Route 期望状态
    Agent->>GW: 创建或更新路由
    Agent->>Cert: 创建 Certificate/Issuer 请求
    Cert-->>Agent: 更新 Certificate 状态
    Agent-->>Domain: 回报签发与续期状态
    Domain->>Domain: 执行 DNS、TLS、路由和后端健康检查
    Domain-->>Web: 返回域名可用状态
```

- Domain Service 保存业务期望状态，DNS Provider 和 Kubernetes 对象是外部执行结果；两者通过周期校准保持一致。
- DNS 和证书操作必须幂等，Provider 超时后通过查询实际记录判断结果，避免重复创建。
- 自定义域名在 TXT 验证完成前不得进入可用状态。
- 发布回滚默认保留域名和入口，只切换后端版本，防止 DNS 抖动。

#### 8.10.3 多集群全局入口

```mermaid
flowchart TB
    User[用户] --> GlobalDomain[全局业务域名]
    GlobalDomain --> GSLB[GSLB / Global Load Balancer]
    GSLB -->|地域/权重/健康| GW1[集群 A Gateway]
    GSLB -->|地域/权重/健康| GW2[集群 B Gateway]
    GW1 --> App1[应用版本 A]
    GW2 --> App2[应用版本 B]
```

- GSLB 健康检查不能只检测负载均衡器端口，还应检测业务 Route 和应用就绪状态。
- 多集群发布由发布服务和 Domain Service 协同：发布服务管理版本，Domain Service 管理全局流量权重。
- DNS 型 GSLB 的故障切换受 TTL 和客户端缓存影响；对秒级切换要求使用全局 Anycast/代理型负载均衡。
- 集群间服务调用不默认经过该公网入口，应使用独立的私网或多集群服务网络。

#### 8.10.4 Provider 抽象

DNS、证书、WAF/CDN 和 GSLB 连接器统一实现能力发现接口，例如：

- DNS：记录创建、更新、删除、查询、TXT 验证和私有 Zone。
- Certificate：申请、导入、续期、吊销和状态查询。
- Edge：源站、域名、TLS、回源策略、来源限制、WAF 策略和健康检查。
- GSLB：目标池、权重、地域、主备、TTL、健康检查和故障摘除。

连接器凭证保存于 Vault/KMS，并限制到具体 Zone 或资源范围。Provider 不支持自动化时，Domain Service 生成待执行记录并等待管理员确认。

### 8.11 计量计费架构

```mermaid
flowchart LR
    A[Prometheus/平台事件] --> B[Usage Collector]
    B --> C[(原始用量样本)]
    C --> D[去重与小时聚合]
    D --> E[(Usage Aggregate)]
    E --> F[周期封账]
    F --> G[Rating Engine]
    H[套餐版本与价格规则] --> G
    G --> I[账单草稿]
    I --> J[人工复核/自动出账]
    J --> K[支付与财务集成]
```

关键约束：

- 原始样本以 `tenant + metric + timestamp + source_id` 去重。
- 封账后的聚合记录不可直接修改，只能通过调整单纠正。
- 价格规则必须版本化，并记录账单使用的套餐版本和计价版本。
- 采集延迟、集群离线和指标缺失需要补数策略及异常账单标记。

### 8.12 API 与事件设计

- 对 Web/CLI 提供版本化 REST API，例如 `/api/v1/tenants/{tenantId}/applications`。
- 控制面与 Agent 使用 protobuf 定义的双向 gRPC 流。
- 日志和终端通过 WebSocket/SSE 接入，服务端再桥接 Agent 或日志系统。
- 所有写请求支持 `Idempotency-Key`；响应包含 `request_id`。
- 关键事件建议包括：`artifact.registered`、`artifact.verified`、`pipeline.started`、`approval.requested`、`approval.decided`、`placement.reserved`、`host.verified`、`provisioning.started`、`cluster.created`、`cluster.connected`、`domain.verified`、`certificate.issued`、`exposure.ready`、`release.started`、`release.completed`、`release.failed`、`release.report.generated`、`quota.changed`、`usage.aggregated`、`invoice.generated`、`audit.recorded`。
- 事件至少一次投递，消费者必须幂等；不能把消息队列当作唯一事实存储。

## 9. 安全与合规要求

- 强制 HTTPS/TLS；Agent 使用双向 TLS 和证书轮换。
- 用户身份优先接入企业 OIDC；支持 MFA 由 IdP 负责或平台补充。
- 开发、测试、运维、审批和审计角色必须服务端强制隔离；隐藏按钮不能替代权限校验。
- 生产发布支持职责分离、发布窗口、紧急发布授权和不可删除审批记录。
- Artifact 必须按镜像摘要锁定；生产不得使用与测试验证不同的摘要，除非经过新的验证与审批流程。
- Secret、Token、证书和集群凭证使用 KMS/密钥管理服务加密。
- SSH 密码和私钥只允许通过 HTTPS 输入，业务库仅保存 Vault/KMS 引用；Runner 按任务短期租用，严禁写入任务日志或安装包。
- 首次 SSH 连接展示并确认 Host Key 指纹；指纹变化必须阻断自动任务并触发安全告警。
- DNS、WAF/CDN、GSLB 和企业 CA 凭证使用独立 Secret Scope，只授予指定 Domain Zone 或租户，禁止使用无边界的云账号主密钥。
- 公网入口启用 WAF/CDN 时，源站防火墙或安全组必须限制为代理出口网段；健康检查地址单独授权，禁止绕过代理直连源站。
- 自定义域名必须通过 TXT 或等效方式验证所有权；域名转移、通配符域名和证书导出属于高风险操作。
- TLS 最低版本、加密套件、HSTS 和证书有效期由平台安全基线控制；跨公网集群服务通信强制 mTLS。
- 不向浏览器下发 kubeconfig、集群管理员 Token 或 Secret 明文缓存。
- Pod 终端、Secret 查看、模拟登录、租户停用和资源删除必须单独授权并审计。
- API 实施速率限制、CSRF 防护、输入校验、输出编码和安全响应头。
- 构建产物生成 SBOM，镜像签名并执行漏洞扫描；平台镜像建议使用非 root 用户。
- 审计数据可定期归档到启用对象锁的存储，满足防篡改需求。
- 支持数据保留和删除策略；租户关闭后按合同约定冻结、导出和销毁数据。

## 10. 非功能需求

以下是首期建议容量基线，正式立项时需根据目标客户规模校准：

| 类别 | 建议目标 |
| --- | --- |
| 平台规模 | 100 个租户、500 个集群、5 万个工作负载、50 万个 Pod 摘要对象 |
| API 性能 | 常规读接口 P95 小于 500ms；常规写接口 P95 小于 1s，不含异步执行时间 |
| 状态时效 | Agent 在线时资源变化 P95 在 15 秒内反映到控制台 |
| 可用性 | 控制面月可用性 99.9%；Enterprise 可规划 99.95% |
| 容灾 | PostgreSQL RPO 小于 5 分钟，RTO 小于 30 分钟 |
| 扩展性 | API、Agent Hub、Worker 可独立水平扩容 |
| 审计 | 高风险操作 100% 记录；默认在线保留 90 天 |
| 审批 | 生产发布的申请、审批、执行和回滚链路完整率 100% |
| 报告 | 发布结束后 1 分钟内生成可查询的发布报告 |
| 资源预留 | 发布取消、失败或超时后 5 分钟内释放 PlacementReservation |
| 浏览器 | 支持当前及前一个主要版本的 Chrome/Edge |
| 国际化 | MVP 中文；数据模型和 UI 框架预留 i18n |
| 安装兼容性 | 单机模式支持 Ubuntu 22.04/24.04 x86_64；已有集群模式支持平台认证的 Kubernetes 版本矩阵 |
| 域名交付 | DNS Provider 正常时，从提交 Exposure 到域名、TLS、路由全部就绪 P95 小于 5 分钟 |
| 证书续期 | 自动管理证书在到期前 30 天启动续期；到期前 7 天仍失败必须触发高等级告警 |
| 多集群切换 | P1 DNS 型 GSLB 的目标 RTO 由 TTL 决定并在策略中展示；代理型全局入口目标小于 60 秒 |

### 10.1 降级与故障处理

- 控制面离线不应影响 Kubernetes 集群中已运行工作负载。
- Agent 断线期间不接受新命令；重连后按资源版本增量同步，必要时全量校准。
- 审批服务不可用时禁止新的生产发布进入执行阶段；已经运行的发布按既定策略继续或安全暂停。
- Placement 失败或预留过期时不得执行发布；已预留但未下发的资源必须自动释放。
- 外部 CI 不可用不影响已登记制品的发布，但新制品保持待同步状态。
- Prometheus/Loki 不可用时，应用管理仍可工作，但明确标记指标或日志暂不可用。
- DNS Provider 不可用时不得回滚已存在的可用记录；新 Exposure 保持 Pending 并支持幂等重试。
- 证书签发失败时不得开放只配置 HTTP 的公网入口，除非租户管理员显式选择受策略允许的纯 HTTP 模式。
- 多集群目标异常时按健康策略摘除；Domain Service 不可用不得影响现有 Gateway 和 DNS 继续转发流量。
- 计量采集异常时禁止静默生成不完整账单，应进入待复核状态。
- 集群构建中断后保留已完成步骤和配置快照；恢复时从安全的幂等步骤继续，不自动执行磁盘清理或重置。
- 所有异步任务具备超时、重试、死信和人工重放能力。

## 11. 部署拓扑

### 11.1 交付目标

客户无需理解 Helm、容器运行时或 Kubernetes YAML。对外统一提供一条安装命令；脚本只负责环境引导，实际安装由版本化的 `kubepilotctl` 和 Helm Chart 完成：

```bash
curl -fsSL https://get.kubepilot.io/install.sh | sudo bash
```

安全要求较高的客户可先下载脚本和校验文件，再执行本地安装：

```bash
curl -fLO https://get.kubepilot.io/install.sh
curl -fLO https://get.kubepilot.io/install.sh.sha256
sha256sum -c install.sh.sha256
sudo bash install.sh --mode standalone
```

安装完成后必须输出控制台地址、健康状态和一次性管理员初始化链接，不在终端打印长期有效的明文密码。

### 11.2 安装模式

| 模式 | 输入条件 | 自动执行内容 | 适用场景 |
| --- | --- | --- | --- |
| `standalone` | 一台受支持的 Linux 服务器 | 安装 k3s、Helm、KubePilot 和内置依赖 | 演示、试用、小规模私有化 |
| `kubernetes` | 已有 Kubernetes、StorageClass 和访问权限 | 在指定命名空间安装 KubePilot，可配置内置或外部依赖 | 正式生产、高可用 |
| `offline` | 离线安装包和受支持服务器/集群 | 导入镜像、校验包完整性后执行 standalone 或 kubernetes 流程 | 无公网、隔离网络 |

单机模式建议最低配置为 8 核 CPU、16 GiB 内存和 200 GiB 可用磁盘。该配置用于产品起步容量，不代表高可用承诺。

### 11.3 一键安装流程

`install.sh` 的职责应保持精简：

1. 检查操作系统、CPU 架构、CPU/内存/磁盘、时间、DNS、端口和 sudo 权限。
2. 检测是否已有 Kubernetes，并根据显式参数选择安装模式；不得在发现已有集群时自动覆盖。
3. 下载经过签名的 `kubepilotctl`，校验 SHA-256 和发布签名。
4. 由 `kubepilotctl` 安装或复用 k3s、创建 `kubepilot-system` 命名空间并执行 Helm 安装。
5. 等待 PostgreSQL、Redis、NATS、API、Agent Hub、Worker 和 Web 健康。
6. 生成一次性初始化令牌和安装清单，输出访问地址与后续管理命令。

安装任务必须可重入：重复执行时识别当前版本和已完成步骤，默认执行校验或修复，不能重新初始化数据库。

### 11.4 安装包与组件边界

```text
install.sh
    ↓ 下载、校验
kubepilotctl
    ↓ 选择模式、生成 values、执行安装
Helm Chart
    ↓
k3s 或客户已有 Kubernetes
```

- Helm Chart 是平台组件和依赖关系的唯一部署定义，脚本中不维护重复 Kubernetes YAML。
- `kubepilotctl` 负责 `install`、`status`、`upgrade`、`backup`、`restore`、`diagnose` 和 `uninstall`。
- 单机模式默认内置 PostgreSQL、Redis、NATS 和必要存储；Prometheus/Loki 可通过安装参数选择内置轻量方案或连接外部服务。
- 生产模式允许连接外部高可用 PostgreSQL、Redis、对象存储、Prometheus 和 Loki，敏感参数通过 Secret 或外部密钥系统注入。
- 安装清单记录平台版本、Chart 版本、镜像摘要、安装参数、依赖模式和生成时间，用于升级与问题追踪。

### 11.5 离线交付

离线包建议结构：

```text
kubepilot-offline-vX.Y.Z/
├── install.sh
├── kubepilotctl
├── charts/
├── images/
├── manifests/
└── checksums.txt
```

- 离线包包含对应 CPU 架构的全部平台镜像、k3s/RKE2 所需制品、Helm Chart 和校验文件。
- 安装前校验每个文件和镜像摘要；校验失败必须中止。
- 支持将镜像导入本机 containerd，或推送到客户指定的私有镜像仓库后重写镜像地址。
- 离线升级包只携带目标版本所需制品，并复用同一 `kubepilotctl upgrade` 流程。

### 11.6 生产高可用拓扑

- KubePilot 控制面部署在独立管理 Kubernetes 集群，API、Agent Hub、Provisioner 和 Worker 至少部署 2 个副本；关键组件按条件跨故障域分布。
- PostgreSQL 使用托管高可用实例或 Operator 管理的主备集群；Redis 使用高可用模式。
- Ingress/API Gateway 承担 TLS、WAF、限流和路由。
- Agent Hub 使用支持长连接的负载均衡，并配置连接保持和优雅下线。
- Prometheus、Loki 和对象存储根据数据规模独立扩容；生产环境不与业务数据库共享磁盘。
- 单节点 standalone 模式不承诺高可用；可通过 `kubepilotctl migrate` 规划迁移到生产集群，不能以脚本成功替代高可用架构。
- Argo CD 可管理控制面自身的 GitOps 发布，但不作为一键安装的前置依赖。

### 11.7 运维命令与升级边界

```bash
kubepilotctl status
kubepilotctl diagnose
kubepilotctl backup
kubepilotctl restore
kubepilotctl upgrade --version vX.Y.Z
kubepilotctl uninstall
```

- 升级前执行版本兼容、数据库迁移、磁盘空间和备份检查；不满足条件时阻断升级。
- 数据库迁移必须前向兼容并记录版本，升级失败时按发布说明执行应用回退和数据恢复。
- 卸载默认保留数据库和持久卷；彻底删除数据需要单独的破坏性确认参数。
- `diagnose` 生成脱敏诊断包，不包含密码、私钥、Token、Secret 明文或业务日志正文。

## 12. 建议研发阶段

### 阶段 A：平台底座

- IAM、租户隔离、RBAC、审计框架。
- 项目、环境、逻辑部署目标、Artifact 和 Release 基础模型。
- `install.sh`、`kubepilotctl`、Helm Chart、standalone 与离线安装包。
- 主机池、凭证引用、SSH/密钥/跳板机连接测试和隔离 Task Runner。
- RKE2/k3s 预检、集群模板、幂等构建状态机和 Bootstrap Agent。
- Cluster Agent 注册、心跳、资源同步和最小权限。
- PostgreSQL 数据模型、消息任务和基础可观测性。

### 阶段 B：应用生命周期 MVP

- 企业项目、应用中心、测试/生产环境和环境版本差异。
- 外部 CI/Registry 制品接入，记录镜像摘要、Commit、测试和扫描结果。
- 可视化 CD 流水线、发布申请、生产审批、Placement 预留、滚动发布、观察、手动回滚和发布报告。
- 开发只读、测试确认、运维执行、审批人决策和审计只读的权限矩阵。
- 集群内、企业内网和公网三种 Exposure，支持自动域名、一个公共/私有 DNS 连接器、Gateway/Ingress 和 cert-manager 自动 TLS。
- 公网入口支持直连 LoadBalancer 与外部 WAF/CDN 回源配置，明确展示源站保护状态。
- Prometheus 指标、Loki 日志和受控 Pod 终端。
- ConfigMap、Secret 引用，以及普通应用的临时卷、动态 PVC、已有 PVC、StorageProfile、扩容、保留和删除保护。
- 明确不在 MVP 提供租户 PostgreSQL/MySQL 自助创建、主从切换和跨区域数据库容灾。

### 阶段 C：多租户运营

- 运营侧主机、集群、平台资源池、容量视图、租户运行环境分配与 ResourceQuota。
- 租户开通/停用、套餐权益和实体定额。
- 团队权限、告警通知、审计导出。
- 用量采集、聚合、账单草稿和 CSV 导出。

### 阶段 D：高级发布与商业化

- Argo Rollouts 金丝雀和蓝绿发布。
- 多集群全局域名、GSLB 健康检查、地域/权重/主备策略和跨集群灰度流量。
- 私网跨集群连接与 Cilium Cluster Mesh、Submariner 或 Service Mesh 集成。
- 套餐版本、超额计费、支付/财务对接。
- 网络与服务、资源池、收入分析、工单与策略治理。

### 阶段 E：托管数据库与数据容灾（后续）

- PostgreSQL Operator 接入、数据库实例模型、Basic/HA 规格和独立 Writer/Reader 地址。
- 数据库原生备份、WAL/Binlog 归档、时间点恢复、参数模板、维护窗口和受控升级。
- 主从故障切换、fencing、复制延迟和 RPO/RTO 观测。
- 跨区域灾备副本，与应用灾备集群和 GSLB 联动。
- 详细范围和实施顺序以 [KubePilot 数据库与有状态存储方案](./KubePilot-数据库与有状态存储方案.md) 为准。

## 13. 待产品确认事项

1. 首发是否只提供平台自营 B2B SaaS，还是同时交付客户私有化版本；私有化一键安装已保留，但两种形态的运营边界不同。
2. P0 是否只允许平台创建并管理的 Application，还是同时无侵入识别已有 Kubernetes 工作负载。
3. P0 确认所有真实集群必须安装平台 Agent；是否仍需为特殊客户规划无 Agent 模式。
4. 金丝雀发布是否要求七层流量权重？需要确认支持的 Ingress/Gateway/Service Mesh 范围。
5. Pod 终端和 Secret 明文查看是否进入 MVP，以及是否需要审批和命令录屏。
6. 计费以预付订阅、后付用量还是混合模式为主？是否需要税率、优惠、退款和按比例计费。
7. 日志、指标和审计的套餐保留周期及超额计费规则。
8. 一个租户能否共享集群命名空间、拥有专属集群，或同时支持两种模型。
9. 原型导航中的“网络与服务、告警与工单、收入分析、系统设置”首期是否需要独立交付。
10. 客户能否接受平台内置 PostgreSQL/Redis/NATS，还是生产交付必须接入客户已有的中间件。
11. 私有 DNS、WAF/CDN 和 GSLB 首批需要支持哪些服务商；公共 DNS 已冻结为 AliDNS。
12. 平台是否提供统一根域名，还是每个私有化客户必须配置自己的公共和私有 Domain Zone。
13. 公网应用是否强制经过 WAF/CDN，以及纯 HTTP、直接公网 LoadBalancer 和 TCP/UDP 暴露是否允许由租户自行开启。
14. 跨集群业务首期只需要用户流量的全局入口，还是同时要求服务之间的私网发现与调用。
15. P0 首批接入 GitLab CI、Jenkins、GitHub Actions 中的哪些系统；是否只接收镜像与报告，还是执行部分构建阶段。
16. 开发人员是否允许提交发布申请但不能执行，还是完全只读；本文默认开发完全只读。
17. 生产职责分离是否强制“申请人、审批人、执行人不同”，还是由企业管理员按环境配置。
18. 企业是选择区域与自动调度，还是可以选择平台分配的逻辑集群；是否按套餐限制选择粒度。
19. P0 的质量门禁是否只检查测试/扫描状态，还是同时基于错误率、延迟等指标自动阻断。

## 14. MVP 完成定义

MVP 可进入首批生产试用至少应满足：

- 完成平台运营域与企业租户域隔离；租户无法访问主机、SSH、真实集群、节点和 kubeconfig。
- 完成开发、测试、运维、审批和审计角色的服务端权限矩阵；开发人员不能部署或回滚。
- 能在受支持的全新 Linux 服务器上通过一条命令完成 standalone 安装，并提供可验证的离线安装包。
- `kubepilotctl` 能完成状态检查、脱敏诊断、备份、恢复和升级前检查；重复安装不得破坏已有数据。
- 能通过 SSH 私钥或平台生成密钥完成主机预检，自动构建标准 k3s/RKE2 集群；任务支持失败重试并保持幂等。
- 能通过 Agent 纳管自动构建和已有集群，稳定同步 Deployment、Pod、Service、ConfigMap、Secret 元数据、PVC 和 Event。
- 企业可以为普通应用声明临时卷、动态持久卷或已有 PVC；平台能够校验存储能力和配额，支持受控扩容、生产 Retain、删除保护和审计。
- 企业可以创建项目和应用，接收外部 CI 产生的不可变镜像制品，并查看测试、扫描和签名结果。
- 运维可以将同一制品部署到测试环境、提交生产申请；审批人可以审批，运维在批准后执行滚动发布和回滚。
- 企业可以选择环境、区域、自动调度或被授权的逻辑集群；平台完成资源预留和真实集群放置。
- 发布结束生成包含制品、申请、审批、执行、环境差异、指标和结果的发布报告，开发人员可只读查看。
- 用户可为应用选择集群内、企业内网或公网访问；平台能创建 Service、Gateway/Ingress、DNS 和 TLS，并清晰展示解析、证书、入口和后端健康状态。
- 公网模式不暴露 Node/Pod/Kubernetes API；启用 WAF/CDN 时能检测并提示源站是否仍可被绕过访问。
- 自定义域名必须通过所有权验证，自动证书能够续期并在失败时告警。
- 可查看受权限约束的指标、日志和 Pod 终端，且高风险行为全部留痕。
- 运营人员可连接主机、创建和维护真实集群、管理资源池、开通/停用租户、分配运行环境、配置套餐权益和下发定额。
- 审计日志可查询、导出并满足 90 天保留。
- 完成控制面高可用、数据库备份恢复、安装升级、Runner 隔离、Agent 断线重连和发布幂等测试。
- MVP 不要求提供租户 PostgreSQL/MySQL 数据库服务，但平台界面和文档不得把普通 PVC 表述为数据库高可用或跨集群容灾。
- 完成至少一次安全测试、故障演练和多租户越权测试。
