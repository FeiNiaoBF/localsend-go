# LocalSend Go

用 Go 独立实现兼容 LocalSend 的局域网文件传输客户端，桌面端计划通过 MyGo 提供。当前提供可运行的设备发现、文件接收和文件发送 CLI；桌面 UI 尚未实现。LocalSend 名称仅用于说明兼容目标；本项目与 LocalSend 官方项目无隶属或背书关系。

协议目标锁定 LocalSend Protocol v2.2，wire `version` 发送 `"2.2"`。LocalSend 1.18.2 的核心双向互通已实际验证；PIN、官方错误注入和 Linux/macOS/跨 VLAN 仍未覆盖。结果和范围见[验证记录](docs/verification.md)与[决策 0004](docs/decisions/0004-s6-official-interop-scope.md)。

## 适用边界

- 同一可互通局域网内的文件传输；不提供互联网中继、跨 VLAN 保证或断点续传。
- 发现只使用 IPv4 组播；不执行 legacy 子网扫描，也不加入 IPv6 组播。
- 接收默认关闭；没有 PIN、逐次确认或部分接受。
- 当前只在 Windows 11 x64 实机验证；Linux 和 macOS 只做过交叉编译。

## 当前状态

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 设备发现 | 已实现 | IPv4 组播公告与监听、HTTP(S) `register` / `info`、自签名 TLS 身份；Go 对 Go 验证 |
| 文件接收 | 已实现 | `prepare-upload` / `upload` / `cancel`；流式写入临时文件，校验后发布；Go 对 Go 验证 |
| 文件发送 | 已实现 | alias、fingerprint 或显式 URL；HTTPS 固定证书指纹；顺序上传；Go 对 Go 验证 |
| 桌面 UI | 未实现 | 计划通过 MyGo 接入 |
| 官方客户端互通 | 核心已验证 | 目标客户端固定为 LocalSend 1.18.2；双向发现、双向文件、空/100 MiB、拒绝、取消已实测；PIN 和错误注入未覆盖 |
| 设备生命周期 | 已实现 | `discover` 默认每 30 秒公告；`LastSeen` 超过 2 分钟后移除并发出 `removed` 事件；`-announce-interval 0` 禁用过期清理 |

尚未实现：PIN 授权、部分接受、并行发送、断点续传、接收进度事件、IPv6 组播、legacy 子网扫描、Stale 离线状态、网络变化后的自动恢复。完整官方矩阵的暂缓项见[决策 0004](docs/decisions/0004-s6-official-interop-scope.md)。

## 快速开始

需要 Go 1.27.3（`go.mod` 的要求）。以下命令在仓库根目录执行。

### 发现设备

```powershell
go run ./cmd/cli -alias "Go Device"
```

默认使用 HTTPS 和 `53317` 端口，证书保存在用户配置目录的 `localsend-go` 下。另开一个终端运行同机第二实例：

```powershell
go run ./cmd/cli -alias "Go Device 2" -port 53318 `
  -multicast 224.0.0.167:53317 `
  -identity "$env:TEMP\localsend-go-device2"
```

同机多实例必须指定不同的 `-identity` 目录，否则它们共享 fingerprint，会互相视为自身消息。常用参数：

- `-https=false`：明文 HTTP 发现。
- `-json`：每个设备事件输出一行 JSON；事件为 `discovered`、`updated` 或 `removed`。
- `-debug`：输出组播加入、公告接收和注册结果等诊断日志。
- `-announce-interval`：周期性重发公告，默认 30 秒；设为 0 时只在启动时发送，并禁用设备过期。
- `-multicast`：组播组和端口，默认 `224.0.0.167:53317`。

完整参数见 `go run ./cmd/cli -h` 和 `go run ./cmd/cli send -h`。发现成功只证明组播和注册请求在该网络路径上可达，不证明接收或发送可用。

### 接收文件

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:USERPROFILE\Downloads\localsend" -accept
```

只给 `-receive-dir` 而不给 `-accept` 时，`prepare-upload` 返回 403；两者都不给时接收功能关闭。`-accept` 表示不再逐次询问，操作者需要自行判断所在网络是否可信。

### 发送文件

```powershell
go run ./cmd/cli send -to "Peer Alias" .\file.zip

go run ./cmd/cli send -to https://192.168.1.20:53317 `
  -fingerprint <64-hex-sha256> .\file.zip
```

`send` 支持 alias、fingerprint 和显式 URL；HTTPS URL 必须同时提供 `-fingerprint`。HTTP 目标会明确标记为无认证传输。默认无子命令仍是 discover。

## 安全边界

HTTPS 使用自签名证书。发现阶段接受当前有效、自签名的对端证书并记录其 SHA-256（TOFU）；发送端在文件传输连接中固定该指纹，不匹配就失败，不会降级为 TOFU 或明文 HTTP。程序没有全局关闭证书校验。HTTP 模式没有身份认证，Token 和 IP 绑定只能防止误用，不能防止局域网内的主动攻击。

接收端默认拒绝写入；只有同时配置 `-receive-dir` 和 `-accept` 才会接受上传。信任流程和接收授权的取舍见 [决策记录](docs/decisions/README.md)。

## 文档地图

| 我想…… | 看…… |
| --- | --- |
| 了解端点、字段、状态码和协议偏差 | [协议契约](docs/protocol.md) |
| 理解模块边界、依赖方向和启动/关停 | [架构说明](docs/architecture.md) |
| 修改设备发现 | [设备发现实现说明](docs/discovery.md) |
| 修改文件接收 | [文件接收实现说明](docs/transfer.md) |
| 修改文件发送 | [文件发送实现说明](docs/send.md) |
| 知道跑过什么、什么还没验证 | [验证记录](docs/verification.md) |
| 理解决策背景和取舍 | [决策记录](docs/decisions/README.md) |
| 了解协议适配、许可与主要风险 | [项目前期检查说明](docs/项目前期检查说明.md) |
| 对照官方协议 | [LocalSend Protocol](https://github.com/localsend/protocol) |
| 评估桌面 UI 能力 | [MyGo](https://mygo.egoist.dev/) |

## 开发路线

| 阶段 | 工作范围 | 阶段交付 |
| --- | --- | --- |
| 0. 协议与环境验证 | 固定 v2.2 依据和官方测试版本；准备隔离测试环境；验证 MyGo 在目标系统上的窗口、事件和文件选择能力 | 协议说明与技术验证结果 |
| 1. 纯 Go 协议 MVP | 发现设备、HTTPS/TLS、上传协商、授权、流式传输、取消和失败清理 | 可与官方客户端互传文件的 CLI |
| 2. 桌面 MVP | 设备列表、文件选择、接收确认、进度、取消和错误提示 | 可日常试用的 MyGo 原型 |
| 3. 产品化 | 多文件与并发控制、托盘和后台生命周期、网络恢复、安装包和跨平台回归 | Windows / Linux 测试版本 |

## 开发与验证

```powershell
go test ./... -count=1
go vet ./...
go build ./...
```

提交变更前应说明实现覆盖了哪些行为、运行了哪些检查，以及仍未验证的官方互通场景。当前命令和结果的记录见 [验证记录](docs/verification.md)；不要把计划中的功能描述为已经实现。

同机运行多个实例时，使用不同的 `-port` 和不同的 `-identity` 目录，并保持相同的 `-multicast` 组播地址和端口。
