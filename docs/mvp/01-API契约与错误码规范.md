# KubePilot MVP API 契约与错误码规范

> 版本：v0.1  
> 状态：MVP 开发基线  
> 依赖：[核心业务状态机](./03-核心业务状态机.md) · [RBAC 权限执行矩阵](./05-RBAC权限执行矩阵.md)

## 1. 目标与范围

本文定义控制台、控制面、Cluster Agent 和异步 Worker 之间的公共契约。首期采用 REST/JSON 作为控制台接口，Agent 长连接采用 gRPC；日志和终端使用受控流式接口。

API 的事实语义由服务端状态机决定。客户端不能通过连续调用底层接口绕过审批、预检、资源预留或权限校验。

## 2. 基础约定

- 根路径：`/api/v1`
- 编码：UTF-8 JSON
- 时间：RFC 3339 UTC，例如 `2026-07-21T10:30:00Z`
- 主键：UUID 字符串
- 金额：字符串形式的定点小数，不使用 JSON 浮点数
- 资源数量：Kubernetes Quantity 字符串，例如 `500m`、`2Gi`
- 枚举：小写蛇形或文档明确值，发布后不能静默改变语义
- 删除：默认软删除或进入异步回收任务，高风险资源不直接同步删除

请求头：

| Header | 必需 | 说明 |
| --- | --- | --- |
| `Authorization` | 是 | OIDC Bearer Token 或受控服务凭证 |
| `X-Request-ID` | 建议 | 调用方请求 ID；缺失时服务端生成 |
| `Idempotency-Key` | 写接口按要求 | 创建发布、任务、集群、卷等异步操作必须提供 |
| `If-Match` | 更新接口按要求 | 使用资源版本避免覆盖并发修改 |
| `X-Tenant-ID` | 禁止由普通租户任意指定 | 租户从身份上下文解析；运营模拟登录使用受控上下文 |

## 3. 资源表示

标准单资源响应：

```json
{
  "data": {
    "id": "0190f5d0-2e31-7c20-a7ad-1c7c0d20a111",
    "resource_version": 7,
    "created_at": "2026-07-21T10:30:00Z",
    "updated_at": "2026-07-21T10:31:20Z"
  },
  "request_id": "req_01J2ABC"
}
```

列表响应：

```json
{
  "data": [],
  "page": {
    "next_cursor": null,
    "has_more": false,
    "limit": 50
  },
  "request_id": "req_01J2ABC"
}
```

列表默认使用游标分页。后台报表或固定快照可以使用页码分页，但同一个接口不能混用两种语义。

## 4. 错误契约

```json
{
  "error": {
    "code": "RELEASE_APPROVAL_REQUIRED",
    "message": "生产发布尚未通过审批",
    "details": {
      "release_id": "...",
      "approval_status": "pending"
    },
    "retryable": false
  },
  "request_id": "req_01J2ABC"
}
```

HTTP 状态码：

| HTTP | 使用场景 |
| --- | --- |
| 200 | 查询或同步动作成功 |
| 201 | 同步创建资源成功 |
| 202 | 已创建异步 Operation |
| 204 | 同步删除或无响应成功 |
| 400 | 参数格式、组合或业务前置条件错误 |
| 401 | 未认证或凭证失效 |
| 403 | 已认证但无权限 |
| 404 | 资源不存在或为防越权按不存在处理 |
| 409 | 状态冲突、唯一键冲突、幂等冲突 |
| 412 | `If-Match` 版本不一致 |
| 422 | 资源语义校验失败 |
| 429 | 限流或并发任务上限 |
| 503 | 依赖不可用且当前无法受理 |

核心错误码：

| 错误码 | 说明 |
| --- | --- |
| `AUTH_TOKEN_EXPIRED` | Token 失效 |
| `TENANT_SCOPE_VIOLATION` | 访问超出租户范围 |
| `PERMISSION_DENIED` | 缺少资源动作权限 |
| `RESOURCE_VERSION_CONFLICT` | 并发更新冲突 |
| `IDEMPOTENCY_KEY_REUSED` | 相同幂等键对应不同请求 |
| `INVALID_STATE_TRANSITION` | 当前状态不允许该动作 |
| `QUOTA_EXCEEDED` | 租户或环境额度不足 |
| `PLACEMENT_UNAVAILABLE` | 没有满足条件的逻辑目标 |
| `AGENT_OFFLINE` | 目标集群 Agent 不在线 |
| `PRECHECK_FAILED` | 主机或发布预检失败 |
| `APPROVAL_REQUIRED` | 动作需要审批 |
| `APPROVAL_SEPARATION_VIOLATION` | 违反职责分离 |
| `ARTIFACT_NOT_VERIFIED` | 制品未通过前置验证 |
| `VOLUME_CAPABILITY_UNSUPPORTED` | 目标集群不支持所需存储能力 |
| `DOMAIN_OWNERSHIP_UNVERIFIED` | 自定义域名未验证 |
| `DEPENDENCY_UNAVAILABLE` | 外部依赖不可用 |

## 5. 异步 Operation

集群创建、发布、卷创建、扩容、DNS、证书、导出等长操作统一返回 Operation：

```json
{
  "data": {
    "operation_id": "op_...",
    "resource_type": "release",
    "resource_id": "rel_...",
    "status": "pending",
    "progress": 0,
    "poll_after_seconds": 2
  }
}
```

Operation 状态：`pending`、`running`、`succeeded`、`failed`、`cancelling`、`cancelled`。

公共接口：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/operations/{id}` | 查询进度、步骤和错误 |
| POST | `/operations/{id}:cancel` | 请求取消，是否可取消由状态机决定 |
| GET | `/operations/{id}/events` | SSE 订阅进度事件 |

异步任务必须记录 `idempotency_key`、输入摘要、状态、重试次数、最后错误和目标资源版本。

## 6. 核心接口目录

### 6.1 身份、租户和项目

| 方法 | 路径 | 权限 |
| --- | --- | --- |
| GET | `/me` | 已登录 |
| GET | `/tenants/current` | 租户成员 |
| GET/POST | `/projects` | `project.read/create` |
| GET/PATCH | `/projects/{id}` | `project.read/update` |
| GET/POST | `/projects/{id}/environments` | `environment.read/manage` |
| GET | `/environments/{id}/targets` | `environment.read` |
| GET | `/environments/{id}/quota` | `quota.read` |

### 6.2 应用与制品

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/applications` | 列表或创建应用 |
| GET/PATCH | `/applications/{id}` | 应用详情和元数据 |
| GET | `/applications/{id}/environment-status` | 各环境当前版本 |
| GET/POST | `/applications/{id}/artifacts` | 查询或登记外部制品 |
| POST | `/artifacts/{id}:verify` | 触发可访问性、签名和元数据校验 |

CI 制品上报必须使用服务账号，生产发布仍需经过租户权限和审批链。

### 6.3 发布、审批和报告

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/releases` | 创建发布草稿 |
| GET/PATCH | `/releases/{id}` | 查询或更新草稿字段 |
| POST | `/releases/{id}:precheck` | 镜像、配额、权限、网络和存储预检 |
| POST | `/releases/{id}:submit` | 提交测试执行或生产审批 |
| POST | `/releases/{id}:execute` | 执行已获准发布 |
| POST | `/releases/{id}:pause` | 暂停可暂停发布 |
| POST | `/releases/{id}:resume` | 继续发布 |
| POST | `/releases/{id}:rollback` | 创建回滚发布 |
| GET | `/releases/{id}/report` | 获取不可变发布报告 |
| GET | `/approvals` | 查询待办和历史审批 |
| POST | `/approvals/{id}:approve` | 审批通过 |
| POST | `/approvals/{id}:reject` | 驳回并填写原因 |

`execute` 必须再次校验批准是否仍有效、发布窗口、制品摘要、资源预留和目标健康，不能只相信前端按钮状态。

### 6.4 主机与集群

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/platform/hosts` | 运营侧主机列表与录入 |
| POST | `/platform/hosts/{id}:test-connection` | 连接测试 |
| POST | `/platform/hosts/{id}:precheck` | 主机预检 |
| GET/POST | `/platform/clusters` | 集群查询或创建计划 |
| POST | `/platform/clusters/{id}:provision` | 开始构建 |
| POST | `/platform/clusters/{id}:cancel` | 取消允许取消的任务 |
| GET | `/platform/provisioning-tasks/{id}` | 任务步骤和脱敏日志 |

凭证接口只接受 Vault/KMS 引用或一次性密文输入，不允许查询私钥和密码明文。

### 6.5 网络访问

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/applications/{id}/exposures` | 创建集群内、内网或公网访问 |
| POST | `/exposures/{id}:precheck` | 检查端口、Gateway、DNS 和证书能力 |
| POST | `/exposures/{id}/domains` | 绑定自动或自定义域名 |
| POST | `/domain-bindings/{id}:verify` | 自定义域名所有权验证 |
| GET | `/domain-bindings/{id}/diagnostics` | DNS、TLS、路由和后端诊断 |

### 6.6 普通应用卷

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/POST | `/applications/{id}/volumes` | 查询或声明应用卷 |
| GET | `/storage-profiles` | 查询当前环境可用逻辑存储等级 |
| POST | `/volumes/{id}:expand` | 受控扩容 |
| POST | `/volumes/{id}:detach` | 从应用解绑但保留卷 |
| DELETE | `/volumes/{id}` | 创建删除任务，高风险确认 |

第一期没有 `/databases` 租户自助接口。

### 6.7 监控、日志和审计

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/observability/metrics` | 服务端拼装的受控指标查询 |
| GET | `/workloads/{id}/logs` | 日志查询或流式会话初始化 |
| POST | `/pods/{id}/exec-sessions` | 创建限时终端会话 |
| GET | `/audit-events` | 按权限查询审计 |
| POST | `/exports` | 创建报表或审计导出任务 |

客户端不得直接提交无限制 PromQL、LogQL 或任意 Kubernetes exec 请求。

## 7. 幂等与并发

- 创建 Release、Cluster、ProvisioningTask、VolumeOperation 必须支持幂等。
- 相同幂等键和相同请求摘要返回原结果。
- 相同幂等键对应不同请求返回 `409 IDEMPOTENCY_KEY_REUSED`。
- 可编辑资源携带 `resource_version`，更新使用 `If-Match`。
- 状态动作采用命令式端点，例如 `:submit`，避免客户端直接 PATCH 状态字段。

## 8. 审计上下文

所有写操作记录：

- request_id、trace_id。
- actor_id、actor_type、真实运营身份。
- tenant_id、project_id、environment_id。
- action、resource_type、resource_id。
- 变更前后摘要。
- 来源 IP、User-Agent。
- 结果、错误码和 Operation ID。

模拟登录时同时记录运营人员身份和被模拟租户身份。

## 9. 事件契约

领域事件统一包含：

```json
{
  "event_id": "evt_...",
  "event_type": "release.status_changed.v1",
  "occurred_at": "2026-07-21T10:30:00Z",
  "tenant_id": "...",
  "resource_id": "...",
  "resource_version": 8,
  "trace_id": "...",
  "data": {}
}
```

首期事件：

- `agent.connected.v1`
- `agent.disconnected.v1`
- `cluster.status_changed.v1`
- `provisioning.step_changed.v1`
- `release.status_changed.v1`
- `approval.decided.v1`
- `placement.reservation_changed.v1`
- `volume.status_changed.v1`
- `domain.status_changed.v1`
- `audit.recorded.v1`

事件至少一次投递，消费者必须按 `event_id` 幂等。

## 10. 版本与兼容

- 破坏性变更发布新 API 版本。
- 新增可选字段属于向后兼容。
- 删除字段至少经过一个稳定版本弃用期。
- Agent API 必须公布最低和最高兼容版本。
- 枚举新增值时客户端必须能显示“未知状态”，不能崩溃。

## 11. 完成标准

- P0 接口全部具备请求、响应、错误码和权限标识。
- 所有长操作返回 Operation。
- 写接口具备幂等和并发控制策略。
- 前端不直接修改状态字段。
- OpenAPI 可生成客户端并通过契约测试。
- API 错误能映射到页面可操作提示。
- 越权资源按安全策略返回 403 或 404。

