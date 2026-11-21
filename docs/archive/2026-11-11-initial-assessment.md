# 项目前期检查说明

**检查日期：** 2026-11-11  
**检查对象：** LocalSend 官方应用仓库与 `localsend/protocol` 官方协议仓库  
**本项目目标：** Go 独立实现 LocalSend 兼容客户端，先支持发现与双向文件传输，再评估 MyGo 桌面 UI  
**建议兼容基线：** 协议文档修订版 v2.2；官方互通测试客户端固定为 LocalSend v1.18.2

> 本文是 2026-11-11 的调查记录，已归档，保留当时的判断和范围。当前实现、协议契约和验证状态分别见 [protocol.md](../protocol.md)、[architecture.md](../architecture.md) 和 [verification.md](../verification.md)。

## 结论摘要

LocalSend v2.2 足以支撑本项目第一版需求：同一局域网内发现设备、通过注册接口交换设备信息、以接收端 HTTP(S) 服务承载文件上传，并通过准备请求、接收授权、文件 Token 和可选 SHA-256 校验完成传输。两边都实现接收端服务后，Go 与官方客户端可交换角色，完成双向收发。

建议继续按 v2.2 独立实现，不把 LocalSend Flutter 应用嵌入 Go，也不追随内容尚不完整的 v3 目录。官方源码可作为行为参考和互通对照；若按协议重新实现，不需要复用它的 Flutter/Rust 运行时。协议文档中的“v2.2”是文档修订号，而设备 JSON `version` 示例仍是 `"2.0"`（major.minor）；实现时不能把两者混写。

**适配程度：高，但有明确边界。** 它适合免云服务的近距离局域网文件交换；不提供跨互联网中继，不保证多播、跨 VLAN、VPN 或防火墙环境自动可达。协议说明了传输流程，却没有完整规定证书信任、请求超时、接收临时文件策略、失败清理和恢复行为，这些仍由本项目负责。

## 能力边界与本项目适用场景

### 可直接采用的协议行为

- **局域网发现：** 默认 UDP 组播 `224.0.0.167:53317`。公告包含别名、协议字段、设备类型、指纹、端口和 HTTP/HTTPS 类型。收到 `announce: true` 后，可向来源设备发送 `POST /api/localsend/v2/register`；官方文档也定义 UDP 响应回退。组播失败时，文档描述向本地 IP 地址逐一发送注册请求的 legacy fallback。
- **上传协商：** 发送方先向接收方发 `POST /api/localsend/v2/prepare-upload`，提交发送方信息和文件元数据。接收方可以接受、部分接受、拒绝或要求 PIN。成功响应给出 `sessionId` 与每个文件对应的 token。
- **二进制传输：** 每个文件通过 `POST /api/localsend/v2/upload?sessionId=…&fileId=…&token=…` 上传原始数据。协议允许文件请求并行。提供 SHA-256 时，接收方应校验，不匹配返回 HTTP 422。
- **取消与错误：** 定义 `POST /api/localsend/v2/cancel?sessionId=…`，以及 PIN 错误、拒绝、会话冲突、限流、无效 token 和校验不符等状态码。取消接口没有细化在途请求如何中断或结果如何确认，必须实测并在本项目定义清晰状态。
- **TLS 指纹：** HTTPS 模式中的设备 fingerprint 是证书的 SHA-256；HTTP 模式则是随机字符串。协议把 fingerprint 用于避免自发现和记住设备。
- **设备类别：** `deviceType` 仅用于界面展示；协议没有按 mobile/desktop 等类型区分传输能力。官方实现对未知类型回退为 desktop。

本项目主要做 **Upload API**：每一端都可以作为接收方启动服务，因此 Go 与官方客户端各自能收、能发。浏览器接收用的 **Download API**（`prepare-download`、`download`）是给非 LocalSend 浏览器端使用的替代方式；当前 MVP 不需要做它。文本消息、历史记录、收藏设备、系统托盘等是官方产品功能，不是本项目协议 MVP 的必要条件。

协议不依赖外部服务，HTTP/TCP 服务由传输双方中的一端启动即可。默认 UDP/TCP 端口都是 53317，但地址和端口可由官方应用设置，因此测试和互通实现应能明确配置端口。

### 适用边界

- 适合同一可互通 LAN 内，用户明确选择设备并同意接收的文件传输。
- 不应把它视作互联网文件中继、跨网段目录服务、可靠的广域网传输协议或有断点续传保证的协议。
- HTTP legacy 注册扫描是协议中的 fallback，不代表应在第一轮发现实现里无条件扫描整个子网。先实现组播与 register，再用隔离网络验证是否需要受控 fallback，可减少不必要的网络探测。
- 默认上传路径与反向浏览器下载路径的加密行为不同：协议说明浏览器下载因浏览器不接受自签名证书而使用未加密 HTTP。该路径不应被误当作本项目 HTTPS Upload API 的安全基线。

## 可参考的模块与接口

官方仓库没有提供可直接导入的 Go 协议 SDK。本项目宜参考接口与行为，按 Go 自己的边界实现，不复制整套 UI 结构。

| 官方资料 / 模块 | 可供本项目参考 | 边界 |
| --- | --- | --- |
| [Protocol v2.2 文档](https://github.com/localsend/protocol/blob/main/README.md) | 请求路径、JSON 字段、默认端口、错误码、上传会话和 token 流程 | 主规范资料；以协议为本项目 wire contract。文档示例不是 Go API，也没有定义所有安全策略 |
| [Protocol changelog](https://github.com/localsend/protocol/blob/main/CHANGELOG.md) | v2.1 增加 PIN 与 401/429；v2.2 增加 checksum 不匹配时的 422 | 有助于分辨文档修订号和 wire `version` 字段 |
| [官方 HTTP provider](https://github.com/localsend/localsend/blob/main/app/lib/provider/http_provider.dart) | 对未知证书的客户端仅用于 discovery；选定设备后按 fingerprint pinning，文件数据请求在 TLS 握手阶段验证身份 | 是当前官方 app 的实现选择；协议文档本身没有完整规定此信任流程。应参考其安全属性并独立实现，不复制代码 |
| [官方传输状态 provider](https://github.com/localsend/localsend/blob/main/app/lib/provider/file_transfer_provider.dart) | 状态/进度按 session 和 file 维持，单文件进度更新不必复制整份 session | 是 UI 状态管理参考；本项目需在 Go Core 建立显式状态机和并发安全规则 |
| [官方网络地址 provider](https://github.com/localsend/localsend/blob/main/app/lib/provider/local_ip_provider.dart) | 观察本机接口地址、网络变化、过滤列表和地址优先级处理 | 当前代码路径把 IPv6 地址过滤掉；而 v1.18.0 changelog 提到 IPv6 支持。视为需要实测的覆盖差异，不据此断言官方整体不支持 IPv6 |
| [官方 README / troubleshooting](https://github.com/localsend/localsend#setup) | 端口、防火墙、AP isolation、Windows 网络配置、VPN/LAN 流量等排查点 | 用户报告和文档提示均不能代替本项目 Windows/Linux 网络验证 |
| [官方 CLI README](https://github.com/localsend/localsend#command-line-interface) | 可作为 v2 端到端行为参照；官方 CLI 从 v1.18.0 起发布 | 它是可选对照工具，不是 Go 依赖，也不替代本项目独立核心 |

建议在 Go 中用协议类型、发现、传输、安全和应用服务形成小而清楚的模块。MyGo 仅依赖应用服务的命令和事件，不应被协议/传输包导入。传输状态至少区分授权等待、排队、传输中、成功、拒绝、失败和取消；终态不得被迟到进度事件覆盖。

## 集成方式与依赖要求

### 本项目的建议集成路线

1. 固定协议文档修订版 v2.2，并记录官方测试客户端 v1.18.2；确认互通时 `info.version` 使用的 wire 字符串。
2. 先实现可独立运行的 Go Core 与 CLI。用标准 HTTP/TLS、UDP、多网卡枚举、流式 I/O、context 取消等能力完成协议；是否需要额外 Go 依赖，待具体实现和许可检查后决定。
3. 先用真实官方客户端分别测试注册发现、Go 发送到官方接收端、官方发送到 Go 接收端；再覆盖拒绝、PIN、取消、token 和 checksum 情况。
4. Core 行为稳定后再通过 MyGo 接入设备列表、文件选择、接收确认、进度和取消。MyGo 能否满足系统托盘、文件对话框、拖放和目标 Linux 桌面环境，目前未由本次 LocalSend 调研验证。

官方 LocalSend 应用目前是 Flutter/Dart 工程，并使用 `localsend_isolates` 的 Rust HTTP/网络实现；`app/pubspec.yaml` 声明 Flutter `^3.47.0`、Dart `^3.11.0`，并依赖网络接口、文件选择、窗口、托盘等多个 Flutter 插件。构建或调试官方应用需要其 Flutter/FVM 与 Rust 工具链。**这些不是本项目 Go 客户端的依赖要求**，除非未来决定直接运行或嵌入官方实现。

官方 README 当前列出 Windows 10 及以上，并提示 Linux 的 GNOME/KDE 文件对话框依赖相应 `xdg-desktop-portal` 后端。该说明是官方 app 的桌面依赖，不应照搬成 Go CLI 的运行前提。Go CLI 仍需单独验证各平台的 UDP multicast、接口枚举、证书存储和防火墙行为。

## 已知限制、兼容性与主要风险

### 网络发现与连通性

- 官方 README 要求允许入站 TCP/UDP 53317，出站 TCP/UDP；也指出路由器 AP isolation、Windows 公共和私有网络配置、VPN 局域网规则可能让设备不可见或不可连。
- 官方 issue [#1840：Multicast discovery across VLANs](https://github.com/localsend/localsend/issues/1840) 仍为开放 issue，报告组播发现无法跨 VLAN。它是用户报告，不是所有网络设备上的普遍结论，但足以说明不能把跨网段发现作为兼容承诺。
- 多网卡、VPN/TUN、休眠恢复和网络切换会改变接口、路由和源地址。每个接口监听/公告策略需在 Windows 与目标 Linux 桌面验证。
- 官方 [#2780](https://github.com/localsend/localsend/issues/2780) 报告多播回应等待窗口与全子网 TCP 探测之间的行为问题；这是开放用户报告。自研实现应谨慎设计 fallback 范围、速率和可见性，避免用户未预期的全网扫描。

### TLS 与身份

- 自签名 TLS 证书不能靠关闭全局验证处理。官方 `http_provider.dart` 明确把允许任意有效证书的 client 限制在 discovery，并要求选定设备后使用证书 fingerprint pinning；项目应采用同等级别的身份边界。
- Discovery 阶段还没有可信的 peer fingerprint；学习证书的连接存在被局域网中间人抢先响应的风险。UI 应让用户明确选中设备，之后针对同一证书身份执行文件请求；设备证书变化时需要明确重新信任策略。
- 协议只定义 fingerprint 是证书 SHA-256，并未规范证书生成、持久化、信任确认、轮换或过期；这些是安全设计，不是可从字段名自动推导出来的行为。

### 文件传输与恢复

- v2.2 允许并行上传，但没有规定最大文件数、请求体上限、超时、断点续传或重试语义。MVP 应限流并对单文件/总量设限；失败文件先落在临时位置，长度和 SHA-256 校验成功后才发布。
- 官方 [#3418](https://github.com/localsend/localsend/issues/3418) 对 1.17.0 的 50–100GB+ 文件夹报告个别失败文件的重试和识别困难；这是旧版本用户报告，不证明 v1.18.2 仍有相同行为。它提示本项目后续需重视失败清单与逐文件重试。
- 官方 [#2582](https://github.com/localsend/localsend/issues/2582) 报告 Windows 与 Android 传输过程中暂停/降速；它是开放 issue 的用户体验报告，说明真实网络与设备性能会影响传输，不能将协议互通等同于稳定吞吐量。
- 协议的 cancel endpoint 未说明如何中止已经建立的 upload body，也没有定义取消确认。应同时取消 HTTP 请求、清理部分文件、结束状态机，并验证对端观察结果。
- SHA-256 字段可选，协议示例没有强制每个文件都提供 checksum。为了满足本项目的完整性目标，应明确在 Go 端默认生成并验证，并在真实官方互通测试中确认两种客户端对该字段的行为。

### 版本与官方资料现状

- [官方 v1.18.2 发布说明](https://github.com/localsend/localsend/releases/tag/v1.18.2)（2026-08-21）包括：不跟随 peer 的 HTTP redirect、无 multicast 网络下修复旧版兼容、忽略代理导致的 TLS info 问题，以及 HTTP/multicast 服务异常退出或 app 恢复后自动重启。说明官方客户端行为会通过小版本修正，互通测试应固定具体版本。
- 官方 [v1.18.0 changelog](https://github.com/localsend/localsend/blob/main/app/assets/CHANGELOG.md) 提到 CLI 初版、IPv6 支持、checksum 默认启用和大量文件传输的 UI 性能修复；而当前 `local_ip_provider.dart` 一条接口枚举路径排除了 IPv6。这可能表示支持范围分层或实现演进，需以目标版本实测，不能只依赖 README 摘要。
- 当前官方协议仓库主 README 明确标题为 v2.2。主分支 [v3/ 目录](https://github.com/localsend/protocol/tree/main/v3) 可见 HTTP 与 WebRTC 流程图，但没有与 v2.2 README 同等完整的 v3 文字规范；因此 v3 资料尚不足以替代本项目锁定的 v2.2 wire contract。
- 发现 JSON 中文档修订为 v2.2，但 `version` 字段示例值是 `2.0`。对端兼容性应通过 v1.18.2 实测这个字段如何填写、读取与展示。
- 官方 issue [#3688](https://github.com/localsend/localsend/issues/3688)（2026-11-07，开放）报告 Windows 11 刷新本机 IP 时 `GetAdaptersAddresses` 等待 DNS Client 导致 UI 无响应。它关联官方 GUI 的线程/平台实现，不是协议缺陷；对 MyGo 的启示是网络枚举和长操作不能阻塞 UI 线程。
- 官方源码和 release 中的功能说明与 issue 报告应区分：issue 是特定版本/环境的报告，不等同于确认缺陷或已修复事实。本次 issue 检查是定向样本，不是完整 issue 清单。

## 许可证与使用合规评估

### 核实结果

- LocalSend 应用仓库根目录的 [LICENSE](https://github.com/localsend/localsend/blob/main/LICENSE) 是 **Apache License 2.0**，文本末尾列有 `Copyright 2022-2026 Tien Do Nam`。上游仓库根目录没有 `NOTICE` 文件。
- 官方协议仓库 [localsend/protocol](https://github.com/localsend/protocol/tree/main) 当前主分支目录清单包含 README、CHANGELOG、v1 与 v3 流程图，没有发现 LICENSE 文件。因此不能把应用仓库 Apache-2.0 直接表述成该独立协议文档仓库文本的许可证。
- 许可核对是基于仓库当前可见 LICENSE/目录内容与 Apache-2.0 条款的项目级评估，不是法律意见；第三方依赖、商标、专利和特定司法辖区问题仍需分别审查。

### 对本项目各使用方式的判断

| 使用方式 | 结论 | 条件与边界 |
| --- | --- | --- |
| 运行 LocalSend 官方应用做开发/互通测试 | 合格 | 遵守其发行渠道条款和所在平台规则；测试本身不要求复制其源码 |
| 按 v2.2 协议独立实现 wire-compatible 客户端 | 通常可行 | 以功能接口和独立实现为基础，不复制应用源码或成段复制协议文档；协议文档仓库没有发现明示许可证，避免将其正文、图表、示例整段纳入本项目 |
| 修改 LocalSend 应用源码 | Apache-2.0 允许 | 若再分发修改版，随附许可证、标记改动文件、保留适用版权/专利/商标/归属声明；若上游某个发行包含 NOTICE，需一并保留相关 notice（本次未发现仓库根 NOTICE） |
| 分发未修改或修改过的 LocalSend 源码/二进制 | Apache-2.0 允许 | 按第 4 节向接收方提供许可证，保留适用声明；遵守其依赖组件各自的许可 |
| 将 LocalSend Apache-2.0 代码放入闭源或商用产品 | Apache-2.0 本身允许 | 不要求发布闭源产品源代码，也不禁止收费；仍需满足再分发条件，且不能把上游商标许可、专利之外的权利或第三方依赖许可推定为已获得 |
| 对本项目自己的实现采用闭源或商用分发 | 本项目新加的 Apache-2.0 许可允许 | Apache-2.0 是宽松许可，不强制公开源代码；本项目若未来引入其他代码/资产，须分别核查许可证和再分发条件 |

Apache-2.0 还包含贡献者专利授权；若被许可方发起针对该作品/贡献的专利侵权诉讼，相关专利授权按第 3 节终止。第 6 节不授予商标或产品名称使用权，除合理描述来源所必需的范围外。第 7–8 节提供“按现状”免责声明并限制责任；第 9 节允许再分发者自行提供收费支持、担保或额外责任，但责任由其自行承担。

本项目当前采用“独立实现协议、不复制 LocalSend 源码”的路线，因此没有需要把上游应用源码的版权行添加到 Go 源文件，也没有因此产生复制其 Apache-2.0 源文件的 NOTICE 义务。报告中保留协议来源链接用于说明兼容目标。协议文档若要复制其原文、图表或示例，应先确认文档版权许可；本报告只概述行为并链接来源。

### 本项目许可文件

本文写作时本项目尚无实现代码，因此我为本项目新增根目录 [LICENSE](../../LICENSE)，采用 **Apache-2.0**，并新增 [COPYRIGHT](../../COPYRIGHT) 标记本项目原创内容的版权归属。该许可适用于本仓库自行创作的内容；它不会自动授予 LocalSend 协议文档或未来第三方依赖的版权许可。添加此文件也不意味着本项目包含 LocalSend 源代码。

若未来确实移植或改编 LocalSend 源码，应针对复制的文件另行保留上游版权与许可声明、标明修改，并复核是否有 NOTICE、依赖许可或资产例外；不能仅凭仓库根 LICENSE 推断所有图像、商标和打包依赖都按同一许可处理。

## 资料来源与核查范围

以下均为 LocalSend 官方仓库中的一手资料：

1. [应用 README](https://github.com/localsend/localsend/blob/main/README.md)：产品边界、支持平台、端口/防火墙配置、依赖与官方 CLI 介绍。
2. [应用 LICENSE](https://github.com/localsend/localsend/blob/main/LICENSE)：Apache-2.0 完整条款和上游版权文字。
3. [协议 v2.2 README](https://github.com/localsend/protocol/blob/main/README.md) 与 [协议 CHANGELOG](https://github.com/localsend/protocol/blob/main/CHANGELOG.md)：wire 行为和 2.0/2.1/2.2 修订记录。
4. [应用依赖清单](https://github.com/localsend/localsend/blob/main/app/pubspec.yaml)、[HTTP provider 源码](https://github.com/localsend/localsend/blob/main/app/lib/provider/http_provider.dart)、[网络地址 provider 源码](https://github.com/localsend/localsend/blob/main/app/lib/provider/local_ip_provider.dart)、[传输状态源码](https://github.com/localsend/localsend/blob/main/app/lib/provider/file_transfer_provider.dart)、[安全状态源码](https://github.com/localsend/localsend/blob/main/app/lib/provider/security_provider.dart)。
5. [1.18.2 Release](https://github.com/localsend/localsend/releases/tag/v1.18.2) 与 [官方 changelog](https://github.com/localsend/localsend/blob/main/app/assets/CHANGELOG.md)。
6. 相关 issue：[#1840](https://github.com/localsend/localsend/issues/1840)、[#2780](https://github.com/localsend/localsend/issues/2780)、[#3418](https://github.com/localsend/localsend/issues/3418)、[#2582](https://github.com/localsend/localsend/issues/2582)、[#3688](https://github.com/localsend/localsend/issues/3688)。

**范围说明：**本次只查与发现、register、HTTPS 上传授权/校验、官方 CLI 和后续桌面网络集成直接相关的资料，没有对 LocalSend 的全部 UI 功能、移动端权限、商店上架、完整依赖树或所有 issues 做审计。GitHub API 在后续目录查询时触发速率限制，因此没有逐文件审查官方服务端的所有路由实现；协议字段以官方 v2.2 文字规范为准，TLS 发现/指纹行为以已读取的 HTTP provider 源码佐证。尚未实际运行 LocalSend v1.18.2 或进行 Go 互通测试；本文判断的是设计适配度和已知风险，不是互通验收报告，也不是法律意见。
