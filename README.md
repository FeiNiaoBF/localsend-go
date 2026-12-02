# LocalSend Go

用 Go 独立实现兼容 LocalSend 的局域网文件传输客户端。当前是阶段 1 协议 MVP 的可运行源码版本，并提供 Windows 上的 MyGo native 桌面首页 MVP；提供设备发现、文件接收和文件发送 CLI。LocalSend 名称仅用于说明兼容目标；本项目与 LocalSend 官方项目无隶属或背书关系。

## 项目阶段

当前阶段是**阶段 1：协议 MVP 的可运行源码版本**，并包含**阶段 2：MyGo native 桌面首页 MVP**；不是面向普通用户的发布版。

- 目标读者：需要阅读或修改源码的开发者，以及愿意从源码构建、自行评估使用风险的早期试用者。
- 不提供安装包、自动更新或发布支持承诺；桌面首页从源码构建。
- 命令行参数、内部结构、桌面配置和文档仍可能变化。
- 官方 LocalSend 1.18.2 的核心双向互通已实际验证；PIN、官方错误注入、Linux/macOS 实机、跨 VLAN/VPN 未覆盖。结果见[验证记录](docs/verification.md)和[决策 0004](docs/decisions/0004-s6-official-interop-scope.md)。

## 适用边界

- 同一可互通局域网内的文件传输；不提供互联网中继、跨 VLAN 保证或断点续传。
- 发现只使用 IPv4 组播；不执行 legacy 子网扫描，也不加入 IPv6 组播。
- CLI 接收默认关闭；CLI 支持默认拒绝、`-accept` 自动接受和 `-ask` 逐次确认。桌面首页默认每次询问并显示接收确认模态框；没有 PIN 或部分接受。
- 当前只在 Windows 11 x64 实机验证；Linux 和 macOS 只做过交叉编译。

## 当前状态

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 设备发现 | 已实现 | IPv4 组播、HTTP(S) `register` / `info`、自签名 TLS 身份、设备表去重 |
| 文件接收 | 已实现 | `prepare-upload` / `upload` / `cancel`；流式写入临时文件，校验后发布 |
| 文件发送 | 已实现 | alias、fingerprint 或显式 URL；HTTPS 固定证书指纹；顺序上传 |
| 设备生命周期 | 已实现 | 默认每 30 秒公告；`LastSeen` 超过 2 分钟后移除并发出 `removed` 事件 |
| 桌面 UI | MVP（源码） | MyGo native 首页：文件选择、设备列表、发送进度/取消、接收确认、基础设置、关闭到托盘和后台接收；Windows 实机验证，产品化未完成 |
| 官方客户端互通 | 核心已验证 | LocalSend CLI 1.18.2 双向收发、GUI 1.19.0 双向收发、1 KiB/100 MiB、拒绝和取消已实测；目标 1.18.2 GUI 未复测，PIN、错误注入和平台矩阵未覆盖 |

尚未实现：PIN 授权、部分接受、并行发送、断点续传、IPv6 组播、legacy 子网扫描、Stale 离线状态、网络变化后的自动恢复。桌面首页是 Windows 上的 MVP，安装包、跨平台实机和 PIN 仍未覆盖。完整官方矩阵的暂缓项见[决策 0004](docs/decisions/0004-s6-official-interop-scope.md)。

## 快速开始（从源码运行）

需要 Go 1.27.3（`go.mod` 的要求）。以下命令在仓库根目录执行；当前没有安装包。

### 桌面首页

开发时运行（保留控制台）：

```powershell
go run -tags mygo ./cmd/desktop
```

构建不带控制台的 Windows 可执行文件：

```powershell
go build -tags mygo -ldflags "-H=windowsgui" -o bin/localsend-go-desktop.exe ./cmd/desktop
```

`go run` 仍会显示控制台；只有带 `-H=windowsgui` 构建的 exe 从资源管理器启动时才没有命令行窗口。启动或运行时错误写入 `%AppData%\localsend-go\logs\desktop.log`。

关闭主窗口会隐藏到通知区域，进程和接收服务继续运行；托盘左键打开窗口，右键菜单提供“打开”和“退出”。隐藏时收到逐次授权请求会重新显示窗口。

默认接收目录为 `~/Downloads/localsend-go`，默认接收策略为每次询问；设置写入用户配置目录的 `localsend-go/desktop.json`，重启后生效。构建产物和本地 CLI 可执行文件放在被忽略的 `bin/` 中。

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
  -receive-dir "$env:USERPROFILE\Downloads\localsend" -ask
```

`-ask` 会显示发送方和文件列表，输入 `y` 接受、`n` 拒绝；必须同时提供 `-receive-dir`，且不能与 `-accept` 或 `-json` 同时使用。

```powershell
go run ./cmd/cli -receive-dir "$env:USERPROFILE\Downloads\localsend" -accept
```

`-accept` 自动接受；只给 `-receive-dir` 时默认拒绝；两者都不给时接收功能关闭。

### 发送文件

```powershell
go run ./cmd/cli send -to "Peer Alias" .\file.zip

go run ./cmd/cli send -to https://192.168.1.20:53317 `
  -fingerprint <64-hex-sha256> .\file.zip
```

`send` 支持 alias、fingerprint 和显式 URL；HTTPS URL 必须同时提供 `-fingerprint`。HTTP 目标会明确标记为无认证传输。默认无子命令仍是 discover。

## 安全边界

HTTPS 使用自签名证书。发现阶段接受当前有效、自签名的对端证书并记录其 SHA-256（TOFU）；发送端在文件传输连接中固定该指纹，不匹配就失败，不会降级为 TOFU 或明文 HTTP。程序没有全局关闭证书校验。HTTP 模式没有身份认证，Token 和 IP 绑定只能防止误用，不能防止局域网内的主动攻击。

接收端默认拒绝写入；`-ask` 和 `-accept` 都要求 `-receive-dir`，`-accept` 自动接受，`-ask` 逐次确认。信任流程和接收授权的取舍见[决策记录](docs/decisions/README.md)。

## 文档地图

| 我想…… | 看…… |
| --- | --- |
| 了解端点、字段、状态码和协议偏差 | [协议契约](docs/protocol.md) |
| 理解模块边界、依赖方向和启动/关停 | [架构说明](docs/architecture.md) |
| 看当前组件架构、接收时序和包依赖 | [架构图（HTML）](docs/architecture-current.html) · [接收时序](docs/sequence-receive-approval.html) · [包依赖](docs/dependency-graph.html) |
| 从零理解项目、按调用链走一遍 | [从零走一遍（HTML）](docs/from-zero.html) |
| 按知识分类补 Go、网络、TLS、并发和协议资料 | [学习资料地图](docs/learning-resources.md) |
| 修改设备发现 | [设备发现实现说明](docs/discovery.md) |
| 修改文件接收 | [文件接收实现说明](docs/transfer.md) |
| 修改文件发送 | [文件发送实现说明](docs/send.md) |
| 知道跑过什么、什么还没验证 | [验证记录](docs/verification.md) |
| 看后续阶段和桌面计划 | [路线图](docs/roadmap.md) |
| 看 MyGo 能力验证结果 | [MyGo spike](docs/mygo-spike.md) |
| 查看早期桌面首页视觉/设计参考 | [design/home.html](design/home.html) |
| 理解决策背景和取舍 | [决策记录](docs/decisions/README.md) |
| 了解协议适配、许可与主要风险 | [2026-11-11 前期检查](docs/archive/2026-11-11-initial-assessment.md) |
| 对照官方协议 | [LocalSend Protocol](https://github.com/localsend/protocol) |

## 后续阶段

阶段 2 的 MyGo native 桌面首页 MVP 已进入源码；阶段 3 产品化仍是规划，不是发布承诺。阶段 1 的核心交付已完成，但 PIN、官方错误注入和平台矩阵仍是明确缺口；见[路线图](docs/roadmap.md)。

## 开发与验证

```powershell
go test ./... -count=1
go vet ./...
go build ./...
```

提交变更前应说明实现覆盖了哪些行为、运行了哪些检查，以及仍未验证的官方互通场景。当前命令和结果的记录见[验证记录](docs/verification.md)；不要把计划中的功能描述为已经实现。

Windows GUI 构建由 CI 同时覆盖 Ubuntu 交叉编译和 `windows-latest`：链接 `-H=windowsgui` 后校验 PE subsystem 为 2（GUI），桌面配置测试也在 Windows runner 运行。CI 不能验证窗口层级、托盘或文件对话框，这些仍需 Windows 实机 smoke。

同机运行多个实例时，使用不同的 `-port` 和不同的 `-identity` 目录，并保持相同的 `-multicast` 组播地址和端口。
