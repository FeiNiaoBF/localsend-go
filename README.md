<p align="center">
  <img src="assets/logo.svg" width="88" height="88" alt="localsend-go logo">
</p>

# LocalSend Go

在同一局域网内发现设备、发送和接收文件。Windows 原生桌面端和命令行工具共用一套 Go 核心，实现了 [LocalSend v2.2](https://github.com/localsend/protocol) 的设备发现和文件上传接口。

[![CI](https://github.com/FeiNiaoBF/localsend-go/actions/workflows/ci.yml/badge.svg)](https://github.com/FeiNiaoBF/localsend-go/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/FeiNiaoBF/localsend-go)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/FeiNiaoBF/localsend-go)](go.mod)

**Windows 安装包为 [0.2.0 预发布版](#windows-安装包)。** 本仓库的 [0.3.0 源码](#桌面端源码) 增加了浅色主题、文件拖放和接收目录选择。0.3.0 尚未发布，CLI 也需从源码运行。

[功能](#功能), [快速开始](#快速开始), [兼容性](#兼容性与状态), [安全](#安全边界), [文档](#文档), [开发](#开发)

## 功能

- **桌面端**跟随 Windows 浅色、深色和系统强调色。可以一次选择多个文件，查看发送进度和速率，也可取消传输。关闭窗口后可在托盘后台接收。
- **CLI** 支持按设备别名、指纹或 URL 发送，适合脚本和排障。可在终端逐次确认接收。
- **设备发现**使用 IPv4 组播和 HTTP(S) 注册，按指纹去重。桌面端和 CLI 发现模式默认每 30 秒公告一次，超过 2 分钟未更新的设备会被清理。
- **文件传输**按顺序流式上传，HTTPS 发送时固定证书指纹。接收端先写临时文件，校验通过后才保存，失败时清理临时文件。

## 快速开始

### Windows 安装包

从 [v0.2.0 Pre-release](https://github.com/FeiNiaoBF/localsend-go/releases/tag/v0.2.0) 下载 `localsend-go-setup-0.2.0-amd64.exe` 和 `SHA256SUMS`。安装包未签名，Windows SmartScreen 可能显示提示。安装包不含 CLI。

### 桌面端源码

在 Windows 上安装 [go.mod](go.mod) 指定的 Go 1.27.3。若安装版已在运行，建议先从托盘退出，避免两个实例共用同一设备身份。进入仓库根目录，在 PowerShell 运行以下命令。

```powershell
go run -tags mygo ./cmd/desktop
```

直接运行时，“设置”中的“关于”显示 `dev`。要生成不带控制台的 Windows 程序，并在“关于”中显示版本号，可执行以下命令。

```powershell
go build -tags mygo -ldflags "-H=windowsgui -X main.version=v0.3.0" -o bin/localsend-go-desktop-0.3.0.exe ./cmd/desktop
```

#### 用 0.3.0 源码收发文件

1. 两台设备接入同一局域网，打开各自的客户端。左侧“附近设备”列出可用设备。搜索 8 秒仍为空时，点“刷新”重新公告。
2. 将文件拖到右侧“发送文件”区域，或点“选择文件”。重复路径会合并，文件夹会跳过。检查文件数量和总大小。
3. 选中设备，核对名称和地址，再点“发送给 …”。选择设备或拖入文件都不会立即发送。传输过程中可以在设备卡片上取消。
4. 接收端默认每次询问。核对发送方、文件列表和保存目录，再选“接收”或“拒绝”。默认目录为 `%USERPROFILE%\Downloads\localsend-go`。

在“设置”里可更改设备别名、点“浏览”选择接收目录，或调整接收批准策略。手填相对目录时，应用会按当前工作目录解析并保存完整路径。

**保存后需重启应用。** 从托盘右键菜单选择“退出”，再重新打开应用。只关闭窗口时，应用仍在托盘中按原配置运行。左键点击托盘图标可恢复窗口。

Windows 配置文件位于 `%APPDATA%\localsend-go\desktop.json`。启动失败时，查看 `%APPDATA%\localsend-go\logs\desktop.log`。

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

同机多实例必须指定不同的 `-identity` 目录，否则它们共享 fingerprint，会互相视为自身消息。

### 接收文件

```powershell
go run ./cmd/cli -receive-dir "$env:USERPROFILE\Downloads\localsend" -ask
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

`send` 支持 alias、fingerprint 和显式 URL；HTTPS URL 必须同时提供 `-fingerprint`。HTTP 目标会明确标记为无认证传输。完整参数见 `go run ./cmd/cli -h` 和 `go run ./cmd/cli send -h`。

## 兼容性与状态

| 项目 | 状态 |
| --- | --- |
| 协议 | LocalSend v2.2，wire `version` 为 `"2.2"` |
| 官方客户端 | CLI 1.18.2 双向收发；GUI 1.19.0 双向收发；目标 1.18.2 GUI 未复测 |
| 桌面 | Windows 11 x64，MyGo 原生界面。0.2.0 提供预发布安装包，0.3.0 源码改动已做离屏测试 |
| CLI | Windows 实测；Linux/macOS 仅交叉编译 |
| 未覆盖 | PIN、官方错误注入、部分接受、并行发送、断点续传、IPv6 组播、legacy 扫描、跨 VLAN/VPN |

官方客户端的互通结果来自以往实机测试。各版本的验证范围见[验证记录](docs/verification.md)，后续计划见[路线图](docs/roadmap.md)。

## 安全边界

HTTPS 使用自签名证书。发现阶段接受当前有效、自签名的对端证书并记录其 SHA-256（TOFU）；发送端在文件传输连接中固定该指纹，不匹配就失败，不会降级为 TOFU 或明文 HTTP。程序没有全局关闭证书校验。

HTTP 模式没有身份认证，Token 和 IP 绑定只能防止误用，不能防止局域网内的主动攻击。接收端不会默认自动写入：桌面逐次询问，CLI 默认拒绝；没有 PIN。信任流程和接收授权的取舍见[决策记录](docs/decisions/README.md)。

## 文档

| 我想…… | 看…… |
| --- | --- |
| 了解端点、字段、状态码和协议偏差 | [协议契约](docs/protocol.md) |
| 理解模块边界、依赖方向和启动/关停 | [架构说明](docs/architecture.md) |
| 修改发现、接收或发送 | [发现](docs/discovery.md), [接收](docs/transfer.md), [发送](docs/send.md) |
| 知道跑过什么、什么还没验证 | [验证记录](docs/verification.md) |
| 查看版本和已知限制 | [更新日志](CHANGELOG.md) |
| 提交一个问题或想法，或者看 issue 怎么修怎么发版 | [研发流程](docs/workflow.md), [标签约定](.github/labels.md) |
| 知道最近的改动踩过什么坑 | [教训记录](LESSONS.md) |
| 了解早期协议适配评估 | [2026-11-11 前期检查](docs/archive/2026-11-11-initial-assessment.md) |
| 看后续阶段和桌面计划 | [路线图](docs/roadmap.md) |
| 理解决策背景和取舍 | [决策记录](docs/decisions/README.md) |
| 了解桌面实现与 MyGo 验证 | [MyGo 原型](docs/mygo-spike.md)、[初版设计](design/home.html)、[双栏设计](design/home-v2.html) |
| 从调用链走一遍或补基础知识 | [从零走一遍](docs/from-zero.html), [学习资料](docs/learning-resources.md) |

## 开发

```powershell
gofmt -l .
go vet ./...
go test ./... -count=1
go build ./...

go vet -tags mygo ./cmd/desktop
go build -tags mygo ./cmd/desktop
go test -tags mygo ./cmd/desktop -count=1
```

普通 `go test ./...` 不包含 `cmd/desktop`。最后三条命令用 `mygo` 构建标签单独检查桌面包。完整集成测试需要本机允许 IPv4 组播。开发约定见 [AGENTS.md](AGENTS.md)。

## 贡献

这是一个个人维护的项目。Issue 和 PR 欢迎，请附上复现步骤、操作系统和 Go 版本；不承诺固定响应时间或发布支持。问题入口：[GitHub Issues](https://github.com/FeiNiaoBF/localsend-go/issues)。

## 许可证

项目采用 [Apache-2.0](LICENSE)，版权信息见 [COPYRIGHT](COPYRIGHT)。LocalSend 名称仅用于说明兼容目标；本项目与 LocalSend 官方项目无隶属或背书关系。
