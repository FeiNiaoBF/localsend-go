# MyGo 能力验证 spike

**日期：** 2026-11-29  
**环境：** Windows 11 x64，Go 1.27.3，MyGo v0.7.4  
**入口：** `cmd/desktop-spike`（`//go:build mygo`，不进入普通 CLI 构建）；spike 通过 `app.NewUI` 启动，只导入 `internal/app`。

## 结论

MyGo **native UI** 可以打开窗口、绘制 Go 定义的控件，并打开系统文件选择对话框；与 `internal/app` 的启动集成也可以运行。当前证据足以认为 native UI 是可行的阶段 2 方向，但文件选择返回值、接收确认、发送进度和托盘仍需逐项验证。

## 运行

```powershell
go run -tags mygo ./cmd/desktop-spike
```

普通 `go test ./...`、`go build ./...` 不包含该 spike；MyGo 依赖目前只在 `mygo` build tag 下使用。

## 已验证

| 能力 | 结果 | 证据 |
| --- | --- | --- |
| 原生窗口 | 通过 | Windows 打开 `MyGo Spike · LocalSend Go` 窗口，进程响应 |
| Go 状态驱动界面 | 通过 | 窗口显示 alias、app 端口、设备/文件/offer 区域 |
| `internal/app` 启动 | 通过 | spike 日志显示组播加入和 discovery 启动，窗口显示 app 端口 |
| 系统文件对话框 | 通过 | 点击 `Pick files…` 打开原生 OpenFile 对话框 |
| 窗口关闭取消 app | 代码路径存在 | `OnWillQuit` 调用 context cancel |
| 普通构建隔离 | 通过 | `go test ./...` 不编译带 `mygo` tag 的 spike |

## 未验证

- 文件对话框选中后返回路径、界面更新和后续发送（本次自动点击/键盘输入没有完成选择）。
- 实际 offered → Accept/Reject → upload 的 UI 流程；代码入口已编译，但没有真实 offer。
- 发送进度显示、取消按钮和错误状态。
- 系统托盘、通知、全局快捷键。
- Linux/macOS native UI 实机。
- MyGo webview 模式；本次只验证 native UI。

## 观察与实现约束

- `mygo.App.WhenReady` 后才能创建窗口；窗口创建前不能调用桌面 API。
- `ui.View` 在主线程构建，后台事件更新状态后必须调用 `Window.Invalidate()`。
- `mygo.Dialog.Open` 是阻塞调用，按钮回调必须放到 goroutine，不能阻塞 UI 主线程。
- `internal/app` 可以通过 `app.NewUI` 在 MyGo 进程内启动；窗口退出时要 cancel app context。
- `cmd/desktop-spike` 使用 build tag，避免把 MyGo/GPU/平台依赖带入普通 CLI 测试构建；依赖门禁测试要求它只导入 `internal/app`。
- 当前 spike 只验证窗口、app 启动和文件对话框打开；不能据此宣称完整桌面 MVP。

## 下一步

1. 手工点击文件对话框，确认返回值、`Selected files` 更新和 `Window.Invalidate` 重绘。
2. 从另一客户端或测试 HTTP 请求制造 offered，验证 Accept/Reject 按钮和上传。
3. 加入发送进度/取消，验证 MyGo 事件到 UI 的更新。
4. 再评估 native UI 与 webview 的选择；当前 native UI 有明确可行性，但没有完成 UI 产品决策。
