# 更新日志

## 0.1.0

### 新增

- Windows 11 x64 的 MyGo native 桌面应用。
- 局域网设备发现、文件发送与接收、逐次接收确认、进度、取消和关闭到托盘后台接收。
- 桌面设置：设备别名、接收目录和接收批准策略。
- 核心测试与 Windows GUI 构建的 GitHub Actions 检查。

### 已知限制

- 只在 Windows 11 x64 验证；Linux 和 macOS 尚未实机测试。
- 安装包未签名，Windows SmartScreen 可能提示风险。
- 不包含 PIN、部分接受、并行上传、断点续传、自动更新或 CLI 安装包。
- 目标官方 LocalSend 1.18.2 GUI 未复测；官方 CLI 1.18.2 和 GUI 1.19.0 的互通已覆盖。
