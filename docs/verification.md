# 验证记录

## 1. 0.3.0 源码检查

2026-12-23 在 Windows x64 上使用 Go 1.27.3、MyGo v0.11.0 检查；2027-01-01 发布 0.3.0 预发布版前复跑了格式、静态分析和测试。当前可下载的 Windows 安装包为 0.3.0 预发布版。

| 检查 | 命令或方法 | 结果 |
| --- | --- | --- |
| 格式和静态检查 | `gofmt -l .`、`go vet ./...`、`go vet -tags mygo ./cmd/desktop` | 通过 |
| 核心、CLI 和仓库约束 | `go test ./... -count=1` | 通过。沙箱内组播发现超时，允许本机组播后在沙箱外重跑全套通过 |
| 桌面端 | `go test -tags mygo ./cmd/desktop -count=1` | 通过。覆盖主题切换、键盘选择设备、拖放去重、离线提示、接收请求与设置草稿、别名校验和相对目录 |
| 本机构建 | `go build ./...`、`go build -tags mygo -o NUL ./cmd/desktop` | 通过。使用 `-o NUL` 保留已有的本地可执行文件 |
| 版本注入 | `go build -tags mygo -ldflags "-X main.version=v0.1.0" -o NUL ./cmd/desktop` | 通过。`TestDesktopVersion` 另行校验开发版、打包版本和显式注入值的优先级 |
| Windows 图形程序 | `go build -tags mygo -ldflags "-H=windowsgui -X main.version=v0.3.0" -o bin/localsend-go-desktop-0.3.0.exe ./cmd/desktop` | 通过。PE 子系统为 2，`go version -m` 显示版本注入参数 |
| 交叉编译 | `CGO_ENABLED=0`，分别设置 `GOOS/GOARCH` 为 `linux/amd64`、`darwin/arm64` 后运行 `go build ./...`。Linux 另运行 `go build -tags mygo -o NUL ./cmd/desktop` | 均通过，仅编译 |
| 离屏检查 | MyGo `ui.NewTesterWith`，模拟设备和文件，窗口 1020 × 640 | 查看了浅色、深色、空列表、发送进度、设置和接收确认。文字缩放 150% 时，长名称和路径仍给操作按钮留出空间 |
| 竞态检测 | `go test -race ./...`、`go test -race -tags mygo ./cmd/desktop` | 未执行完。本机默认关闭 cgo，启用后缺少 `gcc` |

### 本版待实机验证

- 在 Windows 设置中切换浅色、深色、强调色和透明效果，检查运行中的窗口与 Mica 背景。
- 从资源管理器拖入多个文件和目录，核对去重、跳过提示和总大小。用原生目录选择器更改保存位置，从托盘退出后重启，核对实际落盘目录。
- 与官方客户端双向收发，检查接收、拒绝、取消和隐藏到托盘后的接收。处理请求后确认仍能继续编辑之前的设置草稿。

### 历史结果的适用范围

第 2 至 22 节保留历次验证记录。第 4 节记录 Go CLI 与官方客户端的互通。第 19 节记录桌面端与官方 CLI 1.18.2、GUI 1.19.0 的双向收发。第 21、22 节仅覆盖 0.1.0 安装包。本轮未复测官方客户端互通、安装和卸载。

## 2. 历史检查命令

| 日期 | 检查 | 命令 | 结果 |
| --- | --- | --- | --- |
| 2026-11-29 | 单元与集成测试 | `go test ./... -count=1` | 通过 |
| 2026-11-29 | 桌面端格式检查 | `gofmt -l ./cmd/desktop` | 无输出 |
| 2026-11-29 | MyGo 桌面首页构建 | `go build -tags mygo ./cmd/desktop` | 通过 |
| 2026-11-29 | MyGo 文件选择与接收确认 | 运行 `cmd/desktop`，由 `bin/localsend-go.exe send` 发起 offer，点击 `接收` | 选择返回 `sample.txt`；sender `uploaded=1 failed=0`；接收文件写入默认下载目录 |
| 2026-11-29 | MyGo 设备卡片发送与取消 | `cmd/desktop` 从设备卡片向本机 HTTP receiver 发送文件；接收模态框点击 `拒绝`；大文件传输中点击 `取消` | 18 B 文件接收成功；Reject 返回 HTTP 403 且无文件；进度显示百分比和速率；取消后无最终文件 |
| 2026-11-29 | 桌面设置持久化 | 打开设置并点击 `保存` | 用户配置目录写入 `desktop.json`，包含别名、接收目录和 `ask` 策略 |
| 2026-11-29 | 桌面配置测试 | `go test -tags mygo ./cmd/desktop -count=1` | 通过 |
| 2026-11-29 | 静态检查 | `go vet ./...` | 无输出，退出码 0 |
| 2026-11-29 | 本机构建 | `go build ./...` | 通过 |
| 2026-11-29 | Linux 交叉编译 | `GOOS=linux go build ./...` | 通过 |
| 2026-11-29 | macOS 交叉编译 | `GOOS=darwin go build ./...` | 通过 |
| 2026-12-02 | MyGo 升级后测试 | `go test ./... -count=1`、`go test -tags mygo ./cmd/desktop -count=1` | 通过；通过 |
| 2026-12-02 | MyGo 升级后构建 | `go build ./...`、`go build -tags mygo ./cmd/desktop` | 通过 |
| 2026-12-02 | MyGo 升级后交叉编译 | `GOOS=linux GOARCH=amd64`、`GOOS=darwin GOARCH=arm64` 的 `go build ./...` | 通过 |
| 2026-12-02 | 测试重构后核心检查 | `gofmt -l .`、`go vet ./...`、`go test ./... -count=1`、`go test -short ./... -count=1`、`go build ./...` | gofmt/vet 无输出；通过（`-short` 跳过 multicast 集成）；构建通过 |
| 2026-12-02 | 测试重构后桌面检查 | `go test -tags mygo ./cmd/desktop -count=1`、`go build -tags mygo ./cmd/desktop` | 通过；构建通过 |
| 2026-12-02 | MyGo 升级后桌面 smoke | 运行 `bin/localsend-go-desktop.exe`，打开设置和文件选择器 | 窗口与首页正常；设置、文件选择器可用；未测收发 |

本节是历史记录；可复现的自动化检查以 `.github/workflows/ci.yml` 的输出为准，此处不记录测试数量。

## 3. 历史验证范围

| 领域 | 已覆盖 | 未覆盖 |
| --- | --- | --- |
| 发现 | HTTP、HTTPS 和混合协议的组播公告、注册、去重、地址合并；连接数限制；指纹与证书校验；UDP 回退；官方 CLI 双向发现；公告心跳、LastSeen 过期和 Removed 事件 | Linux 实机、跨 VLAN/VPN、防火墙、网络切换、IPv6、legacy 扫描、Stale 状态 |
| 接收 | 会话协商、拒绝、空文件、2 MiB 流式文件、SHA-256 不符、大小不符、错误 Token、错误 IP、重复上传、取消、过期、路径穿越、同名文件后缀、临时文件清理；接收事件顺序、终态、快照一致性和通道关闭；官方 GUI 1 KiB、官方 CLI 空文件和 100 MiB 文件接收、官方拒绝、官方取消、官方 CLI → Go HTTP；MyGo native UI 单次 Accept 和 Reject 接收 | PIN（未实现）、部分接受、断点续传、并发多文件压力、官方错误矩阵、正式 UI 消费 |
| 发送 | 固定 TLS 指纹、HTTP 发送、多文件、空文件、2 MiB 文件、`Content-Length`、进度/完成事件、`prepare-upload` 的 200/204/401/403/409/429/500、上传取消、422 后取消、部分 Token 拒绝、预检回退、错误指纹在 prepare 前失败、Go 对 Go HTTPS 上传；官方 CLI 显式 URL 与 alias 小文件发送；桌面首页从设备卡片发起 HTTP 发送并显示进度/速率/取消 | PIN、并行上传、断点续传、总上传超时、挂死连接、大文件官方矩阵、桌面端完整错误矩阵 |
| 安全 | 自签名校验、指纹匹配与不匹配、过期证书、CA 签发证书拒绝、真实 mTLS 握手客户端证书出示 | 真实中间人、证书轮换流程、UI 信任确认 |
| CLI | 2026-11-21 官方 GUI 发送 1 KiB、官方 CLI 发送空文件/100 MiB/拒绝/取消/HTTP 混合协议均通过；2026-11-19 默认 discover、`send` 显式 HTTPS URL 和 alias 对官方 CLI 小文件发送通过 | Linux 终端、PIN、官方错误矩阵 |
| 桌面 | Windows MyGo native 首页：文件选择、设备卡片发送、进度/速率、取消、接收 Accept/Reject、设置持久化、关闭到托盘和后台接收；官方 CLI 1.18.2 与 GUI 1.19.0 双向收发、1 KiB/100 MiB、拒绝、取消和隐藏接收；0.1.0 Pre-release 安装、官方 CLI 收发和卸载验收 | 目标 1.18.2 GUI、跨平台实机、代码签名、自动更新、干净用户/虚拟机安装、正式产品化 |

## 4. 官方互通 S6 结果与结项

**环境：** Windows 11 x64；LocalSend 1.18.2+64 GUI 与 `LocalSend-CLI-1.18.2-windows-x86-64.exe` 均已安装，CLI SHA-256 与 release 资产一致；官方 GUI/CLI 与 Go CLI 同机测试，官方 GUI TLS 端口 53317，官方 CLI 使用 53318；Go 在 HTTPS 场景使用 `-port 0`（基线实际 59457，拒绝 55228，取消 55561），HTTP 混合场景实际 56410；组播 `224.0.0.167:53317`。Windows Firewall 最初对 `localsend-go.exe` 建立 TCP/UDP 入站 Block 规则；在 Windows Security 允许 Private/Public 入站后，官方客户端可发现并发送。

| 场景 | 结果 | 证据 |
| --- | --- | --- |
| Go 发现官方 | 通过 | Go 日志显示官方 alias、HTTPS、`confirmed=true`、fingerprint 经 TLS 计算 |
| 官方发现 Go | 通过 | 官方 CLI `D` 列出 GoReceiver；官方 GUI 发现并选择 GoReceiver；Go 收到官方 register |
| Go → 官方，显式 HTTPS URL + fingerprint | 通过 | 22 B 文本文件发送成功，官方 CLI 显示 `Received 1 file`，目标目录内容一致 |
| Go → 官方，alias | 通过 | 18 B 文本文件发送成功，官方 CLI 显示 `Received 1 file` |
| 官方 GUI → Go 文件发送 | 通过 | 1 KiB `official-to-go.txt`，官方显示 `Done`；Go 日志 `Transfer accepted`、`File received`；源/目标 SHA-256 均为 `6ab72eeb...536bed`；接收目录无 `.tmp`/`.part` 残留 |
| 官方 CLI → Go 空文件 | 通过 | 0 B `official-to-go-empty.bin`；官方 CLI 显示 `Sent 1 file (0 B)`；Go 日志 `File received bytes=0`；SHA-256 均为 `e3b0c442...b855` |
| 官方 CLI → Go 100 MiB | 通过 | 104857600 B `official-to-go-100m.bin`；官方 CLI 显示 `Sent 1 file (104.9 MB)`；Go 日志 `File received bytes=104857600`；SHA-256 均为 `20492a4d...9e0e`；无 `.tmp`/`.part` 残留 |
| 官方 CLI → Go 拒绝接收 | 通过 | GoReceiver 未加 `-accept`；官方 CLI 显示 `S GoReceiver: Declined`；Go 日志无 `Transfer accepted`；reject 目录无文件 |
| 官方 CLI → Go 取消 | 通过 | 2 GiB 传输中取消；官方 CLI 显示 `S GoReceiver: Cancelled (0 file(s) sent)`；Go 日志 `Transfer session cancelled`；无目标文件、无 `.tmp`/`.part` 残留 |
| PIN | 不支持 | Go 接收端没有 PIN 实现；没有把官方 PIN 场景记为通过 |
| 官方 CLI → Go HTTP 混合协议 | 通过（无身份） | Go 以 `-https=false` 启动，官方 CLI 显示 `Sent 1 file (1.0 KB)`；Go 日志 `File received bytes=1024`；SHA-256 一致。此路径是显式未认证 HTTP，不是 TLS 身份验证 |
| 错误 Token/错误 SHA-256 官方矩阵 | 未执行 | 由 Go 单元/集成测试覆盖；官方客户端不会自然发出错误 Token/校验值 |

过程记录：官方 CLI 的 `-f` 模式会先打开设备列表，列表中按 `Enter` 选择设备，数字键在列表打开时无效；早期发送 `D` 会关闭列表并退出，因此未产生 prepare。改用 `Enter` 后空文件和 100 MiB 均通过。官方 GUI 小文件基线独立通过，官方 CLI 矩阵不作为 GUI 结论。拒绝测试使用未加 `-accept` 的 GoReceiver，官方 CLI 显示 `Declined`；取消测试在 2 GiB 传输约 0.5 s 后发送 Ctrl+C，Go 日志记录 session cancelled，接收目录无残留。Go 的 `DiscoveryClientTLSConfig` / `PinnedClientTLSConfig` 原先只依赖 `Certificates`，官方服务端返回 `tls: certificate required`；显式设置 `GetClientCertificate` 后 `/info` 恢复 200，Go→官方发送通过。修复后补充了真实 mTLS 握手测试，重跑 `go test ./... -count=1` 通过。同一主机上 Windows Firewall 最初拦截 `localsend-go.exe` 的 TCP/UDP 入站；允许 Private/Public 后小文件接收通过。

### S6 结项与暂缓项

S6 按阶段 1 核心范围结项，依据见[决策 0004](decisions/0004-s6-official-interop-scope.md)：

- 已完成：双向发现、双向文件传输、空文件、100 MiB、拒绝、取消、HTTP 混合协议。
- 移到 S8：PIN；当前 Go 不支持，官方 PIN 场景不能计为通过。
- 移到 S9：官方错误 Token/SHA-256 注入；Go 单元/集成测试已覆盖错误路径。
- 移到 S10：Linux/macOS 实机、跨 VLAN/VPN、完整防火墙矩阵。
- HTTP 混合协议已通过但无身份验证；不要把该结果外推为 HTTPS 身份保证。

单元测试和 Go 对 Go 集成测试不能替代官方互通证据。

## 5. S7 设备生命周期观察

**观察日期：** 2026-11-21（约 10 分 18 秒）

**观察端：** Go 观察实例，`-announce-interval 5s`，独立 identity；同一主机运行 LocalSend 1.18.2 GUI。

- 13:03:49 启动观察端；官方 GUI `Clever Blackberry` 对启动公告 burst 在约 0.1 s / 0.5 s / 2 s 返回 `POST /register`，随后在每个 5 秒公告后继续 register。
- 在 13:03:49–13:14:07 的观察窗口中记录到 130 次官方 GUI register；没有收到官方 GUI 的组播公告。期间另有 8 条组播来自临时启动的 GoDefaultObserver，不属于官方客户端。
- 官方主要通过响应 Go 公告来刷新可达性，而不是自己周期性公告。
- 因此只按 `LastSeen` 删除而不发心跳会误删在线设备；实现改为默认每 30 秒公告，并使用 `DeviceTTL=2m`。
- 独立的默认 30 秒观察端在启动 burst 后约 33 秒收到官方 register，确认 30 秒心跳也能触发刷新。
- 新增测试：`TestStoreTouchRefreshesKnownDevice`、`TestStoreRemoveExpired`、`TestExpireDevicesRemovesAndEmits`、`TestResolveTargetDropsRemovedDevice`、CLI JSON `removed` 输出测试。

决策与替代方案见[决策 0005](decisions/0005-device-liveness.md)。

## 6. S11 接收事件与快照

接收路径新增了 UI 需要的最小观察面：

- `accepted`、`file-started`、`file-progress`、`file-done`、`failed`、`session-done`、`cancelled` 事件。
- 进度按 250ms 或 1 MiB 节流；事件通道容量 64，满时非阻塞丢弃。
- `Sessions()` 返回活动及最近完成、尚未过期的会话；取消会话不会出现在快照中，已完成会话保留到 TTL。
- app 暴露 `ReceiveEvents()` 和 `Sessions()`；接收未启用时事件通道是已关闭 channel、快照为空切片。
- 取消与完成按会话状态锁和会话级事件锁序列化：取消先赢时不发布、不发该会话后续事件；所有文件已终态后完成优先，迟到的取消不产生 `cancelled`。
- CLI 参数、日志和 `-accept` 行为保持不变。

新增测试覆盖事件顺序、文件失败、取消、过期、服务关闭、通道满时快照恢复、取消/完成并发线性化、accepted 在取消后不再发送、取消后的文件事件抑制、多文件取消事件顺序、Removed 事件在目标解析中的处理，以及 app 级真实 HTTP 接收事件。事件转换和发送按 session 级 `eventMu` 序列化。当时 `go test ./... -count=1`、`go vet ./...` 和格式检查通过。

## 7. S12 接收逐次授权核心

- 新增 `ApprovalDeny`、`ApprovalAuto`、`ApprovalAsk`；旧 `Accept` 仍映射 auto/deny。
- ask 模式的 `prepare-upload` 创建 `offered` 会话，事件和快照可观察；接受前不生成 Token、不写文件、不产生临时文件。
- `AcceptSession` 接受后返回 Token；`RejectSession` 拒绝；拒绝、超时、发送方断开和服务关闭都返回 403。
- `OfferTimeout` 默认 30 秒，测试使用短超时；发送端 `sendPrepareTimeout` 为 40 秒，transport `ResponseHeaderTimeout` 为 45 秒。
- transfer 测试覆盖接受、拒绝、超时、发送方断开、服务关闭、重复命令、接受前无 Token/无临时文件，以及 prepare 响应头超时覆盖关系。

当时 `go test ./... -count=1` 通过。官方客户端手工接受/拒绝尚未覆盖；MyGo UI 见 S15。

## 8. S13 app 接收命令

- app 配置新增 `ReceiveApproval`（deny/auto/ask）和 `OfferTimeout`；空的 `ReceiveApproval` 从旧 `AcceptTransfers` 映射为 auto/deny，保持 CLI 行为。
- app 暴露 `AcceptTransfer`、`RejectTransfer`、`CancelReceive`；接收未启用时返回 `ErrReceiveDisabled`。
- `AcceptTransfer`/`RejectTransfer` 转调 transfer 的 offered 决策；`CancelReceive` 取消 accepted/活动会话并清理临时文件。
- app 事件常量补齐 `ReceiveOffered`、`ReceiveRejected`。
- rejected/cancelled 会话不保留在 `Sessions()` 中；UI 通过事件观察终态，或重新读取快照。

新增 app 级真实 HTTP 测试覆盖 accept 后上传、reject、timeout、accepted/活动上传 cancel、接收禁用、legacy deny 和 app 错误类型。当时 `go test ./... -count=1` 通过；官方客户端手工接受/拒绝仍未验证；CLI ask 端到端见 S14，MyGo UI 见 S15。

## 9. S14 CLI -ask

- `discover` 新增 `-ask`：要求 `-receive-dir`，与 `-accept`、`-json` 互斥。
- 收到 offered 后显示发送方和文件列表；`y` 接受、`n`/空行拒绝；EOF 拒绝待确认和后续 offer。
- 多个 offer 串行排队；取消、拒绝和超时由 app 事件驱动，不阻塞 CLI 事件消费。
- 默认拒绝和 `-accept` 自动接受保持不变；CLI 仍没有 PIN、部分接受或 UI。

新增 CLI ask 测试覆盖 accept、reject、EOF、flag 校验、Sessions 快照恢复和真实 app HTTP 端到端。当时 `go test ./... -count=1` 通过；官方客户端手工 ask 尚未验证；MyGo UI 见 S15。

## 10. S15 MyGo native UI 能力

- 构建：`go build -tags mygo ./cmd/desktop` 在 Windows 11 x64 通过。
- 文件选择：点击 `Pick files…` 打开原生对话框，选择 `sample.txt` 后返回路径；窗口状态变为 `picked 1 file(s)`，`Selected files` 显示 `sample.txt`。
- 接收确认：Go CLI sender 通过 `send -to https://127.0.0.1:<port> -fingerprint <sha256>` 发起 `prepare-upload`；spike 显示发送方和文件，点击 `Accept` 后 app 日志记录 `Transfer accepted` 与 `File received`，sender 汇总 `uploaded=1 failed=0`，接收文件 20 bytes。
- spike 使用 `app.NewUI` 的 `ReceiveApprovalAsk` 和默认 30 秒 offer 超时；本次接受发生在 offer 后约 7 秒。
- Reject：Go CLI sender 发起 offer，点击 `Reject` 后窗口显示 `receive rejected: rejected by receiver`；sender 收到 HTTP 403，接收目录没有最终文件。
- 发送进度/取消：选择 32 GiB 文件，通过 `SPIKE_TARGET=http://127.0.0.1:53318` 指向 HTTP `discover -accept` receiver；窗口显示 `sending large32.bin (10283155456/34359738368 bytes)` 和进度条，点击 `Cancel send` 后显示 `send cancelled`，receiver 移除 `.part` 且没有最终文件。
- 发送验证使用显式 target，设备发现列表没有作为目标选择路径；未覆盖发送失败/重试、发现列表驱动发送、系统托盘、Linux/macOS 实机、webview，以及官方客户端作为该 UI 的发送方。该检查只证明能力 spike，不证明正式桌面 MVP。

## 11. S16 MyGo native 桌面 MVP 首页

- `cmd/desktop` 已从 spike 重构为双栏首页，依赖门禁仍只允许导入 `internal/app`。
- 文件选择：通过原生对话框选择 `desktop-send.txt`，左侧显示文件名与大小，可移除、清空和追加。
- 设备发送：本机 HTTP receiver 以独立身份被发现后，点击设备卡片执行 `ResolveTarget` 和 `Send`，18 B 文件接收成功。
- 发送进度：16 GiB 传输中卡片显示百分比约 99%、速率约 487.1 MiB/s；取消状态显示 `发送已取消`，receiver 无最终文件。
- 接收确认：CLI sender 发起 offer，模态框显示发送方、文件数和总大小；`拒绝` 返回 HTTP 403 且无文件，`接收` 成功写入默认下载目录。
- 设置：模态框显示别名、接收目录和接收批准策略；保存后写入用户配置目录的 `localsend-go/desktop.json`，界面提示重启生效。
- 未覆盖：设置重启后的实际应用、托盘、安装包、Linux/macOS 实机和官方客户端作为桌面发送方。

## 12. S17 CI 与收尾

- 新增 `.github/workflows/ci.yml`：gofmt、vet、`go test -race ./...`、标准构建、Linux/macOS 交叉编译、MyGo 桌面构建和桌面配置测试。
- MyGo 使用远程模块 `github.com/egoist/mygo v0.11.0`（2026-12-02 从 v0.7.4 升级，见 S0），`go.mod` 没有本地 `replace`；CI 不需要额外私有依赖。
- 本地已验证 `gofmt -l .`、`go vet ./...`、`go test ./... -count=1`、桌面配置测试、`go build -tags mygo ./cmd/desktop` 以及 Linux MyGo 交叉构建；数量记录见第 2 节表格。Windows 本机 CGO 不可用，未在本机执行 `-race`；CI 的 Ubuntu 步骤显式设置 `CGO_ENABLED=1`。
- 2026-11-29 首次 GitHub Actions 运行：commit `01d5a78`，[run 46276110663](https://github.com/FeiNiaoBF/localsend-go/actions/runs/46276110663) 用时 1m33s，Format、Vet、Race Test、Build、Linux/macOS 交叉编译、MyGo 桌面构建和配置测试全部通过。仅有 `actions/checkout@v4` / `actions/setup-go@v5` 的 Node.js 20 弃用警告，不是失败。
- 2026-12-02 S1 基线：commit `ca9749c`，[run 46910301726](https://github.com/FeiNiaoBF/localsend-go/actions/runs/46910301726) 用时 1m14s，Format、Vet、Race Test、Build、Linux/macOS 交叉编译、MyGo 桌面构建和桌面配置测试全部通过。

## 13. S18 桌面错误态与恢复加固

- 目标设备从 `app.Devices()` 消失时，运行中的发送会取消并进入 `目标设备已离线` 失败态；该任务仍以离线卡片保留，可重置，迟到的发送事件不能覆盖终态。
- 发送失败、超时和 HTTP 拒绝统一保留可读错误，并提供 `重置` 回到空闲态；终态不会再被迟到的进度事件改写。
- 已选文件在发送前重新校验；文件被删除或移动时标记为不可用并拒绝发起，用户可单独移除后重试。
- 接收 offer 使用 `offerID` 跟踪当前模态框；多个待处理请求按快照顺序处理，取消、失败或超时会关闭失效请求并显示轻量提示。
- 配置加载继续在启动时校验并创建自定义接收目录，保存的别名、目录和 `ask` / `auto` / `deny` 策略会传入 `app.NewUI`。
- 本次检查：`gofmt -l ./cmd/desktop` 无输出，`go vet ./...` 通过，`go test ./... -count=1`、`go test -tags mygo ./cmd/desktop -count=1` 和 `go build -tags mygo ./cmd/desktop` 均通过；数量记录见第 2 节表格。

## 14. S19 本地传输基准与分配优化

- 新增 `internal/transfer/send_benchmark_test.go` 的 `BenchmarkSenderSendFile`，S20 重构前覆盖 1 MiB、16 MiB、64 MiB 文件；S20 后保留 8 MiB 单档。测量包括 SHA-256 预处理、`prepare-upload`、HTTP 上传和进度事件，接收端丢弃请求体，因此数值代表发送端与协议开销，不包含 TLS 和磁盘落盘。下列历史数值来自重构前的三档基准，不能与当前单档结果直接比较。
- 运行：`go test -run '^$' -bench 'BenchmarkSenderSendFile' -benchmem -count=3 ./internal/transfer`。
- Windows 本机基线约 669 至 737 MB/s，约 235 KB/op、457 allocs/op；将 128 KiB 文件哈希缓冲区放入 `sync.Pool` 后约 741 至 761 MB/s、140 至 162 KB/op、约 458 allocs/op。吞吐提升在本地波动范围内，分配量约减少 35%，没有支持“100 倍提速”的数据。
- 试过把哈希缓冲区扩大到 1 MiB；吞吐没有稳定提升，B/op 反而增加，已回退到 128 KiB。
- 该 benchmark 不替代真实 LAN、TLS、磁盘和官方客户端联调证据。

## 15. S0 MyGo v0.11.0 升级

- 2026-12-02 将 `github.com/egoist/mygo` 从 v0.7.4 升级到 v0.11.0；源码未改，`go.mod` 只改版本，`go.sum` 替换 MyGo 的两行校验和。
- 升级原因：S1 需要托盘，v0.8.0 修复了 Windows 11 托盘菜单；v0.7.4 没有 `Power.KeepRunning`，v0.9.0 起提供，v0.11.0 修复了 Windows 上应用不可见时在 `KeepRunning` 下仍被降速的问题。
- 检查：`gofmt -l .` 无输出；`go vet ./...` 通过；`go test ./... -count=1`、`go test -tags mygo ./cmd/desktop -count=1`、`go build ./...`、`go build -tags mygo ./cmd/desktop`、Linux amd64 和 Darwin arm64 交叉编译均通过；数量记录见第 2 节表格。
- 桌面 smoke：运行 `bin/localsend-go-desktop.exe`，窗口标题 `LocalSend Go`，首页正常渲染；设置弹窗和原生文件选择器均可打开，关闭窗口后进程退出。
- 未覆盖：本次 smoke 没有执行发送、接收、设置保存或托盘（S1 尚未实现）；Windows Firewall 对新的 exe 路径弹出提示，本次选择取消，因此该二进制的网络收发未验证。升级前的发送、接收和设备发现证据见 S15、S16、S18，不能自动等同于 v0.11.0 的结果。
- v0.11.0 重做了 native UI 的元素身份；本次只验证启动、首页、设置和文件选择器，完整 UI 回归留到 S1 实机检查。

## 16. S20 测试套件重构

- 2026-12-02 重写协议、发现、安全、HTTP 服务、传输、app、CLI 和桌面配置测试：按公开 seam 组织，覆盖协议解码、device store、TLS 信任、HTTP 服务、接收/发送协议、app 组合、CLI ask、桌面配置和桌面导入门禁。
- 删除实现耦合测试：session 状态机、直接调用 `expire`、注入事件通道、`wrapListener`、`clientFor` 超时字段检查，以及重复的 CLI→app ask 端到端测试。
- 保留最小 multicast 端到端（发现、接收、发送）；`go test -short ./...` 跳过这些集成用例。
- 发送基准合并为一个 8 MiB 单档；基准只用于本地性能观察，不替代 LAN/TLS/官方客户端证据。
- 生产代码未改；变更仅包含测试文件和本页。
- 检查：`gofmt -l .` 无输出；`go vet ./...` 通过；`go test ./... -count=1`、`go test -short ./... -count=1`、`go build ./...`、`go test -tags mygo ./cmd/desktop -count=1`、`go build -tags mygo ./cmd/desktop` 均通过；数量见第 2 节表格。
- 本机未执行 `-race`：Windows 环境没有 gcc（`CGO_ENABLED=1 go test -race ./...` 报 `C compiler "gcc" not found`）；CI 的 Race Test 仍然覆盖。

## 17. S5 桌面启动行为

- 构建不带控制台的 Windows exe：`go build -tags mygo -ldflags "-H=windowsgui" -o bin/localsend-go-desktop.exe ./cmd/desktop`。生成文件的 PE subsystem 为 2（Windows GUI）；`go run` 仍会显示控制台，README 已分别写明开发运行和 GUI 构建命令。
- 日志：GUI 进程没有可用标准错误，启动和运行日志写入 `%AppData%\localsend-go\logs\desktop.log`；`cmd/desktop` 启动时调用 `mygo.App.SetName("localsend-go")` 并打开该文件。
- 启动失败：在临时 `APPDATA` 下放置不完整的身份文件后启动，进程以 1 退出；`desktop.log` 写入 `create app: load identity: incomplete identity ...`，启动错误不再只依赖不可见的 stderr。
- 窗口层级：新构建的 exe 窗口 `exstyle=0x100`，未设置 `WS_EX_TOPMOST`；用 `WScript.Shell.AppActivate` 将应用置于前台后再激活 Notepad，前台窗口变为 Notepad。当前源码无法复现“主窗口压在其他应用之上”，因此没有添加 `SetAlwaysOnTop(false)` 之类的无效修复。
- 未覆盖：本切片未实现托盘和后台接收；窗口层级只验证了当前 Windows 实机和新建 exe，旧二进制、旧控制台窗口或第三方置顶工具仍需单独排除。跨平台桌面和 CI 窗口行为不在本切片范围。
- 检查：`gofmt -l .` 无输出；`go vet ./...` 通过；`go test ./... -count=1` 通过；`go test -tags mygo ./cmd/desktop -count=1` 通过；`go build ./...`、`go build -tags mygo ./cmd/desktop` 以及 Linux amd64 / Darwin arm64 交叉编译通过；`git diff --check` 无输出。
- CI：commit `3e95634`，[run 46915168928](https://github.com/FeiNiaoBF/localsend-go/actions/runs/46915168928) 通过。

## 18. S2 托盘与后台接收

- 关闭窗口：向主窗口发送 `WM_CLOSE` 后，进程保持运行，窗口变为不可见；再次从托盘左键打开后窗口恢复并获得前台焦点。
- 托盘：`newTray` 创建常驻图标，托盘右键菜单显示“打开”和“退出”；点击“退出”后进程结束。左键打开、右键菜单和退出均在 Windows 11 实机验证。
- 隐藏接收：临时 `APPDATA` 下启动 `ask` 配置的应用并关闭窗口，再用 Go CLI 发送文件；应用窗口因 `ReceiveOffered` 自动重新显示，sender 进入 `preparing`。
- 后台接收：临时 `APPDATA` 下使用 `auto` 配置，关闭窗口后发送 17 字节文件；sender 汇总 `uploaded=1 failed=0`，接收文件内容一致。
- 未覆盖：其他托盘菜单交互路径、Explorer 重启、系统关机、多显示器和 Linux/macOS 托盘；Windows 实机只验证当前用户会话。
- 检查：`gofmt -l .` 无输出；`go vet ./...` 通过；`go test ./... -count=1` 通过；`go test -tags mygo ./cmd/desktop -count=1` 通过；`go build ./...`、`go build -tags mygo ./cmd/desktop` 以及 Linux amd64 / Darwin arm64 交叉编译通过；`git diff --check` 无输出。
- CI：commit `1ed6a35`，[run 46922255395](https://github.com/FeiNiaoBF/localsend-go/actions/runs/46922255395) 通过。
- 说明：S5 记录中的“未实现托盘”是 S5 当时的切片结论，不是 S2 之后的当前状态。

## 19. S3 桌面与官方客户端互通

**环境：** Windows 11 x64；官方 CLI 1.18.2 Windows x86-64；官方 GUI 为当前安装的 1.19.0+65（`localsend_app.exe`），不是目标 1.18.2；`cmd/desktop` 从当前源码构建，使用隔离的临时 `APPDATA` 和接收目录。桌面与官方客户端同机运行，组播 `224.0.0.167:53317`。

| 场景 | 结果 | 证据 |
| --- | --- | --- |
| 官方 CLI -> 桌面，约 1 KiB | 通过 | 官方 CLI `Sent 1 file`；桌面 `Transfer accepted`/`File received`；1023 B，SHA-256 `45f53b56...dc8143` 一致 |
| 官方 CLI -> 桌面，100 MiB | 通过 | 官方 CLI 完成；桌面 `File received bytes=104857600`；SHA-256 `20492a4d...1109e0e` 一致；无 `.tmp`/`.part` |
| 官方 CLI -> 桌面，拒绝 | 通过 | 官方 CLI 显示 `S3Desktop: Declined`；桌面无新文件；未记录 accepted |
| 官方 CLI -> 桌面，取消 | 通过 | 2 GiB 传输在约 294 MiB 时 Ctrl+C；官方 CLI 显示 `Cancelled (0 file(s) sent)`；桌面记录 `Transfer session cancelled`；无最终文件或临时文件 |
| 官方 CLI -> 桌面，隐藏接收 | 通过 | 关闭主窗口到托盘后发送 24 B；桌面窗口自动重新显示；接受后 SHA-256 `8364dafd...039e3` 一致 |
| 桌面 -> 官方 CLI | 通过 | 20 B `desktop-to-official.txt`；官方 CLI 显示 `Received 1 file`；SHA-256 `9ed0e360...18c6` 一致 |
| 桌面 -> 官方 GUI 1.19.0 | 通过 | 20 B 文件；官方 GUI 显示 `Receiving files ... Done`；保存到 Downloads；SHA-256 与源一致 |
| 官方 GUI 1.19.0 -> 桌面 | 通过 | 官方 GUI 发送 24 B；桌面显示 offer，点击“接收”后 SHA-256 `4635adb0...52a2c` 一致 |

- 初始桌面 -> 官方 CLI 尝试时官方接收目录不存在，官方 CLI 返回 HTTP 500；创建目录后重试通过，这不是 Go 桌面发送端的协议失败。
- 测试官方 CLI 时 Windows Security 弹出防火墙提示，已允许该测试二进制通过 Private/Public 网络；结果只代表当前测试环境。
- S3 未改源码；桌面构建、单元测试和交叉编译结果沿用 S2。S3 实际执行的是上述官方客户端互通和 `git diff --check` 文档检查。
- 目标版本偏差：本机已安装官方 GUI 1.19.0+65；目标 1.18.2 GUI 可执行文件启动后未完成互通，因此 GUI 结论只覆盖 1.19.0。官方 CLI 1.18.2 覆盖了目标 CLI。
- 未覆盖：桌面作为发送方时由官方端拒绝或取消、官方 GUI 100 MiB、PIN、官方错误 Token/SHA-256 注入、Linux/macOS 实机、跨 VLAN/VPN。

## 20. S4 Windows GUI CI 门禁

- `.github/workflows/ci.yml` 的 Ubuntu job 新增 Windows GUI 交叉构建：`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags mygo -ldflags="-H=windowsgui" -o bin/localsend-go-desktop.exe ./cmd/desktop`，并用 Python 读取 PE 头，要求 subsystem 为 2（Windows GUI）。
- 新增 `windows-latest` job：运行 `go test -tags mygo ./cmd/desktop -count=1`，再用 PowerShell 构建同一 GUI exe 并校验 PE subsystem 2。两个 job 都从干净 checkout 创建 `bin/`。
- 本机复现了 Ubuntu 交叉构建命令和 PE 校验，结果为 `PE subsystem 2 (GUI)`；Windows PowerShell 形式也在本机跑通。`go test -tags mygo ./cmd/desktop -count=1` 通过。
- CI 只能证明构建、链接参数和桌面配置测试；窗口层级、托盘、文件对话框和实际接收仍需 Windows 实机 smoke，不能由 CI 冒充。
- 未覆盖：Windows runner 上的 GUI 启动 smoke；安装包、代码签名和发布产物流水线在本节时点未实现，已在 §21 覆盖发布流水线和安装包。
- CI：commit `8eb8ad8`，[run 46992183942](https://github.com/FeiNiaoBF/localsend-go/actions/runs/46992183942)；Ubuntu 的 Format/Vet/Race/Build/交叉编译/Windows GUI 步骤和 `windows-latest` 的桌面测试/GUI 构建均通过。
- 说明：S4 未改 Go 源码。

## 21. 0.1.0 Windows Pre-release

- tag `v0.1.0` 指向 `2919344`；GitHub Release 已发布为 Pre-release。
- Release workflow [run 47492194715](https://github.com/FeiNiaoBF/localsend-go/actions/runs/47492194715) 成功，产物为 `localsend-go-setup-0.1.0-amd64.exe` 和 `checksums.txt`。
- 下载后的安装包 SHA-256 为 `d6715c37c74472807f61e0baa68096fdf2e7e97df7f92368a016d2a7aa7fa312`，与 `checksums.txt` 一致。
- 本地构建安装包已安装验证：Windows 11 x64、版本 `0.1.0`、PE subsystem 2、开始菜单快捷方式和 `Uninstall.exe` 存在；关闭窗口后进程仍在。
- 发布页：[v0.1.0 Pre-release](https://github.com/FeiNiaoBF/localsend-go/releases/tag/v0.1.0)。
- 未覆盖：干净 Windows 用户/虚拟机安装与卸载、代码签名、自动更新、SmartScreen 实际交互、目标官方 GUI 1.18.2 互通。

## 22. 0.1.0 安装、收发与卸载验收

- 从 GitHub Release 下载 `localsend-go-setup-0.1.0-amd64.exe`，SHA-256 为 `d6715c37c74472807f61e0baa68096fdf2e7e97df7f92368a016d2a7aa7fa312`。
- 静默安装退出码 0；安装版 `0.1.0`，PE subsystem 2，开始菜单快捷方式和 `Uninstall.exe` 存在。
- 官方 CLI 1.18.2 → 安装版桌面：接收 1024 B `source.bin`，SHA-256 `5f70bf18...eaf10ace3c6ef` 一致。
- 安装版桌面 → 官方 CLI 1.18.2：发送 1024 B `app-to-official.bin`，官方 CLI 显示 `Received 1 file`，SHA-256 `9b6ce55f...b378ce7c2a` 一致；没有 `.tmp`/`.part` 残留。
- 卸载退出码 0；安装目录和开始菜单快捷方式均移除。
- **环境限制：** 本次使用当前 Windows 用户和隔离的临时 `APPDATA`，不是全新 Windows 用户或虚拟机；当前环境没有可用的管理员权限、Windows Sandbox 或第二用户会话，因此不能把这次记录写成“干净 OS 用户”通过。
- 未覆盖：真实全新 Windows 用户/虚拟机、SmartScreen 交互、代码签名、自动更新、目标官方 GUI 1.18.2 互通。

## 23. 记录规则

- 每次执行检查后更新日期、命令、环境和结果；无法执行的项目保持明确标注。
- 不在 README 或功能文档里另写一份测试计数或命令结果；这些文档链接到本页。
- 不使用“测试通过”推断官方兼容、跨平台可用或性能达标。
