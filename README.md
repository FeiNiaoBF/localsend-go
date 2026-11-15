# LocalSend Go

用 Go 独立实现兼容 LocalSend 的局域网文件传输客户端，并在核心能力稳定后通过 MyGo 提供桌面体验。项目以协议兼容为目标，以可运行、可验证的小步交付推进；当前已实现设备发现与文件接收 CLI，尚未实现文件发送与桌面 UI。LocalSend 名称仅用于说明兼容目标；本项目为独立项目，与 LocalSend 官方项目无隶属或背书关系。

## 项目目标

- 与官方 LocalSend 客户端互相发现，并双向发送、接收文件。
- 将 Go 核心与桌面 UI 解耦；核心可独立运行和验证。
- 先交付纯 Go CLI，再评估并实现 MyGo 桌面体验。
- 严格处理接收授权、TLS 身份、路径、大小、取消和失败清理。

首个协议目标锁定官方协议文档修订版 v2.2。注意：v2.2 是文档修订号；协议文档的发现 JSON 示例仍使用 `"version": "2.0"`，而锁定的 LocalSend 1.18.x 客户端实际使用 `"2.2"`。本实现发送 `"2.2"`，解析时不限制具体版本字符串；真实互通仍须用指定版本官方客户端验证。单元测试或模拟对端不能单独证明互通。

## 当前状态

已实现第一轮设备发现（2026-11-11）：

- IPv4 UDP 组播公告与监听：`224.0.0.167:53317`。
- HTTP(S) `POST /api/localsend/v2/register` 双向注册，以及只读的 `GET /api/localsend/v2/info`。
- v2.2 wire JSON 严格解析与字段校验；按指纹去重并合并多网卡地址。
- 自签名 TLS 身份生成/持久化；HTTPS 注册使用对端证书 SHA-256 作为指纹。
- 可运行的发现 CLI，输出名称、地址、协议、版本、类型、模型和指纹。

第二轮实现了文件接收（2026-11-15）：

- `POST /api/localsend/v2/prepare-upload` 协商会话与文件 Token。
- `POST /api/localsend/v2/upload` 流式接收文件，校验大小与可选 SHA-256 后原子发布。
- `POST /api/localsend/v2/cancel` 取消会话并清理未完成文件。
- CLI 通过 `-receive-dir` 和 `-accept` 显式开启接收；默认拒绝。

尚未实现：文件发送、PIN 授权、发送端的 TLS 指纹固定、IPv6 组播、legacy 子网扫描、设备过期、MyGo 桌面 UI。发现流程见 [设备发现实现说明](docs/discovery.md)，接收流程、限制和错误码见 [文件接收实现说明](docs/transfer.md)。

发现成功不等于发送可用：它只证明组播和注册请求在该网络路径上可达；接收路径由单独的测试覆盖。

## 快速开始：设备发现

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
- `-json`：每个设备事件输出一行 JSON。
- `-debug`：输出组播加入、公告接收和注册结果等诊断日志。
- `-announce-interval 30s`：周期性重发公告；默认只在启动时发送。
- `-multicast`：组播组和端口，默认 `224.0.0.167:53317`。

本实现只启用 IPv4 组播，不执行 legacy 子网扫描。VLAN、AP isolation、VPN、防火墙或虚拟网卡都可能让组播失效；TTL 固定为 1。

接收文件需要同时指定目录和显式接受开关：

```powershell
go run ./cmd/cli -alias "Go Device" `
  -receive-dir "$env:USERPROFILE\Downloads\localsend" -accept
```

只给 `-receive-dir` 而不给 `-accept` 时，`prepare-upload` 返回 403；两者都不给时接收功能关闭。

## 开发路线

| 阶段 | 工作范围 | 阶段交付 |
| --- | --- | --- |
| 0. 协议与环境验证 | 固定 v2.2 依据和官方测试版本；准备隔离测试环境；验证 MyGo 在目标系统上的窗口、事件和文件选择能力 | 协议说明与技术验证结果 |
| 1. 纯 Go 协议 MVP | 发现设备、HTTPS/TLS、上传协商、授权、流式传输、取消和失败清理 | 可与官方客户端互传文件的 CLI |
| 2. 桌面 MVP | 设备列表、文件选择、接收确认、进度、取消和错误提示 | 可日常试用的 MyGo 原型 |
| 3. 产品化 | 多文件与并发控制、托盘和后台生命周期、网络恢复、安装包和跨平台回归 | Windows / Linux 测试版本 |

## 第一轮：设备发现

本轮已实现并通过 Go 对 Go 的真实网络验证，范围包括：

- UDP 组播监听与公告发送：`224.0.0.167:53317`，TTL 1，多网卡逐个加入并发送。
- HTTP(S) `POST /api/localsend/v2/register` 的客户端与服务端，以及 `GET /api/localsend/v2/info`。
- 公告中 `announce: true`；HTTP 注册失败时发送 `announce: false` 的 UDP 回退消息。
- JSON 严格解析、边界校验、按 fingerprint 去重、多地址合并、设备表上限。
- HTTPS 自签名身份、客户端证书、注册阶段的对端证书指纹读取。
- CLI 输出设备名称、IP、端口、协议、版本、类型、模型和指纹。

发现成功不保证上传或文件传输可用；它只证明该网络路径上的组播和注册请求可达。多网卡、VPN、防火墙、跨 VLAN、IPv6、legacy 子网扫描、设备过期和网络切换后的自动恢复仍未实现或未验证。完整说明见 [docs/discovery.md](docs/discovery.md)。

本轮已执行的检查：

```text
go test ./... -count=1   # 86 passed
go vet ./...             # clean
```

验证环境为 Windows 11 x64、Go 1.27.3；包括同一主机两个实例分别通过 HTTP 和 HTTPS 互相发现的集成测试，以及两个 CLI 进程的冒烟测试。**尚未运行 LocalSend 1.18.2 官方客户端，也未在 Linux 实机验证。**

## 第二轮：文件接收

本轮实现的是 LocalSend v2.2 上传 API 的接收端，发送端仍待实现：

- `prepare-upload` 接受或拒绝会话，返回 `sessionId` 和每个文件的随机 Token。
- `upload` 按文件流式写入接收目录的临时文件；校验声明大小和可选 SHA-256 后，才 rename 为最终文件。
- `cancel` 取消会话；失败、取消、过期和进程退出都会删除未完成的临时文件。
- 会话绑定发送方 IP；HTTPS 下使用客户端证书指纹，HTTP 下使用自报指纹。
- 单会话最多 4096 个文件、总量 1 TiB 的 sanity 上限；最多 64 个会话、8 个并发上传；空闲会话 10 分钟过期，上传空闲 30 秒断开。
- 文件名必须是 base name，拒绝路径分隔符和控制字符；目标文件已存在时追加 ` (n)`，不覆盖。

这只是 Go 对 Go 的验证；官方 LocalSend 1.18.2 互通仍未运行。PIN 授权、部分接受、断点续传和接收进度事件不在本轮范围。完整说明见 [docs/transfer.md](docs/transfer.md)。

## 文件传输与安全要求

接收端已覆盖 `prepare-upload` 协商、`upload` 流式传输和 `cancel`；发送端仍待实现。两端都应满足：

- 用 `io.Reader` / `io.Copy` 流式处理文件，并以 `context.Context` 支持取消和超时。
- 使用不可预测的会话标识与文件 Token，并检查授权、有效期及请求对应关系。
- 正确验证 TLS 对端身份。不得通过全局关闭证书校验来绕过自签名证书问题；信任流程需明确且可审查。
- 限制文件名、目标路径、文件大小和请求体；避免路径穿越及资源耗尽。
- 先写临时文件，验证接收大小及协议要求的校验值后再发布；失败或取消时清理未完成产物。
- 明确传输状态转换。`Failed`、`Cancelled` 和拒绝授权应是终态；状态由核心传输管理，UI 通过命令和事件交互。

## 验收标准

协议 MVP 的真实互通验收包括：

- Go → 官方客户端发送成功，官方客户端 → Go 接收成功。
- 空文件和大文件能按预期传输。
- 拒绝接收、取消、错误 Token、错误校验值都能得到预期结果。
- 接收失败不会留下看似完整的目标文件。
- 记录测试所用操作系统、官方客户端版本、网络环境和结果。

单元测试负责验证协议解析、状态转换和错误处理等确定性逻辑；真实互通测试必须实际运行官方客户端，不得仅凭 Mock 或单元测试宣称兼容。

## 技术方向

- 核心：Go，独立于 MyGo，可通过 CLI 运行与诊断。
- 桌面：计划优先验证 MyGo Native UI；若列表、拖放或平台集成不满足需求，再评估 MyGo WebView。
- 依赖与目录：按已实现的边界逐步拆分，不预先引入微服务、复杂依赖注入或事件总线。

目录按已交付功能逐步引入；当前与计划中的结构：

```text
cmd/
  cli/                  已实现：发现 CLI
  desktop/              计划
internal/
  protocol/v2/          已实现：v2.2 wire 类型与校验
  security/             已实现：身份、指纹、TLS 策略
  discovery/            已实现：组播、注册、设备表
  httpserver/           已实现：监听、TLS、限流、HTTP 生命周期
  app/                  已实现：组合根、启动与关停
  transport/            计划
  transfer/             已实现：接收（prepare-upload / upload / cancel）
  platform/             计划
ui/mygo/                计划
tests/
  fixtures/             计划
  interoperability/     计划
docs/
  discovery.md          已实现：发现流程与信任边界
  transfer.md           已实现：接收流程、限制与错误码
  protocol.md           计划
  architecture.md       计划
  decisions/            计划
```

依赖方向：`MyGo UI → App Service → Discovery / Transfer → Protocol / Transport`。`protocol/v2` 仅处理协议数据格式和约束，不依赖窗口、文件选择器或 UI 状态。

## 开发与贡献

当前可执行的命令（Windows 已验证；Linux 未实机验证）：

```powershell
go test ./...
go vet ./...
go build ./...
go run ./cmd/cli -alias "Go Device"
```

同机运行多个实例时，使用不同的 `-port` 和不同的 `-identity` 目录，并保持相同的 `-multicast` 组播地址/端口。

提交变更前，应说明实现覆盖了哪些行为、运行了哪些检查，以及仍未验证的官方互通场景。不要把计划中的功能描述为已经实现。单元测试和 Go 对 Go 集成测试不能替代与官方 LocalSend 客户端的真实互通验证。

## 参考

- [设备发现实现说明](docs/discovery.md)：组播流程、注册交互、HTTPS 信任边界、限制与本轮验证结果。
- [项目前期检查说明](docs/项目前期检查说明.md)：LocalSend v2.2 的适配度、主要风险和许可证核查。
- [LocalSend 协议仓库](https://github.com/localsend/protocol)：核对 v2.2 协议定义、官方客户端行为和版本。
- [MyGo 官网](https://mygo.egoist.dev/)：评估桌面 UI 与平台能力。

本文中的端点、端口和 MyGo 能力属于项目当前采用的设计依据/验证方向。实际开发时应记录查阅日期与客户端版本；若官方资料与此处不一致，以明确锁定的目标版本及实测结果修订本文档。
