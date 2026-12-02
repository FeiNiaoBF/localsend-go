# MyGo 能力验证 spike

**日期：** 2026-11-29  
**环境：** Windows 11 x64，Go 1.27.3，MyGo v0.7.4  
**入口：** `cmd/desktop`（`//go:build mygo`，不进入普通 CLI 构建）；spike 通过 `app.NewUI` 启动，只导入 `internal/app`。
**后续状态：** 本页保留能力验证记录；`cmd/desktop` 已在该验证基础上重构为 MyGo native 桌面 MVP 首页。

**依赖版本：** 本页观察在 MyGo v0.7.4 下完成；2026-12-02 已升级到 v0.11.0，升级验证见[验证记录](verification.md) S0。

**后续状态（2026-12-03）：** S2 已在 Windows 实现并验证关闭到托盘、托盘打开/退出、隐藏时显示 ask offer 和后台接收；S3 已验证桌面与官方 LocalSend CLI 1.18.2、GUI 1.19.0 的双向收发；目标 1.18.2 GUI 未复测。本页表格保留旧 spike 记录。

## 结论

MyGo **native UI** 可以打开窗口、绘制 Go 定义的控件，打开系统文件选择对话框并接收返回路径，也完成了 `offered → Accept/Reject` 的接收确认，以及发送进度显示和 `Cancel send`。当前证据足以认为 native UI 是可行的阶段 2 方向；发现列表驱动发送、错误状态和跨平台仍需验证，托盘与后台接收已由 S2 补验。

## 运行

```powershell
go run -tags mygo ./cmd/desktop
```

普通 `go test ./...`、`go build ./...` 不包含该 spike；MyGo 依赖目前只在 `mygo` build tag 下使用。

## 已验证

| 能力 | 结果 | 证据 |
| --- | --- | --- |
| 原生窗口 | 通过 | Windows 打开 `MyGo Spike · LocalSend Go` 窗口，进程响应 |
| Go 状态驱动界面 | 通过 | 窗口显示 alias、app 端口、设备/文件/offer 区域 |
| `internal/app` 启动 | 通过 | spike 日志显示组播加入和 discovery 启动，窗口显示 app 端口 |
| 系统文件对话框 | 通过 | 点击 `Pick files…` 打开原生 OpenFile 对话框 |
| 文件选择返回值 | 通过 | 在对话框选择 `sample.txt` 后，窗口显示 `picked 1 file(s)`，`Selected files` 出现 `sample.txt` |
| 接收确认与上传 | 通过 | Go CLI sender 发起 offer；窗口显示发送方与文件，点击 `Accept` 后 app 日志记录 `Transfer accepted` 和 `File received`，sender 汇总 `uploaded=1 failed=0`；接收文件 20 bytes |
| Reject | 通过 | Go CLI sender 发起 offer；点击 `Reject` 后窗口显示 `receive rejected: rejected by receiver`，sender 收到 HTTP 403，接收目录没有最终文件 |
| 发送进度 | 通过 | 选择 32 GiB 文件，向 HTTP receiver 发送；窗口显示 `sending large32.bin (10283155456/34359738368 bytes)` 和进度条 |
| 发送取消 | 通过 | 上传中点击 `Cancel send`；窗口显示 `send cancelled`，receiver 的 `.part` 临时文件被移除，没有发布最终文件 |
| 窗口关闭取消 app（旧行为） | 已被 S2 取代 | S2 后关闭窗口隐藏到托盘，进程继续接收；见[验证记录](verification.md) S2 |
| 普通构建隔离 | 通过 | `go test ./...` 不编译带 `mygo` tag 的 spike |

## 未验证

- 本 spike 未验证发现列表驱动发送；桌面 MVP 已在 S16 通过设备卡片补测。
- 本 spike 只验证正常上传、进度和取消；发送失败/重试的完整 UI 矩阵仍未覆盖。
- 通知、全局快捷键；系统托盘已在 S2 后验证，见[验证记录](verification.md) S2。
- Linux/macOS native UI 实机。
- MyGo webview 模式；本次只验证 native UI。

## 观察与实现约束

- `mygo.App.WhenReady` 后才能创建窗口；窗口创建前不能调用桌面 API。
- `ui.View` 在主线程构建，后台事件更新状态后必须调用 `Window.Invalidate()`。
- `mygo.Dialog.Open` 是阻塞调用，按钮回调必须放到 goroutine，不能阻塞 UI 主线程。
- `internal/app` 可以通过 `app.NewUI` 在 MyGo 进程内启动；窗口退出时要 cancel app context。
- `cmd/desktop` 使用 build tag，避免把 MyGo/GPU/平台依赖带入普通 CLI 测试构建；依赖门禁测试要求它只导入 `internal/app`。
- 当前 spike 验证窗口、app 启动、文件选择返回、接收 Accept/Reject、发送进度和取消；托盘和后台接收已由 S2 验证；发现列表选择、错误状态和跨平台仍无证据，不能据此宣称完整桌面 MVP。
- 发送验证使用 `SPIKE_TARGET=http://127.0.0.1:53318` 指向一个 HTTP `discover -accept` receiver；该环境变量只是手工验证入口，不替代发现或正式 UI 目标选择。

## 下一步

1. 修复/验证发现列表到发送目标的 UI 路径，以及多设备和不可达目标错误。
2. 补充发送失败、重试、取消后的错误状态和多文件进度。
3. 继续验证通知、系统关机/Explorer 重启等托盘边界，并补充 Linux/macOS 实机。
4. 再评估 native UI 与 webview 的选择；当前 native UI 有明确可行性，但没有完成 UI 产品决策。
