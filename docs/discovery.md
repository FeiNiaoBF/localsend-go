# 设备发现实现说明

**实现日期：** 2026-11-11  
**协议依据：** [LocalSend Protocol v2.2](protocol.md)（文档修订版；wire `version` 使用 `"2.2"`，与 LocalSend 1.18.x 一致）  
**范围：** IPv4 UDP 组播发现、HTTP(S) `/register` 双向注册、设备去重与输出。不包含文件传输。  
**相关：** [架构说明](architecture.md) · [验证记录](verification.md)

## 1. 结论

Go 程序发现 LocalSend 设备的核心路径是：

1. 在 UDP `224.0.0.167:53317` 上加入组播组并监听。
2. 向组播组发送 `announce: true` 的 JSON 公告。
3. 收到其他设备的公告后，向公告来源地址的 HTTP(S) 服务发送 `POST /api/localsend/v2/register`。
4. 用注册响应中的设备信息建立设备表；HTTPS 模式使用对端证书的 SHA-256 作为可信指纹。
5. HTTP 注册失败时，向公告来源发送 `announce: false` 的 UDP 回退消息；收到该消息的设备将其标记为未确认（unconfirmed）。

发现成功只证明注册请求可达，不证明上传接口、TLS 身份固定或文件传输可用。

## 2. 默认参数

| 项目 | 值 |
| --- | --- |
| IPv4 组播地址 | `224.0.0.167` |
| UDP 端口 | `53317` |
| HTTP(S) 端口 | CLI 发现模式使用 `53317`，桌面端和 CLI 发送模式由系统分配 |
| 组播 TTL | `1`（仅本地链路） |
| 组播回环 | 开启；用指纹过滤自己的消息 |
| 公告次数 | 启动时依次等待 100 ms、500 ms、2 s，各公告一次。之后桌面端和 CLI 发现模式默认每 30 秒公告一次，CLI 发送模式不重复公告 |
| 注册超时 | 每次 2s（可配置） |
| 设备过期 | `LastSeen` 超过 2 分钟；仅在公告间隔大于 0 时清理 |
| 协议版本字符串 | `"2.2"` |

官方 v2.2 文档的公告示例使用 `"version": "2.0"`，但 LocalSend 1.18.x 的源码常量为 `"2.2"`。本实现发送 `"2.2"`，解析时不限制具体版本字符串。

## 3. 消息与流程

```mermaid
sequenceDiagram
    participant A as Go 设备 A
    participant M as 224.0.0.167:53317
    participant B as LocalSend 设备 B
    A->>M: 公告 announce=true（alias/port/protocol/fingerprint）
    M->>B: 组播公告
    B->>A: POST /api/localsend/v2/register（B 的设备信息）
    A-->>B: 200（A 的设备信息，无 port/protocol）
    B->>M: B 自己的公告
    M->>A: 组播公告
    A->>B: POST /api/localsend/v2/register
    B-->>A: 200
```

公告 JSON：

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

注册请求与公告的字段基本相同，但不包含 `announce`：

```json
{
  "alias": "Go Device",
  "version": "2.2",
  "deviceType": "headless",
  "fingerprint": "C0FFEE...",
  "port": 53317,
  "protocol": "https",
  "download": false
}
```

注册响应**不包含** `port` 和 `protocol`；原因和完整字段约束见[协议契约](protocol.md) §3。UDP 回退消息则把 `announce` 设为 `false`，其余字段与公告相同。

注册请求体里的 `protocol` 描述**发送方自己的 HTTP 服务**，不是发送该请求时使用的传输协议；两者可以不同。接收方不能要求它与本次连接协议一致，而应把 `protocol` 记录为对端地址的协议。

补充图（本地打开）：[发现调用关系](call-graph.html)、[注册双向时序](sequence-register.html)。

## 4. 设备去重与地址

- 主键是 `fingerprint`。同一设备通过多个网卡、IPv4 与回环地址被发现时合并为一条记录。
- 地址按“非回环优先、IP、端口、协议”稳定排序，最多保留 8 个。
- `confirmed=true` 表示至少一次 HTTP(S) 注册成功。
- 只收到 UDP 回退消息时记录为 `confirmed=false`，因为该信息未经 HTTP 交换确认。
- `LastSeen` 会在合法公告、register 和 UDP fallback 时刷新；仅刷新时间不会产生 CLI 事件，别名、地址、确认状态等可见字段变化才输出 `updated`。
- 超过 `DeviceTTL`（默认 2 分钟）未刷新的设备会从设备表删除并输出 `removed`。`-announce-interval 0` 禁用清理，避免没有公告心跳时误删在线设备。
- CLI 事件类型为 `discovered`、`updated`、`removed`；`-json` 每个事件输出一行，`removed` 仍带最后一份设备快照。事件可能因缓冲区满而丢弃，UI/调用方应以 `Devices()` 快照校正。
- 设备表最多 1024 条，满时淘汰最久未见的记录。
- 同一指纹的注册请求有 2 秒冷却，避免公告重传和多网卡重复触发注册风暴。

模块划分和启动顺序见[架构说明](architecture.md)。

## 5. HTTPS 与信任边界

- 启动时生成或加载 ECDSA P-256 自签名证书，默认保存在 `os.UserConfigDir()/localsend-go/`。
- HTTPS 模式下，证书 DER 的 SHA-256 大写十六进制即公告和注册请求中的指纹。
- 注册服务端使用 `tls.RequireAnyClientCert`：要求客户端证书，但不建立 CA 信任链；服务端另行检查证书自签名和有效期，与 LocalSend 的自签名模型一致。
- 收到的 `/register` 若通过 TLS，服务端用握手中的客户端证书计算指纹，并校验请求 JSON 中的指纹是否一致；不一致时记录警告并忽略该设备，但仍返回 `200`。
- HTTP(S) 注册服务最多同时接受 `256` 个 TCP 连接，HTTP 与 HTTPS 行为一致。限流器位于原始 listener 外、TLS 内层；若把限流器套在 TLS 外层，`http.Server` 将看不到 `*tls.Conn`，`r.TLS` 为 nil，客户端证书与指纹校验路径会失效。
- 发起的 `/register` 使用独立的 `http.Transport`，只在该传输上接受当前时间有效且自签名的对端证书（LocalSend 对端为自签名），并在响应后读取对端证书指纹。没有全局关闭证书校验；文件传输连接在发送端使用 `security.PinnedClientTLSConfig` 固定该指纹。
- HTTP 模式没有证书，指纹由对端自报，可被伪造。HTTP 仅适用于明确接受无认证发现的环境。

信任取舍见[决策 0001](decisions/0001-tls-trust-boundaries.md)。

## 6. 明确限制

- **仅 IPv4 组播。** LocalSend 当前还有 IPv6 组播扩展（`ff12::fd3a:e420`），本实现未加入。
- **未实现 legacy 子网扫描。** 组播失败时不会逐个探测本地网段，避免未经用户预期的全网扫描。
- **组播不保证可达。** VLAN、AP isolation、VPN、Windows 防火墙和虚拟网卡都可能阻止组播或注册 TCP。TTL=1 限制了跨路由。
- **设备过期依赖公告心跳。** 默认 `discover` 每 30 秒公告一次；若显式设置 `-announce-interval 0`，不会进行 `LastSeen` 过期清理，也不会有 Removed 事件。没有 Stale 状态，也没有主动探测。
- **网络变化后需重启。** 进程启动后不会监听接口/地址变化；切换 Wi-Fi、VPN 或休眠恢复后应重新启动发现服务。
- **官方客户端核心互通已验证。** LocalSend 1.18.2 GUI/CLI 与 Go 的双向发现和注册已实际通过；PIN、错误注入和平台矩阵未覆盖，见[验证记录](verification.md)。
- **未验证 Linux。** 当前实测环境为 Windows 11 x64；Linux 的 `SO_REUSEPORT` 路径已实现但未运行。
- **同机多实例必须使用不同身份目录。** 否则它们共享同一 fingerprint，会被对方当作自身消息忽略。

## 7. 运行与验证

启动默认 HTTPS 发现：

```powershell
go run ./cmd/cli -alias "Go Device"
```

同机再启动一个实例（HTTP 端口不同，组播端口相同）：

```powershell
go run ./cmd/cli -alias "Go Device 2" -port 53318 `
  -multicast 224.0.0.167:53317 `
  -identity "$env:TEMP\localsend-go-device2"
```

主要参数：

- `-https=false`：使用明文 HTTP 注册服务并公告 `http`。
- `-json`：每个设备事件输出一行 JSON；事件为 `discovered`、`updated` 或 `removed`。
- `-debug`：输出组播加入、收到公告、注册成功等诊断日志。
- `-announce-interval`：周期性重发公告，默认 30 秒；0 表示只在启动时发送，并禁用设备过期。
- `-identity`：证书目录。同机多实例必须不同。

测试覆盖和当前结果见[验证记录](verification.md)。其中包含同一台 Windows 主机上两个实例通过 HTTP、HTTPS 和混合协议完成组播公告、注册和去重的集成测试。

已执行：官方 LocalSend 1.18.2 双向发现和核心文件传输。未执行：Linux 实机、跨 VLAN/VPN、完整防火墙矩阵、PIN。

## 8. 实现决策

- wire `version` 发送 `"2.2"`，因为锁定的 LocalSend 1.18.x 使用该值；协议文档示例中的 `"2.0"` 仅作旧版参考。
- 注册响应不返回 `port` / `protocol`；调用方以它实际注册的目标地址为准。
- 只有在 HTTP(S) 注册成功后才标记 `confirmed=true`。UDP 回退消息只作为低保证的发现结果，标记为未确认。
- HTTP 模式仍使用持久化证书的 SHA-256 作为 fingerprint，而不是每次启动生成随机字符串。协议只要求它是稳定唯一标识；这样重启后仍能去重，并且与 HTTPS 模式的身份一致。
- 组播每个接口发送一次，TTL=1，并开启组播回环以支持同机多实例；通过 fingerprint 过滤自身消息。
- 发现阶段的 TLS 是 TOFU：接受当前有效、自签名的对端证书并记录其 SHA-256。这个信任只用于注册交换；后续文件传输必须固定该指纹。
- 地址排序是稳定的（非回环优先），避免多网卡/回环地址反复到达导致 CLI 事件和主地址抖动。
