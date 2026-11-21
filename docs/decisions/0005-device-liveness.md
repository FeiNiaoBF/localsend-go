# 0005 设备存活使用公告心跳和 LastSeen 过期

- **状态：** 已接受
- **日期：** 2026-11-21
- **范围：** discovery 设备表、CLI 设备事件
- **相关：** [设备发现说明](../discovery.md)、[验证记录](../verification.md)

## 背景

桌面 UI 需要在设备列表中表达设备是否还在线，并避免已经离线的设备一直留在列表里。现有 discovery 只在进程生命周期内保留设备，没有过期或 Removed 事件。

2026-11-21 的观察使用 Go 观察端每 5 秒公告一次，LocalSend 1.18.2 GUI 在启动公告 burst 后持续用 `POST /register` 响应；约 10 分 18 秒内记录到 130 次官方 register，之后仍按约 5 秒一次继续。观察窗口内没有看到官方 GUI 自己周期性组播公告；它主要响应 Go 的公告。期间的 8 条组播来自临时启动的 GoDefaultObserver，不属于官方客户端。

这带来一个限制：如果 Go 只公告一次，官方 GUI 可能只在启动时注册，之后 `LastSeen` 不再刷新。不能只按 `LastSeen` 删除而不提供心跳。

## 决定

- `discover` CLI 默认每 30 秒重发公告；`-announce-interval 0` 仍表示只在启动时公告。
- discovery 使用 `DeviceTTL`（默认 2 分钟）判断过期；只有 `AnnounceInterval > 0` 时才启动过期清理。
- 合法的 `announce: true` 公告会刷新已知设备的 `LastSeen`，无论 register 是否被冷却或并发限制跳过。
- 成功 register、UDP fallback 和收到的 register 请求都继续刷新 `LastSeen`。
- 过期设备从 `Devices()` 快照删除，并发出 `Removed` 事件；事件通道满时仍可能丢弃通知，UI 必须用快照校正。
- 不实现 Stale 状态、主动 `/info` 探测或网络变化自动恢复；这些需要新的触发条件和产品语义。

## 替代方案

| 方案 | 未采用的原因 |
| --- | --- |
| 只按 `LastSeen` 删除，不关心公告心跳 | 官方 GUI 可能只响应公告；没有心跳时会把在线设备误删 |
| Stale 状态，不删除 | 列表可能永久保留离线设备；TTL 和删除语义更简单 |
| 主动探测每个过期候选 | 更可靠，但需要额外网络请求、超时和并发控制；当前观察已证明公告心跳有效 |
| 只在收到官方公告时刷新 | 官方 GUI 在观察窗口内没有周期性公告，会把在线设备标记为过期 |

## 后果

- 默认 discovery 每 30 秒产生一次组播公告；同一子网内会有额外但很小的流量。
- 显式设置 `-announce-interval 0` 会关闭过期清理，避免在没有心跳时误删设备。
- 设备消失最多约 2 分钟（TTL）后才从快照和 UI 中移除；不是实时离线检测。
- `Removed` 是通知，不是日志；事件丢失不影响 `Devices()` 的权威状态。
- 没有 Stale 状态；需要“离线但仍显示”时再新增独立设计。

## 证据

- `internal/discovery/service.go`：公告、register 和 UDP fallback 的 `LastSeen` 更新；过期循环。
- `internal/discovery/store.go`：`Touch`、`RemoveExpired`。
- `cmd/cli/main.go`：默认 30 秒公告、`removed` 事件输出。
- `docs/verification.md` §5：10 分钟观察和测试结果。
