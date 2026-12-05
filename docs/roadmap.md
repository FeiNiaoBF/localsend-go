# 路线图

**状态：** Windows 0.1.0 Pre-release 已发布；后续阶段是规划，不是稳定版承诺。<br>
**当前交付：** Windows 0.1.0 未签名 Pre-release 安装包（桌面首页）；阶段 1 协议核心和 CLI 仍以源码交付。发布页：[v0.1.0 Pre-release](https://github.com/FeiNiaoBF/localsend-go/releases/tag/v0.1.0)。

本文只记录后续工作方向。阶段范围、顺序和时间可能调整；具体能力以 [README.md](../README.md)、[协议契约](protocol.md) 和[验证记录](verification.md) 为准。

## 阶段

| 阶段 | 状态 | 工作范围 | 交付 |
| --- | --- | --- | --- |
| 0. 协议与环境验证 | 部分完成 | 固定 LocalSend v2.2 和官方 1.18.2 测试基线；准备隔离网络；验证 MyGo 的窗口、事件和文件选择能力 | 协议基线和 Windows 测试环境已完成；MyGo native 窗口/app/文件对话框/选择返回/接收 Accept/Reject/发送进度与取消已验证，桌面首页设备卡片发送、设置持久化、托盘与后台接收、官方 CLI 1.18.2 双向互通、GUI 1.19.0 双向互通也已验证，见 [MyGo spike](mygo-spike.md) 和[验证记录](verification.md)；跨平台待验证 |
| 1. 纯 Go 协议 MVP | 核心范围已完成 | 发现、HTTPS/TLS、上传协商、接收授权、流式传输、取消、失败清理、设备生命周期 | 可与官方客户端互传文件的 CLI；证据见[验证记录](verification.md)和[决策 0004](decisions/0004-s6-official-interop-scope.md) |
| 2. 桌面 MVP | 已发布 Pre-release | 设备列表、文件选择、接收确认、进度、取消、错误提示和基础设置 | Windows MyGo native 首页 MVP；0.1.0 Pre-release 安装包、托盘、后台接收、官方 CLI 1.18.2 和 GUI 1.19.0 双向互通已交付；跨平台未完成 |
| 3. 产品化 | 规划 | 多文件与并发控制、托盘生命周期加固、网络恢复、代码签名、自动更新和跨平台回归 | Windows 稳定版 / Linux 测试版本 |

## 阶段 1 的边界

阶段 1 的核心交付是“可与官方客户端互传文件的 CLI”。Windows 0.1.0 是未签名的 Pre-release，不是稳定版，也不是完整 LocalSend v2.2 兼容实现。以下项目暂缓：

- PIN 授权：当前接收端和发送端都不支持。
- 官方错误 Token / SHA-256 注入：Go 测试覆盖错误路径，官方客户端不会自然产生这些输入。
- Linux/macOS 实机、跨 VLAN/VPN 和完整防火墙矩阵：当前只在 Windows 11 x64 实机验证。
- 稳定发布支持、代码签名、自动更新和 Linux/macOS 桌面环境；托盘与后台接收已在 Windows Pre-release 交付。

暂缓项的结项依据见[决策 0004](decisions/0004-s6-official-interop-scope.md)；设备和离线的当前行为见[决策 0005](decisions/0005-device-liveness.md)。

## 桌面阶段现状

阶段 2 已在 Windows 发布 0.1.0 Pre-release：设备列表、文件选择、接收确认、进度/取消、设置、托盘和后台接收均已完成并验证。仍待验证：

- Linux/macOS 桌面环境。
- 代码签名、自动更新和干净用户/虚拟机安装。
- 目标官方 GUI 1.18.2 的完整互通。

Windows Pre-release 不等于跨平台或稳定版；这些项目仍属于阶段 3。MyGo 资料见 <https://mygo.egoist.dev/>。
