# 验证记录

**最近更新：** 2026-11-21  
**实测环境：** Windows 11 x64，Go 1.27.3  
**交叉编译环境：** 同一主机，仅编译，未运行

## 1. 结论

确定性的协议解析、会话状态、校验、取消和清理逻辑由 Go 测试覆盖。官方 LocalSend 1.18.2 已完成双向发现、Go→官方显式 URL/alias、官方 GUI→Go 1 KiB、官方 CLI→Go 空文件/100 MiB、拒绝、取消和 HTTP 混合协议；PIN 未实现，官方错误注入矩阵、Linux/macOS 实机、跨 VLAN/VPN 仍未验证。

Go 对 Go 的测试通过只证明当前实现内部一致，不能证明与官方客户端兼容。

## 2. 本次执行的检查

| 日期 | 检查 | 命令 | 结果 |
| --- | --- | --- | --- |
| 2026-11-20 | 单元与集成测试 | `go test ./... -count=1` | 119 passed，7 个包 |
| 2026-11-19 | 静态检查 | `go vet ./...` | 无输出，退出码 0 |
| 2026-11-19 | 本机构建 | `go build ./...` | 通过 |
| 2026-11-19 | Linux 交叉编译 | `GOOS=linux go build ./...` | 通过 |
| 2026-11-19 | macOS 交叉编译 | `GOOS=darwin go build ./...` | 通过 |

测试计数只在本表维护；功能文档不再重复具体数量。测试数量变化时更新本行，不需要改其他文档。

## 3. 覆盖范围

| 领域 | 已覆盖 | 未覆盖 |
| --- | --- | --- |
| 发现 | HTTP、HTTPS 和混合协议的组播公告、注册、去重、地址合并；连接数限制；指纹与证书校验；UDP 回退；官方 CLI 双向发现 | Linux 实机、跨 VLAN/VPN、防火墙、网络切换、IPv6、legacy 扫描 |
| 接收 | 会话协商、拒绝、空文件、2 MiB 流式文件、SHA-256 不符、大小不符、错误 Token、错误 IP、重复上传、取消、过期、路径穿越、同名文件后缀、临时文件清理；官方 GUI 1 KiB、官方 CLI 空文件和 100 MiB 文件接收、官方拒绝、官方取消、官方 CLI → Go HTTP | PIN（未实现）、部分接受、断点续传、并发多文件压力、官方错误矩阵 |
| 发送 | 固定 TLS 指纹、HTTP 发送、多文件、空文件、2 MiB 文件、`Content-Length`、进度/完成事件、`prepare-upload` 的 200/204/401/403/409/429/500、上传取消、422 后取消、部分 Token 拒绝、预检回退、错误指纹在 prepare 前失败、Go 对 Go HTTPS 上传；官方 CLI 显式 URL 与 alias 小文件发送 | PIN、并行上传、断点续传、总上传超时、挂死连接、大文件官方矩阵 |
| 安全 | 自签名校验、指纹匹配与不匹配、过期证书、CA 签发证书拒绝、真实 mTLS 握手客户端证书出示 | 真实中间人、证书轮换流程、UI 信任确认 |
| CLI | 2026-11-21 官方 GUI 发送 1 KiB、官方 CLI 发送空文件/100 MiB/拒绝/取消/HTTP 混合协议均通过；2026-11-19 默认 discover、`send` 显式 HTTPS URL 和 alias 对官方 CLI 小文件发送通过 | Linux 终端、PIN、官方错误矩阵 |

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

过程记录：官方 CLI 的 `-f` 模式会先打开设备列表，列表中按 `Enter` 选择设备，数字键在列表打开时无效；早期发送 `D` 会关闭列表并退出，因此未产生 prepare。改用 `Enter` 后空文件和 100 MiB 均通过。官方 GUI 小文件基线独立通过，官方 CLI 矩阵不作为 GUI 结论。拒绝测试使用未加 `-accept` 的 GoReceiver，官方 CLI 显示 `Declined`；取消测试在 2 GiB 传输约 0.5 s 后发送 Ctrl+C，Go 日志记录 session cancelled，接收目录无残留。Go 的 `DiscoveryClientTLSConfig` / `PinnedClientTLSConfig` 原先只依赖 `Certificates`，官方服务端返回 `tls: certificate required`；显式设置 `GetClientCertificate` 后 `/info` 恢复 200，Go→官方发送通过。修复后补充了真实 mTLS 握手测试，重跑 `go test ./... -count=1` 为 119 passed。同一主机上 Windows Firewall 最初拦截 `localsend-go.exe` 的 TCP/UDP 入站；允许 Private/Public 后小文件接收通过。

### S6 结项与暂缓项

S6 按阶段 1 核心范围结项，依据见[决策 0004](decisions/0004-s6-official-interop-scope.md)：

- 已完成：双向发现、双向文件传输、空文件、100 MiB、拒绝、取消、HTTP 混合协议。
- 移到 S8：PIN；当前 Go 不支持，官方 PIN 场景不能计为通过。
- 移到 S9：官方错误 Token/SHA-256 注入；Go 单元/集成测试已覆盖错误路径。
- 移到 S10：Linux/macOS 实机、跨 VLAN/VPN、完整防火墙矩阵。
- HTTP 混合协议已通过但无身份验证；不要把该结果外推为 HTTPS 身份保证。

单元测试和 Go 对 Go 集成测试不能替代官方互通证据。

## 5. 记录规则

- 每次执行检查后更新日期、命令、环境和结果；无法执行的项目保持明确标注。
- 不在 README 或功能文档里另写一份测试计数或命令结果；这些文档链接到本页。
- 不使用“测试通过”推断官方兼容、跨平台可用或性能达标。
