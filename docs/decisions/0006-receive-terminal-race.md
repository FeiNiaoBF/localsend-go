# 0006 接收取消与完成按 session 锁线性化

- **状态：** 已接受
- **日期：** 2026-11-21
- **范围：** transfer 接收会话终态、`ReceiveEvents`/`Sessions`
- **相关：** [接收说明](../transfer.md)、[验证记录](../verification.md)

## 背景

接收上传、发送方取消和会话过期可能并发。如果取消先删除会话，而上传仍可能在检查 `context` 之后完成 rename，就会出现：

- cancelled 之后又出现 file-progress、failed 或 file-done；
- 已取消的文件被发布到接收目录；
- `Sessions()` 已经看不到会话，UI 无法用快照校正终态。

事件通道本身不是根因；根因是完成、失败、进度和取消没有共享同一个状态转换点。

## 决定

- `session.mu` 是状态转换的线性化点；`session.eventMu` 是该会话事件发送的序列化点。统一锁顺序为 `eventMu → session.mu`。
- `complete`、`fail`、`setProgress` 在持有 session 锁时检查 `canceled`；取消后返回失败且不更新文件状态。
- accepted、file-started、progress、failed、file-done、session-done、cancelled 的转换和发送都在同一 `eventMu` 临界区内完成；事件发送仍是非阻塞的。
- `cancelSession` 在 session 锁内拒绝已完成（`done` 或所有文件已终态）的会话；这类迟到取消返回 200，但不会产生 cancelled，也不会删除已完成会话。
- `handleCancel` 先取消、再移除会话；取消失败时保持会话和快照。
- 上传在 rename 后调用 `complete`。如果此时取消已经赢得锁，`complete` 返回失败；处理器删除刚发布的最终文件并返回 409，不发出 file-done。
- `cancelled` 事件带 `stateErr` 原因；`Sessions()` 不返回 cancelled 会话。
- “取消先赢”与“完成先赢”由 `eventMu`/session 锁决定，不依赖时间窗口；一旦所有文件终态，完成优先。

## 替代方案

| 方案 | 未采用的原因 |
| --- | --- |
| 取消永远优先，即使文件已经完成 | 会删除/抹掉已完成文件，并让迟到的取消产生误导性终态 |
| 完成永远优先，取消只清理临时文件 | 取消可能在发布前成功却仍发布文件，违反用户预期 |
| 只用 session 锁，不序列化事件发送 | 转换完成到事件入队之间仍有窗口，cancelled 后可能到达已转换的文件事件 |
| 用事件序列号或单独事件锁排序 | `eventMu` 承担这个小范围序列化；单独序列号仍需要文件和状态转换的锁 |
| 只在 handler 里补 context 检查 | 检查与 rename/complete 之间仍有窗口，不能形成线性化点 |

## 后果

- UI 在 cancelled 之后不会再收到该会话的 progress、failed、file-done、file-started 或 session-done；快照也不包含已取消会话。
- 多文件会话中，取消前已完成的文件仍保留，取消后未完成的文件不发布。
- 迟到的取消不会删除已完成会话；调用方看到 200 并不表示会话变成了 cancelled。
- 接收事件仍可能丢失；`Sessions()` 是权威状态，UI 必须用快照校正。快照是瞬时值，并发取消可能返回一次旧快照。
- 该规则只适用于接收会话，不改变发送端取消和 discovery 生命周期。

## 证据

- `internal/transfer/session.go`：`complete`、`fail`、`setProgress`、`cancelSession` 的锁内检查。
- `internal/transfer/handlers.go`：取消先取消后移除；rename 后 complete 失败删除最终文件。
- `internal/transfer/receive_events_test.go`：取消中上传、取消先赢、完成先赢、多文件取消事件顺序测试。
- `docs/verification.md` §6：135 passed 和并发测试记录。
