# KubePilot MVP RBAC 权限执行矩阵

> 版本：v0.1  
> 原则：服务端授权优先；前端仅根据授权结果调整可见性，不承担安全边界。

## 1. 授权模型

一次授权决策由以下条件共同决定：

```text
主体身份
  + 平台/租户角色
  + 租户范围
  + 项目范围
  + 环境范围
  + 资源范围
  + 动作
  + 当前资源状态
  + 职责分离与审批策略
```

授权结果包括 `allow`、`deny`、`require_approval`、`require_confirmation`。显式拒绝优先于允许。

## 2. 资源与动作命名

| 资源类型 | 动作 |
| --- | --- |
| project | read、create、update、delete |
| environment | read、manage、view_target |
| application | read、create、update、delete、scale、restart |
| artifact | read、ingest、verify |
| release | read、create、update_draft、submit、execute、pause、resume、rollback |
| approval | read、approve、reject |
| volume | read、create、expand、detach、delete |
| exposure/domain | read、create、update、verify、delete |
| config/secret | read_metadata、read_value、manage |
| observability | read_metrics、read_logs、exec |
| audit | read、export |
| member/role | read、manage |
| host/cluster | read、manage、provision、maintenance |
| quota/plan | read、manage |

## 3. 租户角色基线

| 动作 | 企业管理员 | 运维发布 | 生产审批人 | 测试验证 | 开发只读 | 审计只读 |
| --- | --- | --- | --- | --- | --- |
| 查看应用、制品、发布报告 | 是 | 是 | 是 | 是 | 是 | 是 |
| 创建/修改应用 | 是，可授权 | 是，可授权 | 否 | 否 | 否 | 否 |
| 创建测试/预发发布 | 否，默认 | 是 | 否 | 否 | 否 | 否 |
| 提交测试验证结论 | 否 | 否 | 否 | 是 | 否 | 否 |
| 提交生产发布申请 | 否，默认 | 是 | 否 | 否 | 否 | 否 |
| 审批/驳回生产发布 | 否，默认 | 否 | 是 | 否 | 否 | 否 |
| 执行已批准生产发布 | 否，默认 | 是 | 否 | 否 | 否 | 否 |
| 回滚生产发布 | 否，默认 | 是，按策略 | 否 | 否 | 否 | 否 |
| 查看 Secret 元数据 | 是 | 是 | 否 | 否 | 否 | 是，可选 |
| 查看 Secret 明文 | 按策略 | 按策略 | 否 | 否 | 否 | 否 |
| 查看日志和指标 | 是 | 是 | 是 | 是 | 是 | 是 |
| Pod 终端 | 按策略 | 按策略 | 否 | 否 | 否 | 否 |
| 管理成员、角色、审批策略 | 是 | 否 | 否 | 否 | 否 | 否 |
| 查看/导出审计 | 是 | 否 | 否 | 否 | 否 | 是 |

“是，可授权”表示企业管理员可通过自定义角色授予，但默认不授予开发人员发布或生产配置写权限。

## 4. 环境策略

| 环境 | 创建发布 | 执行发布 | 审批 | 回滚 | Secret 明文 | Pod 终端 |
| --- | --- | --- | --- | --- | --- |
| development | 运维或经授权开发 | 可自动执行 | 默认不需要 | 运维 | 按策略 | 按策略 |
| test | 运维 | 运维或策略自动 | 默认不需要 | 运维 | 按策略 | 按策略 |
| staging | 运维 | 运维 | 可选 | 运维 | 受限 | 受限 |
| production | 运维 | 已批准的运维 | 必须，默认 | 运维 + 高风险策略 | 默认禁止 | 默认禁止或审批 |

生产环境可启用“三权分立”：申请人、审批人和执行人必须为不同用户。紧急发布必须带原因、额外审批和事后审计。

## 5. 运营角色

| 动作 | 运营管理员 | 平台 SRE | 客户经理 | 财务人员 | 运营审计员 |
| --- | --- | --- | --- | --- | --- |
| 租户开通/停用 | 是 | 否 | 否 | 否 | 否 |
| 模拟登录 | 受控 | 否 | 否 | 否 | 只读查看记录 |
| 主机、凭证引用管理 | 否 | 是 | 否 | 否 | 只读 |
| 集群创建、维护、升级 | 否 | 是 | 否 | 否 | 只读 |
| 资源池和放置策略 | 否 | 是 | 否 | 否 | 只读 |
| 套餐与权益 | 是 | 只读 | 是，受限 | 否 | 只读 |
| 账单和支付状态 | 否 | 只读 | 只读 | 是 | 只读 |
| 跨租户审计 | 受限 | 受限 | 否 | 否 | 是 |

运营身份访问租户数据时必须携带目的、工单或事件编号，并写入不可修改审计。

## 6. 服务账号

| 服务账号 | 允许动作 | 禁止动作 |
| --- | --- | --- |
| CI Bot | `artifact.ingest`、测试/扫描结果上报 | 生产审批、生产执行、Secret 读取 |
| Cluster Agent | 指定集群/命名空间命令和同步 | 跨集群、跨租户、任意 Shell |
| Provisioner Runner | 当前 Task 的主机自动化 | 读取无关凭证、直接访问租户业务数据 |
| Billing Worker | 用量聚合和账单生成 | 改写原始审计、执行发布 |

服务账号凭证使用短期 Token 或工作负载身份，不使用长期硬编码密钥。

## 7. 服务端授权流程

1. 验证身份和 Token。
2. 解析 TenantContext；租户 API 不接受任意 `tenant_id` 参数。
3. 加载有效角色绑定和资源范围。
4. 查询目标资源并验证其 Tenant/Project/Environment 归属。
5. 检查资源动作权限。
6. 检查环境策略、状态机、审批和职责分离。
7. 生成允许、拒绝、需确认或需审批结果。
8. 记录写操作和高风险读操作审计。

## 8. Kubernetes 权限映射

租户角色不直接映射为 Kubernetes `cluster-admin`。控制面将已授权动作转换为 Agent 在指定 Namespace 内的最小权限命令。

| 产品动作 | Kubernetes 权限范围 |
| --- | --- |
| 查看工作负载 | get/list/watch 指定资源 |
| 发布应用 | apply 指定 Namespace 中允许 Kind |
| 查看日志 | get `pods/log` |
| Pod 终端 | create `pods/exec`，会话级限制 |
| 创建 PVC | create/patch PVC |
| 网络暴露 | 指定 Namespace 的 Service/Gateway API 资源 |

## 9. 高风险动作

以下动作至少要求二次确认，生产环境按策略要求审批：

- 生产发布和生产回滚。
- Secret 明文查看。
- Pod 终端。
- 删除应用、卷、域名、环境或租户。
- 扩容高成本资源。
- 运营模拟登录。
- 证书、DNS 和网关的破坏性变更。

确认不替代权限；审批不替代状态机校验。

## 10. 前端行为

- 前端可调用 `GET /me/permissions` 或在资源响应中读取 `allowed_actions`。
- 无权限操作隐藏或禁用，并说明缺失的角色/环境条件。
- 即使按钮隐藏，直接调用 API 仍必须得到 403/404。
- 状态不允许的动作显示原因和下一步，不显示误导性可点击按钮。

## 11. 权限测试最小集

- 开发人员调用生产执行接口返回拒绝。
- 运维不能批准自己发起的生产申请。
- 审批人不能在无执行角色时执行发布。
- 测试人员可提交验证但不能审批。
- 审计人员读取审计但不能读取 Secret 明文。
- 租户 A 无法通过 ID、搜索、导出或日志查询访问租户 B。
- Agent 命令包含越权 Namespace 时被拒绝。
- 运营模拟登录记录真实运营身份。

