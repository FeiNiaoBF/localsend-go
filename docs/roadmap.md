# 路线图

**状态：** 规划，不是发布承诺。  
**当前交付：** 阶段 1 协议 MVP 的可运行源码版本；没有安装包或桌面 UI。

本文只记录后续工作方向。阶段范围、顺序和时间可能调整；具体能力以 [README.md](../README.md)、[协议契约](protocol.md) 和[验证记录](verification.md) 为准。

## 阶段

| 阶段 | 状态 | 工作范围 | 交付 |
| --- | --- | --- | --- |
| 0. 协议与环境验证 | 部分完成 | 固定 LocalSend v2.2 和官方 1.18.2 测试基线；准备隔离网络；验证 MyGo 的窗口、事件和文件选择能力 | 协议基线和 Windows 测试环境已完成；MyGo native 窗口/app/文件对话框 spike 已完成，见 [MyGo spike](mygo-spike.md)；选择返回、接收确认和进度待验证 |
| 1. 纯 Go 协议 MVP | 核心范围已完成 | 发现、HTTPS/TLS、上传协商、接收授权、流式传输、取消、失败清理、设备生命周期 | 可与官方客户端互传文件的 CLI；证据见[验证记录](verification.md)和[决策 0004](decisions/0004-s6-official-interop-scope.md) |
| 2. 桌面 MVP | 规划 | 设备列表、文件选择、接收确认、进度、取消和错误提示 | MyGo 原型；开始前先验证 MyGo 能力 |
| 3. 产品化 | 规划 | 多文件与并发控制、托盘和后台生命周期、网络恢复、安装包和跨平台回归 | Windows / Linux 测试版本 |

## 阶段 1 的边界

阶段 1 的核心交付是“可与官方客户端互传文件的 CLI”，不是完整 LocalSend v2.2 兼容实现，也不是面向普通用户的发布版。以下项目暂缓：

- PIN 授权：当前接收端和发送端都不支持。
- 官方错误 Token / SHA-256 注入：Go 测试覆盖错误路径，官方客户端不会自然产生这些输入。
- Linux/macOS 实机、跨 VLAN/VPN 和完整防火墙矩阵：当前只在 Windows 11 x64 实机验证。
- 桌面 UI、安装包、自动更新、系统托盘和发布支持。

暂缓项的结项依据见[决策 0004](decisions/0004-s6-official-interop-scope.md)；设备和离线的当前行为见[决策 0005](decisions/0005-device-liveness.md)。

## 桌面阶段的前置条件

阶段 2 开始前，先验证 MyGo 能否满足以下能力：

- 设备列表和状态更新，包括 `discovered`、`updated`、`removed`。
- 文件选择、接收确认、进度和取消。
- 系统托盘、后台生命周期和目标 Linux 桌面环境。

这些能力目前没有验证结论，不能写进阶段 1 的已完成范围。MyGo 资料见 <https://mygo.egoist.dev/>。
