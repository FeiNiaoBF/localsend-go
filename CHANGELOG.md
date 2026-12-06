# 更新日志

格式参考 [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/spec/v2.0.0.html)。

改动先写进 `[Unreleased]`，发版时把它变成新的版本号并补上日期。

## [Unreleased]

### Added

### Changed

### Fixed

### Removed

## [0.1.0] - 2026-12-05

### Added

- Windows 11 x64 的 MyGo native 桌面应用。
- 局域网设备发现、文件发送与接收、逐次接收确认、进度、取消和关闭到托盘后台接收。
- 桌面设置：设备别名、接收目录和接收批准策略。
- 核心测试与 Windows GUI 构建的 GitHub Actions 检查。

### Known limitations

- 只在 Windows 11 x64 验证；Linux 和 macOS 尚未实机测试。
- 安装包未签名，Windows SmartScreen 可能提示风险。
- 不包含 PIN、部分接受、并行上传、断点续传、自动更新或 CLI 安装包。
- 目标官方 LocalSend 1.18.2 GUI 未复测；官方 CLI 1.18.2 和 GUI 1.19.0 的互通已覆盖。
