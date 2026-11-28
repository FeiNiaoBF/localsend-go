# 0007 接收逐次授权的 offer 契约

- **状态：** 已接受（S12 transfer、S13 app 和 S14 CLI `-ask` 已实现；桌面 UI 待后续）
- **日期：** 2026-11-22
- **范围：** transfer 接收端的待确认 offer、接受/拒绝命令、超时和事件
- **相关：** [接收说明](../transfer.md)、[验证记录](../verification.md)、[接收授权决策 0003](0003-receive-authorization.md)

## 背景

S11 已有接收事件和权威快照，但 `prepare-upload` 仍在收到请求后立即创建会话并返回 Token。桌面 UI 需要先看到“某设备想发送这些文件”，由操作者接受或拒绝；接受前不能产生 Token、上传或临时文件。

S12 只实现 transfer 核心。S13 再把命令暴露到 app；CLI 的 `-accept` 仍表示自动接受，默认仍是拒绝。PIN、部分接受和 UI 不在本决策范围。

## 决定

### 批准模式

transfer 配置新增：

```go
type ApprovalMode string

const (
    ApprovalDeny ApprovalMode = "deny"
    ApprovalAuto ApprovalMode = "auto"
    ApprovalAsk  ApprovalMode = "ask"
)
```

- `deny`：`prepare-upload` 立即返回 403，不创建可见会话。
- `auto`：创建会话后立即接受并返回 Token，保持现有 `-accept` 行为。
- `ask`：创建状态为 `offered` 的会话，发出事件并等待调用方决定。

兼容映射：`Config.Approval` 为空时，`Accept: true` 映射为 `auto`，否则为 `deny`。`OfferTimeout` 默认 **30 秒**；正整数可配置，测试必须使用短超时而不是真实等待 30 秒。

发送端配合值：

- `sendPrepareTimeout = 40s`；
- HTTP transport `ResponseHeaderTimeout = 45s`。

修改 `sendPrepareTimeout` 时必须同步检查 transport 响应头超时，否则 prepare 会在 offer 决策前被客户端截断。

### 会话状态

```text
offered -> accepted -> file-started/progress/done/failed -> session-done
offered -> rejected
offered -> cancelled   (timeout, sender abort, service close)
```

- `offered` 快照包含文件元数据，但不包含 Token；`ReceiveSession` 不暴露 Token。
- 只有 accepted 后生成并返回 Token；`upload` 只接受 accepted 会话。
- 拒绝、超时、发送方断开和服务关闭都不写文件、不产生临时文件。
- 拒绝和超时返回 403；服务端事件 `Err` 区分具体原因。
- 只有 “全部接受” 或 “全部拒绝”，不支持部分接受。

### 事件

新增：

```text
offered    // 会话进入待确认，包含 session ID、发送方、文件元数据
rejected   // 调用方拒绝
```

沿用：

```text
accepted
file-started
file-progress
file-done
failed
session-done
cancelled
```

事件仍按 S11 的 `eventMu → session.mu` 序列化；事件可能丢失，`Sessions()` 是权威快照。`offered` 和 `accepted` 不会同时作为同一状态的重复通知发送。

### 命令 API

S12 transfer 层提供：

```go
func (s *Service) AcceptSession(sessionID string) error
func (s *Service) RejectSession(sessionID string) error
```

- 只允许从 `offered` 转换；接受成功返回 nil，拒绝成功返回 nil。
- 会话不存在、已超时、已拒绝、已取消或已接受时返回可识别的错误，不产生第二次终态。
- `AcceptSession` 成功后，等待中的 `prepare-upload` 返回 200 和 Token；`RejectSession` 成功后返回 403。
- S13 再包装为 app 的 `AcceptTransfer`、`RejectTransfer`、`CancelReceive`，并提供 app 级错误别名；S12 不新增 CLI 参数。

### 快照

- `offered` 和 `accepted` 会话出现在 `Sessions()`；
- `rejected`、`cancelled` 会话立即移除，旧快照可能短暂返回一次；
- 已完成会话按现有会话 TTL 保留；
- S11 的快照排序和独立副本语义不变。

### 等待与清理

`handlePrepareUpload` 在 ask 模式下等待以下任一结果：

- 接受命令；
- 拒绝命令；
- `OfferTimeout`；
- 请求 context 取消（发送方断开）；
- transfer service 关闭。

所有结果都必须唤醒等待中的 handler、释放 HTTP 连接和会话槽位，并只产生一个终态。等待期间不生成临时文件。

## 替代方案

| 方案 | 未采用的原因 |
| --- | --- |
| 继续只用全局 `-accept` | 无法表达逐次授权，UI 无法先展示请求 |
| 接受前生成 Token 但不展示 | 无法从状态上保证 Token 未泄露；延迟生成更直接 |
| 超时仍保留 rejected 会话 | 会让 UI 长期看到已失效请求；终态事件 + 快照移除更清晰 |
| 只做 app 层等待 | UI 会直接依赖 transfer 内部状态，破坏 app 边界 |
| 使用 PIN 代替确认 | PIN 是另一项协议功能，不是本地授权 UI 的替代 |

## 后果

- S12 transfer、S13 app 和 S14 CLI `-ask` 已实现 `ApprovalAsk`、`AcceptSession`、`RejectSession`、`CancelSession` 和 offer 事件；桌面 UI 尚未接入。
- S12 完成后需要更新 transfer 文档、协议状态码说明和验证记录。
- 官方客户端在 30 秒前是否放弃等待尚未实测；S12 不声称官方手工接受/拒绝互通。
- 待确认 offer 占用会话和 HTTP 连接，必须由超时、发送方断开和 service close 释放。

## 证据

- `internal/transfer/handlers.go`：当前 prepare 立即创建会话并返回 Token。
- `internal/transfer/session.go`、`events.go`：S11 状态机和事件序列化。
- `internal/transfer/send.go`：prepare 超时和 transport 响应头超时。
