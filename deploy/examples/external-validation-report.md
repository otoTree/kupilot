# KubePilot 0.1.0-rc.1 外部验证报告

## 基本信息

| 字段 | 结果 |
| --- | --- |
| 执行人 |  |
| 开始/结束时间 |  |
| 发布包 SHA-256 |  |
| 中央平台主机 |  |
| RKE2 节点 |  |
| OIDC Issuer |  |
| AliDNS 测试 Zone |  |
| RKE2/k3s/Longhorn 版本 |  |

## 验收结果

| 验收包 | 结论 | 证据路径 | 缺陷 |
| --- | --- | --- | --- |
| EV-U Ubuntu standalone | pending |  |  |
| EV-R RKE2/Agent | pending |  |  |
| EV-D AliDNS/TLS/Gateway | pending |  |  |
| EV-L Longhorn | pending |  |  |
| EV-P 产品签署 | pending |  |  |

## 安全与脱敏复核

- [ ] 租户页面和 API 未暴露 Node/Pod/控制面 IP 或 kubeconfig。
- [ ] 诊断、日志和截图无 Token、密码、私钥、AccessKey Secret。
- [ ] 申请、测试、审批、执行和开发只读职责分离通过。
- [ ] 没有通过手工数据库修改或豁免绕过失败。

## 缺陷清单

| ID | 等级 | 用例 | 现象 | 复现 | 状态 |
| --- | --- | --- | --- | --- | --- |
|  |  |  |  |  |  |

## 总控签署

最终结论只能选择一项：

- [ ] `release_candidate_awaiting_external_validation`：仍有未完成或失败证据。
- [ ] `production_validated`：五个验收包全部通过、无未关闭 P0/P1。

签署人：  
签署时间：  
备注：
