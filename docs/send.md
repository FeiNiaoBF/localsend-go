# 文件发送实现说明

**实现日期：** 2026-11-16  
**协议依据：** [LocalSend Protocol v2.2](protocol.md)（Upload API，发送端）  
**范围：** 目标解析、HTTPS 指纹固定、`prepare-upload`、`upload`、`cancel`。不包含 PIN、并行上传、断点续传、目录递归；官方核心互通结果见[验证记录](verification.md)。  
**相关：** [架构说明](architecture.md) · [验证记录](verification.md)

## 1. 流程

1. 把 alias、fingerprint 或显式 URL 解析为发送目标。
2. 对每个候选地址执行 `GET /api/localsend/v2/info` 预检；HTTPS 在 TLS 握手中固定证书指纹。
3. 预检成功后才进入 `POST /api/localsend/v2/prepare-upload`。
4. 接收端返回 `sessionId` 和每个文件的 Token。
5. 顺序调用 `POST /api/localsend/v2/upload?sessionId=…&fileId=…&token=…`。
6. 任一步失败、部分接受或取消时，尽力调用 `POST /api/localsend/v2/cancel?sessionId=…`。

预检不是协议强制步骤，用于在建立会话前发现地址不可达或证书变化；返回 200、204、404、405 都视为地址可达，因为 `/info` 是调试端点，不能单独阻断 prepare。

## 2. 目标与信任

- **发现得到的目标**：有 HTTPS 地址的设备必须同时满足 `Confirmed` 和 `FingerprintVerified`；fingerprint 必须来自 TLS 证书。HTTP-only 设备可以直接使用，但没有 TLS 身份。
- HTTPS 地址未确认或 fingerprint 未经 TLS 验证时，alias/fingerprint 解析会继续等待；超时后报告“found but not confirmed/verified”，不会把自报 fingerprint 当作可信 pin。
- **显式 HTTPS URL**：必须同时提供 `-fingerprint`，并在 TLS 握手中校验证书当前有效、自签名且 SHA-256 匹配；不匹配直接失败，不回退 TOFU。
- **HTTP 目标**：只允许显式 `http://` 或设备只有 HTTP 地址时使用；没有 TLS 身份，Token 和 IP 绑定只防误用，不防局域网主动攻击。
- 有 HTTPS 地址时不会在失败后降级到 HTTP。只有设备本身没有 HTTPS 地址时才使用 HTTP。
- 预检成功后固定地址；进入 prepare 后不再切换地址，避免在接收端已有会话时重试撞 409。

信任取舍见[决策 0001](decisions/0001-tls-trust-boundaries.md)。

## 3. 文件准备

发送前：

- `os.Stat` 只接受普通文件；目录直接报错，不递归。
- 文件名取 base name，复用协议层校验：非空、UTF-8、无控制字符、无 `/` 或 `\`，不是 `.` / `..`。
- 分块计算 SHA-256，写入 `FileMetadata.SHA256`；每块检查 context，Ctrl+C 可中断哈希。
- 大小来自 stat；MIME 由扩展名推断，未知时 `application/octet-stream`。
- 文件 ID 为 16 字节随机数的十六进制，map key 与 `FileMetadata.ID` 一致。
- 哈希前后比较大小和修改时间，检测哈希期间文件变化。

代价是大文件在 prepare 前多一次完整磁盘读；上传时再读一次。当前接受该成本，以换取接收端能在写入前拿到校验值。

## 4. 上传与错误

端点、字段和状态码的权威说明见[协议契约](protocol.md) §4、§5。发送端的处理规则：

- **顺序上传**。每个文件设置 `Content-Length`，请求体通过 `*os.File` 流式发送，不整体读入内存。
- 进度每 250ms 或达到文件末尾时通过 `SendEvent` 回调；回调在调用 `Send` 的 goroutine 上执行。
- `prepare-upload` 状态：
  - 200：解析 session 和 Token。
  - 204：接收端不需要文件，成功结束，不上传。
  - 401/403/409/429/500：返回 `StatusError`，不重试。
- `prepare-upload` 返回的 Token 少于请求文件数，或包含未知/空 Token：视为部分接受，调用 cancel，不发送任何文件。
- `upload` 非 200：停止剩余文件，记录带文件名的 `StatusError`，调用 cancel。
- 已成功发布的文件不会因为后续失败或 cancel 被删除；`SendResult` 保留已完成文件和失败文件的结果。
- 取消时使用独立的 2 秒 context 调用 cancel，避免主 context 已取消后无法通知接收端。

## 5. CLI

默认无子命令仍是 discover：

```powershell
go run ./cmd/cli -alias "Go Device"
```

发送：

```powershell
go run ./cmd/cli send -to "Peer Alias" file-a.bin file-b.txt

go run ./cmd/cli send -to https://192.168.1.20:53317 `
  -fingerprint <64-hex-sha256> file.bin
```

`send` 参数：

- `-to`：alias、fingerprint、`https://host:port` 或 `http://host:port`。
- `-fingerprint`：HTTPS URL 必填；HTTP URL 不允许。
- `-discover-timeout`：按 alias/fingerprint 等待发现的时间，默认 10 秒。
- `-alias`、`-device-model`、`-device-type`、`-port`、`-multicast`、`-https`、`-identity`、`-debug`：与本机身份和发现一致。
- 文件参数必须是普通文件；目录报错。

别名解析遇到多个同名设备时返回错误并列出 fingerprint。HTTP 目标会明确标记为无认证传输。

## 6. 明确限制

- 无 PIN 支持；接收端要求 PIN 时返回错误。
- 无并行上传；多文件按顺序发送。
- 无重试和断点续传；失败后重新协商会话。
- 无总上传超时或空闲写超时；挂死连接只能靠取消。
- 不支持目录递归、空文件列表或发送文本消息。
- 文件在 prepare 后、上传前被修改时会在上传前被大小/修改时间检查拦下；同大小且同一修改时间的内容变化仍可能由接收端 checksum 发现。
- 发送端仍启动完整的 app（HTTP server + discovery）；`send` 默认 `-port 0`，避免同机接收端占用默认端口，也可显式指定端口。
- 官方 LocalSend 1.18.2 核心发送路径已验证；PIN、官方错误注入和平台矩阵未覆盖，见[验证记录](verification.md)。

## 7. 验证

测试覆盖和当前结果见[验证记录](verification.md)。发送路径覆盖固定 TLS、多文件、2 MiB 文件、`Content-Length`、进度/完成事件、`prepare-upload` 的 200/204/401/403/409/429/500、422 后取消、部分 Token 拒绝、预检回退、错误指纹在 prepare 前失败，以及 Go 对 Go HTTPS 上传。

未验证：PIN、官方错误注入、Linux 实机、并行上传、断点续传、总上传超时。官方 LocalSend 1.18.2 的显式 URL/alias 小文件发送已实际通过。
