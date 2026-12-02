# 架构说明

**范围：** 当前 Go CLI 实现与 build-tagged MyGo native 桌面 MVP 首页；产品化桌面 UI 仍在计划中。
**读者：** 需要修改核心、接入 UI 或判断模块边界的人。

## 1. 结论

程序是单进程应用。`internal/app` 是组合根，拥有 HTTP server、设备发现、文件接收和它们共享的生命周期；`internal/protocol/v2` 只定义 wire 类型和字段校验；`internal/security` 定义身份与 TLS 信任策略。桌面首页通过 `app` 暴露的命令和事件工作，不直接依赖发现、传输或协议包。

当前没有传输抽象层、依赖注入框架或事件总线：标准库 `net/http`、`net` 和显式构造函数已经足够，新增抽象需要具体需求。

## 2. 模块与依赖

```mermaid
flowchart LR
  CLI[cmd/cli] --> APP[internal/app]
  APP --> DISC[internal/discovery]
  APP --> XFER[internal/transfer]
  APP --> HTTP[internal/httpserver]
  APP --> SEC[internal/security]
  DISC --> PROTO[internal/protocol/v2]
  XFER --> PROTO
  DISC --> SEC
  XFER --> SEC
  UI[cmd/desktop（MyGo MVP）] -. 命令与事件 .-> APP
```

| 包 | 职责 | 不负责 |
| --- | --- | --- |
| `cmd/cli` | 解析参数、启动 app、打印设备与发送事件 | 协议细节、会话生命周期 |
| `cmd/desktop` | MyGo native 桌面首页；文件选择、设备列表、发送进度/取消、接收确认和设置 | 协议细节、传输状态持久化、直接依赖功能包 |
| `internal/app` | 组合身份、监听端口、路由、启动与关停；对外提供发现、发送入口 | wire 校验、文件写入策略 |
| `internal/discovery` | 组播 socket、公告、注册客户端与服务端、设备表和过期/Removed 事件 | 上传会话、文件落盘 |
| `internal/transfer` | 接收会话、Token、临时文件、校验、清理；发送端目标预检与上传 | 发现、TLS 身份生成 |
| `internal/httpserver` | TCP 监听、TLS 包装、连接限制、HTTP 生命周期 | 路由内容、业务授权 |
| `internal/security` | 自签名身份生成/加载、指纹、TLS 策略、证书校验 | 设备表、传输状态 |
| `internal/protocol/v2` | v2.2 wire 类型、JSON 解码和字段约束 | 网络、文件系统、UI |

依赖方向是单向的：`CLI → app → 功能包 → protocol/security`。`protocol/v2` 和 `security` 只依赖标准库，不反向导入功能包。

当前架构图（HTML）：

- [当前组件架构](architecture-current.html)：CLI、cmd/desktop、app、功能包和共享叶子。
- [接收授权时序](sequence-receive-approval.html)：prepare → offered → accept/reject → Token → upload。
- [包依赖图](dependency-graph.html)：编译期 import、fan-in、没有循环。

外部依赖只有两个，都用于发现层的网络控制：`golang.org/x/net/ipv4` 设置 `IP_MULTICAST_IF` 并按网卡加入组播（标准库没有直接暴露这些操作）；`golang.org/x/sys/unix` 只在 Linux 上设置 `SO_REUSEPORT`。两者均为 BSD 许可。

## 3. 启动与关停

`app.New` 按顺序完成：

1. 校验配置；接收开启时必须有接收目录，`-accept` 必须有 `-receive-dir`。
2. 加载或生成自签名身份。
3. 绑定 HTTP(S) listener；`-port 0` 时由操作系统选择实际端口。
4. 用实际端口构造 discovery，并注册 `register` / `info` 路由。
5. 配置接收目录时构造 transfer，并注册上传路由。

先绑定端口再构造 discovery，是为了让公告里的端口就是实际监听端口，而不是配置里的期望值。

`app.Run` 同时启动 HTTP server、discovery 和可选的 transfer，等待任一组件失败或 context 取消。关停顺序固定为：

1. 停止 discovery，不再产生新的注册请求。
2. 停止 transfer，取消会话并删除未完成的临时文件。
3. 停止 HTTP server，关闭 listener。

这个顺序保证在停止接收新请求之前，未完成的文件已经清理；如果先关 listener，在途上传的错误路径和清理行为会变得不可预测。`Close` 用于 `Run` 尚未启动的场景，先关闭 transfer，再释放 listener。

## 4. 状态归属

- **设备状态**由 `discovery.Store` 持有：以 fingerprint 为键，合并多地址，`confirmed` 表示至少一次 HTTP(S) 注册成功。设备只在进程生命周期内保留，并由 `DeviceTTL` 过期移除。
- **接收会话**由 `transfer.Service` 持有：会话 ID、发送方键、每文件 Token、临时文件路径、offer 决策和完成状态。失败、取消、拒绝、超时、过期和进程退出都会走向清理。接收事件通过 `transfer.ReceiveEvents()` 提供，完整状态通过 `transfer.Sessions()` 提供；app 暴露 `AcceptTransfer`、`RejectTransfer`、`CancelReceive` 和这两个读模型，不另存一份接收状态。
- **发送状态**由 `transfer.Sender` 在单次 `Send` 调用内维护，并通过 `SendEvent` 同步回调；返回的 `SendResult` 记录每个文件的结果。
- **app** 只持有组合关系和生命周期，不额外维护一份业务状态。桌面 UI 使用 `app.NewUI` 的窄配置入口，只通过 app 的命令、事件和快照工作；`cmd/desktop` 的依赖门禁测试确保它不直接导入 discovery、transfer、security 或 protocol。
- **CLI** 负责把事件格式化为文本或 JSON；它不参与协议判定。

失败、取消和拒绝授权是终态；迟到的进度或完成事件不能把终态改回进行中。状态转换由核心负责；UI 接入时应发送命令并观察事件，不应直接修改会话或设备表。

## 5. 信任边界

- HTTPS 服务端使用 `tls.RequireAnyClientCert`：要求客户端证书，但不建立 CA 信任链。处理器再校验证书当前有效且自签名。
- 发现的客户端是受控 TOFU：接受当前有效、自签名的对端证书并记录 SHA-256；该策略只用于注册交换。
- 发送端的文件传输使用固定指纹：证书有效、自签名且 SHA-256 匹配才继续；不匹配不会降级为 TOFU 或 HTTP。
- HTTP 模式没有证书，`fingerprint` 是自报值。Token 和 IP 绑定只防止误用，不防止局域网内主动攻击。
- 接收默认关闭；`-receive-dir` 开启上传路由，`-accept` 才授予写入。

具体取舍见[决策记录](decisions/README.md)：TLS 信任边界、接收发布顺序和接收授权默认值。

## 6. 当前边界

- `cmd/desktop` 是 `mygo` build tag 下的 Windows 桌面首页 MVP；主窗口关闭后隐藏到系统托盘，托盘菜单可打开或退出，隐藏期间接收服务继续运行。安装包、跨平台实机和正式产品化仍未实现。设置写入本地配置，需重启应用生效。
- 没有持久化设备表、历史记录或收藏设备。
- 没有 PIN、部分接受、断点续传、并行发送；桌面首页已消费接收 offer 和发送进度事件，CLI 仍不消费进度事件。
- 没有网络变化监听；切换 Wi-Fi、VPN 或休眠恢复后需要重启进程。
- 官方 LocalSend 1.18.2 的核心互通已验证；PIN、官方错误注入、Linux/macOS 实机和跨 VLAN/VPN 仍未验证。

## 7. 相关文档

- [协议契约](protocol.md)：端点、字段、状态码和偏差。
- [设备发现实现说明](discovery.md)
- [文件接收实现说明](transfer.md)
- [文件发送实现说明](send.md)
- [验证记录](verification.md)
