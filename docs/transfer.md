# 文件接收实现说明

**实现日期：** 2026-11-15  
**协议依据：** LocalSend Protocol v2.2（Upload API）  
**范围：** `prepare-upload`、`upload`、`cancel` 的接收端。不包含发送端、PIN、部分接受、断点续传、浏览器下载 API。

## 1. 结论

接收端实现了 LocalSend 上传 API 的完整协商与落盘流程：

1. 发送方用 `POST /api/localsend/v2/prepare-upload` 提交设备信息和文件元数据。
2. 接收方接受后返回 `sessionId` 和每个文件的随机 Token。
3. 发送方按文件调用 `POST /api/localsend/v2/upload?sessionId=…&fileId=…&token=…`，请求体是文件二进制。
4. 接收方流式写入临时文件，校验声明大小和可选 SHA-256，成功后 rename 为最终文件。
5. 发送方可以调用 `POST /api/localsend/v2/cancel?sessionId=…` 取消会话。

接收成功只证明该文件在声明的路径上完成校验并发布；不证明官方客户端互通，也不证明发送端可用。

## 2. 端点与状态码

| 方法 | 路径 | 成功 | 主要失败 |
| --- | --- | --- | --- |
| POST | `/api/localsend/v2/prepare-upload` | 200 + `{sessionId, files:{fileId:token}}`；空文件列表 204 | 400 请求无效；403 拒绝/关闭；409 已有会话；429 会话过多 |
| POST | `/api/localsend/v2/upload` | 200，无响应体 | 400 缺参数/大小不符；403 Token 或 IP 无效；409 文件状态冲突；422 SHA-256 不符；500 落盘失败 |
| POST | `/api/localsend/v2/cancel` | 200，无响应体 | 400 缺少 `sessionId`；未知会话仍返回 200 |

`prepare-upload` 的 `info.fingerprint` 在 HTTPS 下可以省略或与证书不一致；接收方以客户端证书的 SHA-256 为准。HTTP 下该字段是自报值，只用于会话归属，IP 绑定仍然生效。

## 3. 接收授权

CLI 需要同时显式指定两项：

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:USERPROFILE\Downloads\localsend" -accept
```

- 只给 `-receive-dir`：`prepare-upload` 返回 403，不接收文件。
- 两者都不给：不注册上传路由，接收功能关闭。
- 只给 `-accept`：CLI 启动前报错。

当前没有交互式确认，也没有 PIN。`-accept` 表示“对这些文件不再逐次询问”，使用者需要自己判断所在网络是否可信。

## 4. 会话与文件处理

- 会话 ID 为 16 字节随机数的十六进制；每个文件 Token 为 32 字节随机数；比较使用常量时间。
- 会话绑定发送方 IP；`upload` 的 IP 必须与会话一致。
- 同一发送方指纹同时只能有一个未完成会话；新会话返回 409。会话所有文件到达终态后，发送方可以立即发起新会话。
- `prepare-upload` 接受全部文件；当前不支持部分接受。
- 文件按声明大小流式写入接收目录内的 `.localsend-*.part` 临时文件，不把整个文件读入内存。
- 接收过程同时计算 SHA-256。声明了 `sha256` 时必须匹配，否则返回 422；未声明时只校验大小。
- 校验通过后 `fsync`、关闭、chmod 0644，再 rename 到最终名称；失败、取消、过期或进程退出时删除临时文件。
- 文件名必须是 base name：拒绝空名、`.`、`..`、`/`、`\` 和控制字符；目标已存在时追加 ` (n)`，不覆盖已有文件。
- 会话空闲 10 分钟后过期；有上传进行中的会话不会因空闲计时被清理。
- 进程退出时取消所有会话并删除未完成的临时文件；已完成文件保留。

## 5. 资源上限

| 项目 | 默认值 |
| --- | --- |
| 单会话文件数 | 4096 |
| 单会话声明总量 | 1 TiB |
| 同时存在的会话 | 64 |
| 并发上传 | 8 |
| `prepare-upload` 请求体 | 4 MiB |
| `preview` 字段 | 1 MiB |
| 空闲会话 | 10 分钟 |
| 上传空闲超时 | 30 秒 |

这些是资源预算，不是协议规定；具体数值集中在 `internal/transfer/service.go` 和 `handlers.go`。1 TiB 只作为防止荒谬声明的 sanity 上限，不保证磁盘一定能容纳。

## 6. HTTPS 与信任

- 服务端 TLS 仍使用 `security.ServerTLSConfig`：要求客户端证书，但不在握手阶段建立 CA 信任链。
- `prepare-upload` 在 HTTPS 下调用 `security.VerifySelfSigned` 并要求证书当前有效；失败返回 403。
- 会话键优先使用证书 SHA-256；HTTP 模式使用请求中的 `fingerprint`，缺失时回退到发送方 IP。
- HTTP 模式没有身份认证；Token 和 IP 绑定只防止误用，不防止局域网内主动攻击。只在明确接受无认证发现的环境使用。

## 7. 明确限制

- **发送端未实现。** 当前只能接收。
- **无 PIN。** 接收方不设置 PIN；发送方要求 PIN 的场景不在范围内。
- **无部分接受。** `prepare-upload` 要么接受全部文件，要么整体拒绝。
- **无断点续传和重试语义。** 失败文件标记为 failed，重复上传返回 409；发送方需要重新协商会话。
- **无接收进度事件。** 核心只记录日志；UI 事件和逐文件进度留到桌面阶段。
- **跨进程同名文件竞态。** 进程内用互斥锁选择不冲突的名称；两个进程写同一目录仍可能竞争，最终 rename 由操作系统决定。
- **Windows 保留名。** `CON`、`NUL` 等名称可能在上传发布时被操作系统拒绝，当前不预先拦截。
- **未验证官方客户端。** 只运行了 Go 对 Go 的真实 HTTP 上传。
- **未验证 Linux 实机。** 当前实测环境为 Windows 11 x64。

## 8. 运行与验证

运行接收端：

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:TEMP\localsend-received" -accept
```

已执行的检查：

```text
go test ./... -count=1    # 86 passed
go vet ./...              # clean
GOOS=linux  go build ./... # 通过
GOOS=darwin go build ./... # 通过
```

测试覆盖：会话协商、拒绝、空文件、2 MiB 流式文件、SHA-256 不符、大小不符、错误 Token、错误 IP、重复上传、取消、过期、路径穿越、同名文件后缀、临时文件清理。未覆盖：官方 LocalSend 1.18.2 互通、Linux 实机、PIN、PIN 会话、并发多文件压力。

## 9. 实现决策

- 先写临时文件，校验后再 rename；不在校验前让文件出现在目标名称上。
- 会话绑定 IP 和 Token，避免同一局域网内其他主机复用会话字串。
- 失败文件不让会话无限重试；发送方重新 `prepare-upload` 更清晰。
- 会话过期时间按最后一次活动计算；上传进行中的会话不清理。
- 接收授权用两个显式 flag，而不是“有目录就收”，避免默认暴露写入能力。
- 进度事件不在本轮加；CLI 先通过日志确认接收结果，UI 需要时再定义事件模型。
