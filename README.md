<p align="center">
  <img src="assets/logo.svg" width="88" height="88" alt="localsend-go logo">
</p>

# LocalSend Go

> 用 Go 实现的 LocalSend 兼容局域网文件传输客户端，带 Windows 原生桌面首页和 CLI。

[![CI](https://github.com/FeiNiaoBF/localsend-go/actions/workflows/ci.yml/badge.svg)](https://github.com/FeiNiaoBF/localsend-go/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/FeiNiaoBF/localsend-go)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/FeiNiaoBF/localsend-go)](go.mod)

LocalSend Go 是一个独立实现的 [LocalSend v2.2](https://github.com/localsend/protocol) 客户端：发现局域网设备，发送和接收文件。核心使用 Go，不嵌入官方 LocalSend 应用；同一套核心同时服务 Windows MyGo native 桌面首页（`cmd/desktop`）和 CLI（`cmd/cli`）。Windows 0.1.0 提供未签名的 Pre-release 安装包；CLI 仍只从源码运行。

[功能](#功能), [快速开始](#快速开始), [兼容性](#兼容性与状态), [安全](#安全边界), [文档](#文档), [开发](#开发)

## 为什么用它

- **独立 Go 实现**：不依赖 Flutter/Dart 运行时，也不封装官方应用。
- **一套核心，两种入口**：CLI 适合脚本和排障，桌面首页适合日常收发。
- **真实协议互通**：已与 LocalSend 1.18.2 CLI、1.19.0 GUI 完成核心双向收发。
- **明确的信任边界**：发现使用 TOFU，发送端固定证书指纹，接收默认不自动写入。

## 功能

- **设备发现**：IPv4 组播、HTTP(S) `register` / `info`、自签名 TLS 身份、按指纹去重。
- **文件发送**：alias、fingerprint 或显式 URL；HTTPS 固定证书指纹；顺序流式上传。
- **文件接收**：`prepare-upload` / `upload` / `cancel`；临时文件校验后发布，失败清理。
- **桌面首页**：文件选择、设备卡片、发送进度与取消、接收确认、基础设置、关闭到托盘和后台接收。
- **设备生命周期**：默认每 30 秒公告；`LastSeen` 超过 2 分钟后移除并发出 `removed` 事件。
- **安全默认值**：桌面默认逐次询问，CLI 默认拒绝；`-accept` 自动接受，`-ask` 终端确认。

## 快速开始

### 环境

- Go 1.27.3（版本由 `go.mod` 固定）。
- 桌面首页当前在 Windows 11 x64 实机验证；CLI 在 Windows 实测，Linux/macOS 仅交叉编译。
- Windows 0.1.0 安装包见 [GitHub Releases](https://github.com/FeiNiaoBF/localsend-go/releases/tag/v0.1.0)；以下源码命令仍可用于开发和排障。

### Windows 安装包

从 [v0.1.0 Pre-release](https://github.com/FeiNiaoBF/localsend-go/releases/tag/v0.1.0) 下载 `localsend-go-setup-0.1.0-amd64.exe` 和 `checksums.txt`。安装包未签名，Windows SmartScreen 可能提示；CLI 不随本 Release 分发。

### 桌面首页（源码）

```powershell
go run -tags mygo ./cmd/desktop
```

构建不带控制台的 Windows 可执行文件：

```powershell
go build -tags mygo -ldflags "-H=windowsgui" -o bin/localsend-go-desktop.exe ./cmd/desktop
```

关闭主窗口会隐藏到通知区域，进程和接收服务继续运行；托盘左键打开窗口，右键菜单提供“打开”和“退出”。默认接收目录为 `~/Downloads/localsend-go`，默认接收策略为每次询问；设置写入用户配置目录的 `localsend-go/desktop.json`，重启后生效。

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
| 桌面 | Windows 11 x64 MyGo native 首页 MVP；托盘和后台接收；0.1.0 Pre-release 安装包 |
| CLI | Windows 实测；Linux/macOS 仅交叉编译 |
| 未覆盖 | PIN、官方错误注入、部分接受、并行发送、断点续传、IPv6 组播、legacy 扫描、跨 VLAN/VPN |

阶段 1 协议核心已完成，阶段 2 桌面首页 MVP 部分完成，阶段 3 产品化仍在规划。完整结果和暂缓项见[验证记录](docs/verification.md)与[路线图](docs/roadmap.md)。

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
| 了解桌面实现与 MyGo 验证 | [MyGo spike](docs/mygo-spike.md), [设计参考](design/home.html) |
| 从调用链走一遍或补基础知识 | [从零走一遍](docs/from-zero.html), [学习资料](docs/learning-resources.md) |

## 开发

```powershell
gofmt -l .
go vet ./...
go test ./... -count=1
go build ./...

go build -tags mygo ./cmd/desktop
go test -tags mygo ./cmd/desktop -count=1
```

普通 `go test ./...` 不包含带 `mygo` build tag 的桌面包；改动 `cmd/desktop` 或 `internal/app` 时，额外运行后两条命令。开发约定见 [AGENTS.md](AGENTS.md)。

## 贡献

这是一个个人维护的项目。Issue 和 PR 欢迎，请附上复现步骤、操作系统和 Go 版本；不承诺固定响应时间或发布支持。问题入口：[GitHub Issues](https://github.com/FeiNiaoBF/localsend-go/issues)。

## 许可证

项目采用 [Apache-2.0](LICENSE)，版权信息见 [COPYRIGHT](COPYRIGHT)。LocalSend 名称仅用于说明兼容目标；本项目与 LocalSend 官方项目无隶属或背书关系。
