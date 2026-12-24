# LocalSend v2.2 协议契约

**目标版本：** LocalSend Protocol v2.2（文档修订版）  
**对照客户端：** LocalSend 1.18.2（阶段 1 核心互通已验证；PIN、错误注入和平台矩阵未覆盖）  
**wire `version`：** `"2.2"`  
**范围：** 本项目使用的设备发现和 Upload API；不覆盖浏览器 Download API、PIN 授权流程和 v3。

本文只记录本项目依赖或实现的 wire 行为，以及和官方文档的偏差。字段和端点的完整定义以[官方协议文档](https://github.com/localsend/protocol/blob/main/README.md)为准；本文不复制其正文。

## 1. 常量

| 项目 | 值 | 说明 |
| --- | --- | --- |
| 默认 HTTP(S) 端口 | `53317` | CLI 发现模式的默认值，可用 `-port` 修改。桌面端和 CLI 发送模式默认由系统分配 |
| 默认组播地址 | `224.0.0.167:53317` | 仅 IPv4 |
| wire `version` | `"2.2"` | 与 LocalSend 1.18.x 一致 |
| 传输协议 | `http` / `https` | 描述设备自己的 HTTP 服务 |

## 2. 设备信息

`DeviceInfo` 用于组播公告和 `register` 请求。字段：

| 字段 | 类型 | 约束与含义 |
| --- | --- | --- |
| `alias` | string | 非空，最多 256 字节，必须是 UTF-8，不能含控制字符 |
| `version` | string | 1–32 字节，不能含控制字符；本实现发送 `"2.2"` |
| `deviceModel` | string，可选 | 最多 256 字节，UTF-8，不能含控制字符 |
| `deviceType` | string，可选 | `mobile` / `desktop` / `web` / `headless` / `server`；未知值按 `desktop` 处理 |
| `fingerprint` | string | 公告和 `register` 请求必填；HTTPS 下为本实现证书 DER 的 SHA-256 大写十六进制 |
| `port` | uint16 | 非零；发送方自己的 HTTP(S) 服务端口 |
| `protocol` | string | `http` 或 `https`；发送方自己的 HTTP 服务协议 |
| `download` | bool | 是否提供浏览器 Download API；本实现固定为 `false` |

`protocol` 描述的是**发送方自己的 HTTP 服务**，不是发送该请求时使用的传输协议。对端服务可以是 HTTPS，但仍通过 HTTP 注册到本机；接收方不能要求它与本次连接协议一致，而应把它记录为对端地址的协议。

解析使用 Go 的 `encoding/json` 后逐字段校验；未知 JSON 字段会被忽略。边界校验不等同于拒绝所有未知字段。

## 3. 发现

### 3.1 公告

设备向 `224.0.0.167:53317` 发送 UDP 组播 JSON。公告在 `DeviceInfo` 基础上增加：

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `announce` | bool | `true` 表示希望对方发起注册；`false` 是 UDP 回退消息，表示低保证发现 |

公告示例：

```json
{
  "alias": "Go Device",
  "version": "2.2",
  "deviceType": "headless",
  "fingerprint": "C0FFEE...",
  "port": 53317,
  "protocol": "https",
  "download": false,
  "announce": true
}
```

启动时连续发送三轮公告，每轮在各接口上发送，组播 TTL 为 1。桌面端和 CLI 发现模式默认每 30 秒再公告一次。CLI 设置 `-announce-interval 0` 会停用周期公告和设备过期清理。桌面端点击“刷新”会立即公告。收到请求注册的公告后，本实现向来源设备的 HTTP(S) 地址发送 `register` 请求。

### 3.2 注册

`POST /api/localsend/v2/register`

- 请求体是 `DeviceInfo`，不包含 `announce`。
- 成功响应 `200`，响应体是 `RegisterResponse`。
- 响应**不包含** `port` 和 `protocol`：调用方已经知道它注册的目标地址，响应只补充设备身份和展示字段。
- HTTPS 下，服务端要求客户端证书；本实现校验证书当前有效且自签名。证书指纹优先于请求 JSON 中的 `fingerprint`。
- 如果请求 JSON 的 `fingerprint` 与证书指纹不一致，本实现记录警告、忽略该设备，但仍返回 `200`。这会让对端认为注册成功，因此只形成单向记录。
- HTTP 下没有证书，`fingerprint` 是自报值，只用于去重和会话归属。

`RegisterResponse` 字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `alias` | string | 设备名 |
| `version` | string | 对端 wire 版本 |
| `deviceModel` | string，可选 | 设备型号 |
| `deviceType` | string，可选 | 设备类型 |
| `fingerprint` | string，可选 | HTTPS 调用方应以证书指纹为准，可忽略该字段；HTTP 下必须是自报指纹 |
| `download` | bool | 是否提供 Download API |

### 3.3 信息端点

`GET /api/localsend/v2/info`

- 返回与 `register` 成功响应相同的 `RegisterResponse`。
- 这是调试端点，不参与发现。
- 在 HTTPS 下仍然要求客户端证书，因为 TLS 的 `ClientAuth` 是连接级设置，没有按路径豁免。

发送端用 `/info` 做预检：`200`、`204`、`404`、`405` 都视为地址可达，因为该端点不是协议强制要求，不能单独阻断后续 `prepare-upload`。

## 4. Upload API

### 4.1 协商

`POST /api/localsend/v2/prepare-upload`

请求体：

```json
{
  "info": { "alias": "Sender", "version": "2.2", "fingerprint": "...", "port": 53317, "protocol": "https", "download": false },
  "files": {
    "<fileId>": {
      "id": "<fileId>",
      "fileName": "example.bin",
      "size": 1048576,
      "fileType": "application/octet-stream",
      "sha256": "<64-hex>",
      "preview": "<optional>",
      "metadata": { "modified": "...", "accessed": "..." }
    }
  }
}
```

`FileMetadata` 约束：

- `id` 必须与 `files` map 的 key 一致。
- `fileName` 必须是 base name：非空、UTF-8、最多 255 字节、不能含控制字符、不能是 `.` / `..`、不能含 `/` 或 `\`。
- `size` 是声明的文件字节数。
- `sha256` 可选；提供时必须是 64 个十六进制字符。
- `preview` 可选，最多 1 MiB。
- `metadata.modified` / `metadata.accessed` 当前被接收端忽略，只为兼容官方客户端解码。
- HTTPS 下 `info.fingerprint` 可以省略或与证书不一致；接收端以客户端证书的 SHA-256 作为会话键。HTTP 下该字段是自报值，缺失时回退到发送方 IP。

响应：

- `200`：`{"sessionId":"...","files":{"<fileId>":"<token>"}}`。
- `204`：文件列表为空，不需要上传。

### 4.2 上传

`POST /api/localsend/v2/upload?sessionId=...&fileId=...&token=...`

- 请求体是文件原始字节，长度必须等于 `size`。
- `200` 表示文件已校验并发布。
- 取消或失败后，已完成的文件不会回滚；未完成的临时文件会被清理。

### 4.3 取消

`POST /api/localsend/v2/cancel?sessionId=...`

- `200` 表示会话已取消，或会话本来就不存在。
- `400` 表示缺少 `sessionId`。
- 协议没有规定在途 `upload` 如何中止、取消如何确认；本实现取消会话、清理临时文件，并让在途上传返回 `409`。

## 5. 状态码

本节记录本项目接收端实际返回的状态码；其中一部分由协议定义，另一部分是本地实现（例如 413、500）。未列出的实现细节以代码为准。资源上限见[文件接收实现说明](transfer.md) §4。

| 端点 | 成功 | 失败 |
| --- | --- | --- |
| `POST /register` | `200` | `400` 请求无效；`401` 缺少或无效客户端证书；`413` 请求体超过 64 KiB；`404` / `405` 路径或方法不匹配 |
| `POST /prepare-upload` | `200` 会话已建立；`204` 空文件列表 | `400` 请求无效、文件数或总量超限；`403` 接收关闭、发送方不可信、offer 被拒绝或超时；`409` 同一发送方已有活动会话；`429` 会话过多；`500` 创建会话失败 |
| `POST /upload` | `200` 文件已发布 | `400` 缺参数或大小不符；`403` 会话、Token 或 IP 无效；`409` 文件状态冲突或会话已取消；`422` SHA-256 不符；`500` 落盘失败 |
| `POST /cancel` | `200` | `400` 缺少 `sessionId`；未知会话仍返回 `200` |

## 6. 与官方文档的差异和未实现项

- **wire `version`。** 官方 v2.2 文档的发现 JSON 示例仍写 `"2.0"`；锁定的 LocalSend 1.18.x 使用 `"2.2"`。本实现发送 `"2.2"`，解析时不限制具体版本字符串。
- **注册响应字段。** 本实现不返回 `port` 和 `protocol`，因为调用方已经知道目标地址。
- **`protocol` 语义。** 它描述发送方自己的服务，不要求与注册连接的传输协议一致。
- **PIN。** 不支持；接收端没有 PIN 设置，发送端遇到 PIN 要求时按错误处理。
- **部分接受。** 不支持；`prepare-upload` 要么接受全部文件，要么整体拒绝。
- **并行上传。** 协议允许并行；接收端最多同时处理 8 个上传，发送端按顺序上传。
- **断点续传和重试。** 不支持；失败后需要重新协商会话。
- **SHA-256。** 协议字段可选；本实现发送端总是计算并发送，接收端在字段存在时校验，不匹配返回 `422`。
- **取消语义。** 协议没有细化在途请求和确认行为；本实现的处理见 §4.3。
- **浏览器 Download API。** 未实现。
- **IPv6 组播和 legacy 子网扫描。** 未实现。
- **HTTP 模式。** 没有身份认证；只适用于明确接受无认证发现的环境。
- **官方客户端互通。** LocalSend 1.18.2 的核心双向发现、双向文件、空/100 MiB、拒绝和取消已实际验证；PIN、官方错误注入和平台矩阵未覆盖，见[验证记录](verification.md)。

## 7. 相关文档

- [设备发现实现说明](discovery.md)：组播、注册、设备表和信任边界。
- [文件接收实现说明](transfer.md)：会话、临时文件、校验、清理和资源上限。
- [文件发送实现说明](send.md)：目标解析、预检、固定指纹和错误处理。
- [验证记录](verification.md)：已运行和未运行的项目。
