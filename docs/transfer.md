# 文件接收实现说明

**实现日期：** 2026-11-15  
**协议依据：** [LocalSend Protocol v2.2](protocol.md)（Upload API）  
**范围：** `prepare-upload`、`upload`、`cancel` 的接收端。发送端见 [send.md](send.md)；不包含 PIN、部分接受、断点续传、浏览器下载 API。  
**相关：** [架构说明](architecture.md) · [验证记录](verification.md)

## 1. 结论

接收端实现了 LocalSend 上传 API 的完整协商与落盘流程：

1. 发送方用 `POST /api/localsend/v2/prepare-upload` 提交设备信息和文件元数据。
2. 接收方接受后返回 `sessionId` 和每个文件的随机 Token。
3. 发送方按文件调用 `POST /api/localsend/v2/upload?sessionId=…&fileId=…&token=…`，请求体是文件二进制。
4. 接收方流式写入临时文件，校验声明大小和可选 SHA-256，成功后 rename 为最终文件。
5. 发送方可以调用 `POST /api/localsend/v2/cancel?sessionId=…` 取消会话。

接收成功只证明该文件在声明的路径上完成校验并发布；不单独证明官方客户端完整兼容，也不证明发送端可用。核心互通结果见[验证记录](verification.md)。

端点、请求字段和状态码的权威说明见[协议契约](protocol.md) §4、§5；本节只讲接收端的判定、资源和清理行为。

## 2. 接收授权

CLI 需要同时显式指定两项：

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:USERPROFILE\Downloads\localsend" -accept
```

- 只给 `-receive-dir`：`prepare-upload` 返回 403，不接收文件。
- 两者都不给：不注册上传路由，接收功能关闭。
- 只给 `-accept` 或 `-ask`：CLI 启动前报错。
- `-ask`：显示 offer，读取 `y`/`n`；EOF 拒绝待确认 offer。

CLI 支持三种接收模式：默认拒绝、`-accept` 自动接受、`-ask` 逐次确认。`-ask` 必须配合 `-receive-dir`，不能与 `-accept` 或 `-json` 同用；app/UI 可继续使用 `AcceptTransfer`/`RejectTransfer`/`CancelReceive`。取舍见[决策 0007](decisions/0007-receive-offer-contract.md)和[决策 0008](decisions/0008-cli-ask.md)。

## 3. 会话与文件处理

- 会话 ID 为 16 字节随机数的十六进制；每个文件 Token 为 32 字节随机数；比较使用常量时间。
- 会话绑定发送方 IP；`upload` 的 IP 必须与会话一致。
- 同一发送方指纹同时只能有一个未完成会话；新会话返回 409。会话所有文件到达终态后，发送方可以立即发起新会话。
- `prepare-upload` 只支持全部接受或全部拒绝；不支持部分接受。
- ask 模式下会话先进入 `offered` 状态，文件元数据可见但没有 Token；接受后才生成 Token，拒绝、超时、发送方断开或服务关闭都不会写文件。
- 文件按声明大小流式写入接收目录内的 `.localsend-*.part` 临时文件，不把整个文件读入内存。
- 接收过程同时计算 SHA-256。声明了 `sha256` 时必须匹配，否则返回 422；未声明时只校验大小。
- 校验通过后 `fsync`、关闭、chmod 0644，再 rename 到最终名称；失败、取消、过期或进程退出时删除临时文件。
- 文件名必须是 base name：拒绝空名、`.`、`..`、`/`、`\` 和控制字符；目标已存在时追加 ` (n)`，不覆盖已有文件。
- 会话空闲 10 分钟后过期；有上传进行中的会话不会因空闲计时被清理。
- 进程正常退出时取消所有会话并删除未完成的临时文件；已完成文件保留。

发布顺序和替代方案见[决策 0002](decisions/0002-upload-publish-order.md)。

## 4. 接收事件与快照

接收端通过 `Service.ReceiveEvents()` 提供事件流，通过 `Service.Sessions()` 提供权威快照。app 层对应暴露 `App.ReceiveEvents()` 和 `App.Sessions()`；CLI 不新增参数，也不打印这些事件，现有日志和 `-accept` 行为不变。

| 事件状态 | 含义 |
| --- | --- |
| `offered` | ask 模式下等待调用方决定；快照包含文件元数据但没有 Token |
| `accepted` | 调用方已接受，会话获得 Token；包含 session ID、发送方 alias/fingerprint |
| `file-started` | 某个文件开始写入 |
| `file-progress` | 进度；每 250ms 或 1 MiB 最多一次 |
| `file-done` | 文件已校验并发布，带最终路径 |
| `failed` | 文件失败，带文件信息和错误 |
| `session-done` | 所有文件到达终态且没有活动上传 |
| `rejected` | 调用方拒绝 offer；rejected 会话不会保留在快照中 |
| `cancelled` | 会话被发送方取消、超时或服务关闭；cancelled 会话不会保留在快照中 |

事件通道容量 64；发送是非阻塞的，通道满时事件会丢弃。**`Sessions()` 才是权威状态**：UI 重连或事件丢失后必须读取快照校正。快照是瞬时值，并发取消可能返回一次旧快照；下一次快照以新状态为准。快照包含活动会话和最近完成、尚未过期的会话；取消的会话不会作为新快照返回，已完成会话保留到现有会话 TTL 过期。文件状态为 `pending`、`uploading`、`done` 或 `failed`，文件列表按文件 ID 稳定排序。

取消与完成按 session 状态锁和 session 级事件锁线性化，取舍见[决策 0006](decisions/0006-receive-terminal-race.md)：

- 文件尚未全部终态时，取消成功；后续 progress、failed、file-done 事件被抑制。
- 所有文件都已终态后，完成优先；迟到的取消返回 200，但不会产生 `cancelled`，也不会删除已完成会话。
- 如果取消发生在最终 rename 之后、complete 之前，complete 失败，刚发布的文件被删除，返回 409，不发 file-done。
- 所有会话事件在同一个 `eventMu` 下转换和发送，取消赢得事件锁后不会再出现该会话的文件事件。

接收未启用时 `App.ReceiveEvents()` 返回已关闭 channel，不会让 UI 的 `select` 永久挂起；消费者应检查 receive 的 `ok` 值。

app 层命令：

- `AcceptTransfer(sessionID)`：接受 offered 会话；
- `RejectTransfer(sessionID)`：拒绝 offered 会话；
- `CancelReceive(sessionID)`：取消 accepted 或正在上传的会话；offered 仍应使用拒绝命令；
- 接收未启用时返回 `ErrReceiveDisabled`；app 还导出 `ErrReceiveOfferNotFound`、`ErrReceiveOfferNotPending`、`ErrReceiveSessionNotFound`、`ErrReceiveSessionNotActive`，UI 不需要 import transfer 判断常见错误；
- rejected/cancelled 会话不保留在 `Sessions()` 中，UI 通过事件观察终态。

CLI 授权：`-receive-dir` 开启路由，`-accept` 自动接受，`-ask` 逐次确认；`-ask` 需要 `-receive-dir`，不能与 `-accept` 或 `-json` 同用。app 的 `ReceiveApproval` 为空时从旧 `AcceptTransfers` 映射为 auto/deny；显式 `ReceiveApproval` 优先。

## 5. 资源上限

| 项目 | 默认值 |
| --- | --- |
| 单会话文件数 | 4096 |
| 单会话声明总量 | 1 TiB |
| 同时存在的会话 | 64 |
| 并发上传 | 8 |
| `prepare-upload` 请求体 | 4 MiB |
| ask offer 超时 | 30 秒（可配置） |
| `preview` 字段 | 1 MiB |
| 空闲会话 | 10 分钟 |
| 上传空闲超时 | 30 秒 |

这些是资源预算，不是协议规定；具体数值集中在 `internal/transfer/service.go` 和 `handlers.go`。1 TiB 只作为防止荒谬声明的 sanity 上限，不保证磁盘一定能容纳。

## 6. HTTPS 与信任

- 服务端 TLS 仍使用 `security.ServerTLSConfig`：要求客户端证书，但不在握手阶段建立 CA 信任链。
- `prepare-upload` 在 HTTPS 下调用 `security.VerifySelfSigned` 并要求证书当前有效；失败返回 403。
- 会话键优先使用证书 SHA-256；HTTP 模式使用请求中的 `fingerprint`，缺失时回退到发送方 IP。
- HTTP 模式没有身份认证；Token 和 IP 绑定只防止误用，不防止局域网内主动攻击。只在明确接受无认证发现的环境使用。

信任取舍见[决策 0001](decisions/0001-tls-trust-boundaries.md)。

## 7. 明确限制

- **无 PIN。** 接收方不设置 PIN；发送方要求 PIN 的场景不在范围内。
- **无部分接受。** `prepare-upload` 要么接受全部文件，要么整体拒绝。
- **CLI ask 是终端模式。** `-ask` 已接入 stdin 提示，但没有桌面 UI、拖放或托盘。
- **无断点续传和重试语义。** 失败文件标记为 failed，重复上传返回 409；发送方需要重新协商会话。
- **CLI 不输出接收事件。** 核心已提供 `ReceiveEvents()`/`Sessions()`，但 CLI 仍只打印接收日志；UI 接入后再消费事件。
- **进程崩溃可能遗留临时文件。** 正常退出、取消和过期会清理；强制终止或断电后不会在下次启动时自动清扫 `.localsend-*.part`。
- **跨进程同名文件竞态。** 进程内用互斥锁选择不冲突的名称；两个进程写同一目录仍可能竞争，最终 rename 由操作系统决定。
- **Windows 保留名。** `CON`、`NUL` 等名称可能在上传发布时被操作系统拒绝，当前不预先拦截。
- **官方客户端核心互通已验证。** LocalSend 1.18.2 GUI/CLI 的接收路径已实际通过；PIN、错误注入和平台矩阵未覆盖。
- **未验证 Linux 实机。** 当前实测环境为 Windows 11 x64。

## 8. 运行与验证

运行接收端：

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:TEMP\localsend-received" -accept
```

测试覆盖和当前结果见[验证记录](verification.md)。其中包含会话协商、拒绝、空文件、2 MiB 流式文件、SHA-256 不符、大小不符、错误 Token、错误 IP、重复上传、取消、过期、路径穿越、同名文件后缀、临时文件清理，以及接收事件顺序和快照。

未覆盖：PIN、官方错误注入、Linux 实机、并发多文件压力。官方 LocalSend 1.18.2 的 GUI/CLI 接收路径已实际通过。

## 9. 实现决策

- 先写临时文件，校验后再 rename；不在校验前让文件出现在目标名称上。
- 会话绑定 IP 和 Token，避免同一局域网内其他主机复用会话字串。
- 失败文件不让会话无限重试；发送方重新 `prepare-upload` 更清晰。
- 会话过期时间按最后一次活动计算；上传进行中的会话不清理。
- 接收授权用两个显式 flag，而不是“有目录就收”，避免默认暴露写入能力。
- 接收事件、offer 和接受/拒绝命令已在 transfer/app/CLI 提供；CLI `-ask` 消费 offered/cancelled 事件，UI 后续消费 `ReceiveEvents()`、`Sessions()` 和命令。
