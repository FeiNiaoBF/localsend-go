# 0008 CLI 使用 -ask 进行逐次接收确认

- **状态：** 已接受
- **日期：** 2026-11-28
- **范围：** `cmd/cli` discover 接收模式
- **相关：** [接收说明](../transfer.md)、[验证记录](../verification.md)、[决策 0007](0007-receive-offer-contract.md)

## 背景

S12/S13 已提供 transfer 和 app 的逐次授权命令，但普通 CLI 仍只有默认拒绝和 `-accept` 自动接受。用户无法在终端看到 offer 并决定是否接收。

## 决定

- `-ask` 明确启用逐次确认，必须同时提供 `-receive-dir`。
- `-ask` 与 `-accept` 互斥，避免自动接受和人工确认同时生效。
- `-ask` 与 `-json` 互斥，避免交互提示混入机器输出。
- 收到 offered 后显示发送方、文件名和大小，读取 `y`/`n`：
  - `y`/`yes`：调用 app 接受，返回 200 + Token；
  - `n`/`no`/空行：调用 app 拒绝，返回 403；
  - EOF：拒绝待确认 offer，并对之后的 offer 自动拒绝；
  - 超时、发送方断开或服务关闭：由 app/transfer 的 offer 生命周期终止。
- 同一时间串行提示；多个 offer 排队，超时或取消的会话被移除。
- 默认拒绝和 `-accept` 自动接受的行为不变；不支持 PIN、部分接受或 UI。

## 替代方案

| 方案 | 未采用的原因 |
| --- | --- |
| 维持 `-accept`/默认拒绝，等待 UI | CLI 是当前交付界面，ask 已可用但没有入口 |
| 用环境变量隐式开启 ask | 不可见、容易误配置；显式 flag 更清楚 |
| 在 `-json` 中同时输出提示 | 破坏机器可读输出；当前直接拒绝组合 |
| 每个 offer 起独立并发提示 | stdin 只有一个，容易交错；串行队列更简单 |

## 后果

- `-ask` 会阻塞 stdin 读取；非交互 stdin/EOF 会自动拒绝。
- 多个待确认 offer 只显示一个当前提示，其余排队；超时后自动移除。
- 终端 UI 仍不是桌面 UI；窗口、拖放、托盘和 MyGo 页面未实现。
- 官方客户端在 offer 等待期间的行为仍需单独互通验证。

## 证据

- `cmd/cli/ask.go`：提示循环、输入解析、队列和 EOF 处理。
- `cmd/cli/main.go`：flag 校验和 app 配置。
- `cmd/cli/ask_test.go`：accept、reject、EOF 和 flag 测试。
