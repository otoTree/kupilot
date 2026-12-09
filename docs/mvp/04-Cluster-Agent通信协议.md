# KubePilot Cluster Agent 通信协议

> 版本：v0.1  
> 传输：出站 mTLS gRPC 流；受限网络回退 HTTPS 长轮询  
> 依赖：[API 契约](./01-API契约与错误码规范.md) · [核心业务状态机](./03-核心业务状态机.md)

## 1. 目标

Cluster Agent 是部署在每个真实 Kubernetes 集群中的受限执行和同步组件。它不向公网暴露 Kubernetes API，也不接受来自租户浏览器的直接命令。

Agent 职责：

- 向控制面建立出站连接。
- 上报集群能力、心跳、资源摘要和事件增量。
- 接收经过授权、签名和过期控制的期望状态命令。
- 使用最小权限 Kubernetes ServiceAccount 执行发布、查询和受控会话。
- 回传命令阶段、结果、脱敏错误和资源版本。

Agent 不负责：

- 解释租户业务权限。
- 接受任意 Shell。
- 保存长期平台管理员凭证。
- 直接访问平台业务数据库。
- 在无有效命令的情况下自行修改租户工作负载。

## 2. 拓扑与信任边界

```mermaid
flowchart LR
    Browser[租户/运营控制台] --> API[api-server]
    API --> Policy[RBAC 与状态机]
    Policy --> Hub[agent-hub]
    Hub <-->|出站 mTLS gRPC| Agent[Cluster Agent]
    Agent --> K8s[Kubernetes API]
    Agent --> Observe[Metrics / Events / Logs]
    Agent --> VaultRef[短期凭证或 Secret 引用]
```

- 控制面只接受 Agent 主动建立的连接。
- Agent 证书绑定 `cluster_id`、`agent_id` 和协议版本。
- 命令包含目标集群、租户上下文、过期时间、命令 ID 和签名。
- Agent 必须验证证书链、服务端身份、命令签名和目标集群匹配。
- 所有网络访问通过允许列表限制为控制面、Kubernetes API、观测和必要的 Registry/DNS 地址。

## 3. 安装与注册

### 3.1 安装输入

安装由 Helm 执行，输入只包括：

- `cluster_id`
- 一次性注册 Token
- 控制面地址和 CA Pin
- Agent 镜像版本
- 允许的命名空间和能力配置

注册 Token：

- 单次使用。
- 默认有效期 30 分钟。
- 仅能注册指定 `cluster_id`。
- 使用后立即失效。
- 不写入日志或 Kubernetes Event。

### 3.2 注册流程

1. Agent 创建临时密钥对。
2. 使用 Token 和集群指纹调用 `RegisterAgent`。
3. 控制面校验集群状态、Token、指纹和协议版本。
4. Agent 获取短期客户端证书、控制面 CA、能力策略和初始同步游标。
5. Agent 建立 mTLS Stream。
6. Agent 上报 `capabilities` 和第一次全量资源摘要。
7. 控制面将 Agent 标记为 `connected`。

证书默认有效期 24 小时，Agent 在剩余 30% 有效期时轮换。轮换失败不应立即中断当前有效连接，但必须告警。

## 4. 流式消息信封

所有流消息使用统一信封：

```proto
message Envelope {
  string message_id = 1;
  string type = 2;
  string cluster_id = 3;
  string agent_id = 4;
  string trace_id = 5;
  int64 sequence = 6;
  google.protobuf.Timestamp sent_at = 7;
  bytes payload = 8;
}
```

规则：

- `message_id` 全局唯一，用于去重。
- `sequence` 单方向单调递增，用于检测丢失和重放。
- `type` 使用版本后缀，例如 `heartbeat.v1`。
- `payload` 通过明确的 Protobuf message 解码，不允许自由执行结构。
- 控制面和 Agent 都需要确认已处理的最大 sequence。

## 5. 上行消息

| 类型 | 周期/触发 | 关键字段 |
| --- | --- | --- |
| `heartbeat.v1` | 15 秒 | Agent 版本、连接状态、时间偏移、资源摘要 |
| `capabilities.v1` | 注册和变更 | K8s 版本、CNI、CSI、Gateway、可用能力 |
| `resource_snapshot.v1` | 首次或重同步 | 命名空间、工作负载、PVC、Service、Route 摘要 |
| `resource_delta.v1` | Informer 事件 | UID、ResourceVersion、对象摘要、操作类型 |
| `command_accepted.v1` | 接收命令 | command_id、过期校验、当前资源版本 |
| `command_progress.v1` | 步骤变化 | 阶段、百分比、脱敏消息 |
| `command_result.v1` | 命令终态 | succeeded/failed/cancelled、结果和错误码 |
| `agent_diagnostic.v1` | 异常 | 受限诊断摘要，不含 Secret 明文 |

资源同步只上报授权范围内数据。Secret 仅上报名称、UID、引用关系、版本摘要和状态，不上报值。

## 6. 下行命令

命令对象：

```proto
message Command {
  string command_id = 1;
  string type = 2;
  string cluster_id = 3;
  string tenant_id = 4;
  string project_id = 5;
  string environment_id = 6;
  string idempotency_key = 7;
  google.protobuf.Timestamp expires_at = 8;
  string expected_resource_version = 9;
  bytes payload = 10;
  bytes signature = 11;
}
```

首期命令类型：

| 命令 | 用途 | Agent 权限 |
| --- | --- | --- |
| `apply_release.v1` | Server-Side Apply 发布快照 | 指定命名空间 Workload/Service/Route |
| `observe_release.v1` | 收集就绪、Event 和受控指标 | 只读 |
| `rollback_release.v1` | 应用指定历史快照 | 指定命名空间写权限 |
| `create_volume.v1` | 创建 PVC 和挂载关联 | PVC/Workload 写权限 |
| `expand_volume.v1` | 修改允许扩容的 PVC | PVC 更新权限 |
| `apply_exposure.v1` | 创建 Service/Gateway/HTTPRoute | 指定命名空间网络权限 |
| `collect_logs.v1` | 创建限时日志流会话 | Pod 日志只读 |
| `open_exec_session.v1` | 创建受控终端通道 | Pod exec，额外策略校验 |
| `resync.v1` | 触发指定范围全量同步 | 只读 |

不支持 `run_shell.v1`、任意 YAML、任意 kubectl 命令或直接传递 kubeconfig。

## 7. 命令处理规则

1. 验证 mTLS 服务端身份和命令签名。
2. 校验 `cluster_id` 与本机一致。
3. 校验命令未过期。
4. 校验 `command_id` 和 `idempotency_key` 是否处理过。
5. 校验目标命名空间属于授权范围。
6. 校验期望资源版本或状态前置条件。
7. 先回传 accepted，再执行。
8. 每个阶段回传 progress。
9. 终态持久化本地命令摘要，防止重连重复执行。
10. 将资源 UID、ResourceVersion 和结果回传控制面。

本地命令记录可使用加密的轻量 SQLite；保存时间按命令最长重试窗口确定，默认 7 天。

## 8. 重试、断线与重同步

- 连接重试使用指数退避和抖动，初始 1 秒，最大 60 秒。
- 断线期间不丢弃终态回执；恢复后优先补发。
- 控制面未收到回执时先查询命令状态，不直接重新下发破坏性命令。
- Agent 重启后以命令记录和 Kubernetes 当前状态判定是否已执行。
- ResourceVersion 过期、Informer `410 Gone` 或序列缺口触发全量重同步。
- 控制面比较对象 UID 和版本，旧事件不能覆盖新对象。

## 9. 流式日志与终端

### 9.1 日志

- 控制面创建限时 `log_session`，声明 Pod、容器、时间范围和最大带宽。
- Agent 校验权限后建立反向流。
- 支持关键字和时间范围，禁止未限制的全量历史下载。
- 每个会话记录操作者、目标、开始/结束和字节数。

### 9.2 终端

- 终端默认关闭，需环境权限和二次确认。
- 会话绑定用户、Pod、容器、命令策略、超时和最大空闲时间。
- 生产终端可要求审批或命令审计策略。
- Agent 不保存交互内容，按策略发送审计摘要或加密录制引用。

## 10. 最小 Kubernetes 权限

Agent ServiceAccount 必须按命名空间和能力拆分：

- 资源同步：get/list/watch。
- 发布：仅目标命名空间的 Deployment、StatefulSet、Service、ConfigMap、Secret 引用、PVC、Gateway API 资源。
- 观测：Pod、Event、日志只读。
- 终端：仅按策略启用 `pods/exec`。
- 不授予集群管理员权限。

运营集群管理动作和租户应用 Agent 可以使用不同的 ServiceAccount 或独立 Agent 模式。

## 11. 版本兼容

| 字段 | 规则 |
| --- | --- |
| `protocol_version` | Agent 注册和每次 Heartbeat 必报 |
| 最低兼容版本 | 控制面拒绝低于该版本的写命令 |
| 能力协商 | 控制面根据 `capabilities` 选择命令，不假定所有集群一致 |
| 灰度升级 | 先升级少量集群，再提高最低版本 |
| 紧急吊销 | 可撤销特定 Agent 证书和命令权限 |

## 12. 可观测与安全事件

至少记录：注册失败、证书轮换失败、心跳超时、命令签名失败、重复命令、越权命令、资源同步滞后、时钟偏差、命令超时和本地命令存储异常。

## 13. 完成标准

- Agent 可在 NAT 后通过出站连接注册。
- 注册 Token 单次使用、可过期、不可在日志中泄露。
- mTLS 证书自动轮换。
- 指定命名空间的资源同步具备 UID/ResourceVersion 去重。
- 命令可幂等处理并提供阶段回执。
- Agent 离线、恢复、重启和全量重同步经过自动化测试。
- 任意 Shell、任意 YAML 和集群管理员权限均不作为 MVP 能力。

