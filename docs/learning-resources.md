# 学习资料地图

**日期：** 2026-11-28  
**范围：** 为理解 `localsend-go` 需要补的 Go、网络、错误处理、TLS、并发、文件安全和架构知识。
**性质：** 导读和外部资料索引，不是协议契约；项目行为以代码和正式文档为准。

先读项目内的 [从零走一遍（HTML）](from-zero.html)、[架构说明](architecture.md)、[协议契约](protocol.md) 和 [接收说明](transfer.md)。外部资料用来补概念，不替代项目证据。

## 1. 知识分类

| # | 知识块 | 在这个项目里要回答什么 | 项目入口 | 优先级 |
| --- | --- | --- | --- | --- |
| 1 | Go 基础与项目入口 | `main` 怎么启动？`struct`、`error`、`goroutine`、`context` 是什么？ | `cmd/cli/main.go`、`internal/app/app.go` | 必学 |
| 2 | 网络基础 | IP、端口、TCP、UDP、HTTP、HTTPS 分别是什么？ | `internal/httpserver`、`internal/protocol/v2` | 必学 |
| 3 | UDP 组播与发现 | 为什么用 `224.0.0.167:53317`？为什么要加入网卡？为什么 UDP 后还要 HTTP 注册？ | `internal/discovery/multicast.go`、`service.go`、`store.go` | 必学 |
| 4 | HTTP 接收与上传协议 | `prepare-upload`、`upload`、`cancel` 怎么协作？Token 和 session 是什么？ | `internal/transfer/handlers.go`、`internal/protocol/v2/transfer.go` | 必学 |
| 5 | TLS、证书与信任 | 自签名证书、指纹、TOFU、pinning 分别解决什么？ | `internal/security` | 重要 |
| 6 | 并发、取消与状态 | 为什么有 `session.mu`、`eventMu`、`context`、事件 channel？ | `internal/transfer/session.go`、`events.go`、`internal/app/app.go` | 重要 |
| 7 | 文件 I/O 与完整性 | 为什么先写临时文件？SHA-256、`fsync`、`rename` 各做什么？ | `internal/transfer/handlers.go` | 必学 |
| 8 | 架构与生命周期 | 为什么有 `app.go`？谁负责启动、关停和依赖组装？ | `internal/app/app.go`、[架构说明](architecture.md) | 重要 |
| 9 | 错误处理与错误链 | `%w`、`errors.Is`、`errors.As`、哨兵错误和边界映射怎么用？ | `internal/transfer/handlers.go`、`internal/transfer/send.go`、`internal/app/receive.go` | 必学 |
| 10 | 测试、调试与抓包 | 怎么验证协议路径和并发行为？ | `*_test.go`、`httptest`、Wireshark | 实践 |
| 11 | LocalSend 协议与未来 UI | 协议 v2.2 的边界在哪？CLI `-ask` 如何消费 app offer？ | [协议契约](protocol.md)、[决策 0007](decisions/0007-receive-offer-contract.md) | 后补 |

## 2. 为什么有 app.go

Go 不要求每个项目都有 `app.go`。这个项目使用 **Composition Root（组合根）**：

```text
cmd/cli/main.go      只解析参数、调用 app
internal/app/app.go  创建身份、监听器、discovery、transfer，注册路由，管启动和关停
internal/transfer    只做文件协议和会话
```

这样做的原因：

1. CLI 和未来的 UI 可以复用同一套核心。
2. 依赖方向固定为 `cmd/cli → app → 功能包 → protocol/security`。
3. 启动、关停和资源释放只有一个负责人。
4. `app.New` 可以单独构造和测试，不需要启动真实终端。

如果把这些逻辑放进 `main.go`，项目会变成命令行脚本；放进 `transfer`，会造成反向依赖或循环依赖。

## 3. 最小资料包

先看这九个链接，其他按需查：

1. [Go 语言之旅（中文）](https://tour.go-zh.org/)
2. [Effective Go](https://go.dev/doc/effective_go)
3. [Beej's Guide to Network Programming](https://beej.us/guide/bgnet/)
4. [MDN HTTP](https://developer.mozilla.org/en-US/docs/Web/HTTP)
5. [Go `net/http` 文档](https://pkg.go.dev/net/http)
6. [Go Blog: Context](https://go.dev/blog/context)
7. [Go Race Detector](https://go.dev/blog/race-detector)
8. [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors)
9. [LocalSend Protocol 仓库](https://github.com/localsend/protocol)

## 4. 按分类的资料

### Go 基础

- [Go 语言之旅（中文）](https://tour.go-zh.org/)：交互式入门。
- [Effective Go](https://go.dev/doc/effective_go)：Go 的惯用写法。
- [Go by Example](https://gobyexample.com/)：按主题查小例子。
- [Learn Go with Tests](https://quii.gitbook.io/learn-go-with-tests)：用测试学 Go，和本项目测试风格接近。
- [Go 官方文档](https://go.dev/doc/)：标准库和工具入口。
- [Go 语言设计与实现](https://draven.co/golang/)：偏运行时和编译器，适合后补，不适合作为第一本。

### 网络基础

- [Beej's Guide to Network Programming](https://beej.us/guide/bgnet/)：C 示例，但 TCP/UDP/socket 概念清楚。
- [Practical Networking: Networking Fundamentals](https://www.youtube.com/playlist?list=PLIFyRwBY_4bRLmKfP1KnZA6rZbRHtxmXi)：视频入门。
- [图解网络 — 小林coding](https://www.xiaolincoding.com/network)：中文、图解多，适合查 TCP/UDP/HTTP。
- [Julia Evans 的网络文章](https://jvns.ca/)：概念讲解轻松；她的 [Networking! ACK! zine](https://wizardzines.com/zines/networking/) 是付费资料。
- [MDN HTTP](https://developer.mozilla.org/en-US/docs/Web/HTTP)：请求、响应、状态码。
- *Computer Networking: A Top-Down Approach*（Kurose & Ross）：系统补基础，不必一开始读完。

### UDP、组播与发现

- [Go `net` 包文档](https://pkg.go.dev/net)：`ListenMulticastUDP`、`UDPAddr`、`JoinGroup`。
- [`golang.org/x/net/ipv4`](https://pkg.go.dev/golang.org/x/net/ipv4)：项目里多网卡加入组播、TTL 和接口控制的来源。
- [Cisco: IP Multicast Routing 指南](https://www.cisco.com/c/en/us/td/docs/switches/lan/c9000/multicast/multicast-configuration-guide/ip-multicast-routing.html)：组播组、IGMP、TTL 的网络侧。
- [Juniper: Multicast Primer](https://www.juniper.net/documentation/en_US/day-one-books/topics/topic-map/multicast-primer.html)：二层/三层组播差异。
- [Wireshark IPv4 Multicast 实验](https://en.wikiversity.org/wiki/Wireshark/IPv4_multicast)：跟着抓一次组播包。
- [Wireshark](https://www.wireshark.org/)：抓包工具。

抓包过滤器可以试：

```text
udp.port == 53317
ip.dst == 224.0.0.167
```

### HTTP 与上传协议

- [MDN HTTP 状态码](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Status)
- [Go `net/http`](https://pkg.go.dev/net/http)
- [Go `httptest`](https://pkg.go.dev/net/http/httptest)：项目测试大量使用。
- [LocalSend Protocol](https://github.com/localsend/protocol)：先看 v2 的 `prepare-upload`、`upload`、`cancel`。
- [LocalSend v1.18.2 v2 server](https://github.com/localsend/localsend/blob/v1.18.2/packages/core/src/http/server/v2.rs)：看 prepare 如何进入 `decision_tx`；只读参考，不复制代码。
- [RFC 9110: HTTP Semantics](https://www.rfc-editor.org/rfc/rfc9110)：需要精确语义时查，不建议从头读。

### TLS、证书与信任

- [Go `crypto/tls`](https://pkg.go.dev/crypto/tls)
- [Go `crypto/x509`](https://pkg.go.dev/crypto/x509)
- [Cloudflare: What is TLS?](https://www.cloudflare.com/learning/ssl/transport-layer-security-tls/)
- [OWASP TLS Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Transport_Layer_Security_Cheat_Sheet)
- [OWASP Certificate Pinning](https://cheatsheetseries.owasp.org/cheatsheets/Pinning_Cheat_Sheet.html)
- [Go Security Best Practices](https://go.dev/doc/security/best-practices)

重点理解：

- 自签名证书没有公共 CA 信任链。
- 指纹是证书的 SHA-256。
- 发现阶段是 TOFU。
- 发送阶段必须 pin 指纹。
- HTTP 模式没有身份；Token 和 IP 绑定不能防主动攻击。

### 并发、取消与状态

- [Go Blog: Context](https://go.dev/blog/context)
- [Contexts and structs](https://go.dev/blog/context-and-structs)
- [Go Blog: Pipelines and cancellation](https://go.dev/blog/pipelines)
- [Go Wiki: LearnConcurrency](https://go.dev/wiki/LearnConcurrency)
- [Go Race Detector](https://go.dev/blog/race-detector)
- [Concurrency is not Parallelism — Rob Pike](https://go.dev/blog/waza-talk)
- [Go Concurrency Patterns — Rob Pike](https://go.dev/talks/2012/concurrency.slide)
- [Visualizing Concurrency in Go](https://divan.dev/posts/go_concurrency_visualize)
- [testing/synctest](https://go.dev/blog/synctest)：测试并发代码。

对应项目：`session.mu`、`eventMu`、`context`、`ReceiveEvents()`。先理解“取消和终态只能有一个赢家”，再理解锁。

### 文件 I/O 与完整性

- [Go `os`](https://pkg.go.dev/os)
- [Go `io`](https://pkg.go.dev/io)
- [Go `crypto/sha256`](https://pkg.go.dev/crypto/sha256)
- [Create a file atomically in Go](https://alexwlchan.net/notes/2026/go-atomicfile/)
- [Atomically writing files in Go — Michael Stapelberg](https://michael.stapelberg.ch/posts/2017-01-28-golang_atomically_writing/)
- [google/renameio](https://github.com/google/renameio)：读它的模式，不需要给项目加依赖。

对应项目：`os.CreateTemp`、`io.Copy`、`sha256`、`fsync`、`os.Rename`、临时文件清理。

### 架构、生命周期与关停

- [Composition Root — Mark Seemann](https://blog.ploeh.dk/2011/07/28/CompositionRoot)
- [Organizing Go Code — Go Blog](https://go.dev/blog/organizing-go-code)
- [Organizing a Go module — 官方](https://go.dev/doc/modules/layout)
- [Practical Go — Dave Cheney](https://dave.cheney.net/practical-go)
- [Avoid package names like base, util, or common](https://dave.cheney.net/2019/01/08/avoid-package-names-like-base-util-or-common)
- [Graceful Shutdown in Go: Practical Patterns](https://victoriametrics.com/blog/go-graceful-shutdown)
- [Go `http.Server.Shutdown`](https://pkg.go.dev/net/http#Server.Shutdown)

`Standard Package Layout`（Ben Johnson）和 `Packages as layers` 可以读思想，但它们是 2016 年后的个人观点，不是 Go 官方布局规范。不要为了套目录而重构。

### 错误处理与错误链

Go 没有异常。错误是值，函数逐层返回 `error`；中间层用 `%w` 包装上下文，上层用 `errors.Is` / `errors.As` 分类，最后在 HTTP 或 CLI 边界映射成状态码和用户消息。

关键术语：

- **错误传播（error propagation）**：底层返回，调用方显式 `return`，不是自动抛出。
- **错误包装（error wrapping）**：`fmt.Errorf("operation: %w", err)`，保留错误链。
- **哨兵错误（sentinel error）**：固定的包级错误值，用 `errors.Is` 判断。
- **自定义错误类型**：带结构化字段，用 `errors.As` 取出。
- **错误边界**：handler 或 CLI 决定 4xx/5xx、用户消息和日志，不把内部细节直接暴露出去。

项目例子：

- `internal/transfer/handlers.go`：`errors.Is(err, errSessionActive)` 映射为 `409`，`errTooManySessions` 映射为 `429`。
- `internal/transfer/send.go`：`*StatusError` 保存远端 HTTP 状态码；测试用 `errors.As` 取出。
- `internal/app/receive.go`：app 暴露 `ErrReceiveOfferNotFound` 等哨兵错误，UI 用 `errors.Is` 判断。
- `internal/discovery/multicast.go`、`internal/transfer/send.go`：`errors.Join` 合并多个网卡或地址的错误。
- `internal/security/identity.go`：`fmt.Errorf("load certificate pair: %w", err)` 给底层 I/O 错误加操作上下文。

注意：Go 的错误链不是调用栈。它记录“原因链”，不自动记录函数栈。

资料：

- [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors)：最重要的一篇。
- [Go `errors` 包文档](https://pkg.go.dev/errors)：`Is`、`As`、`Join`、`Unwrap`。
- [Errors are values](https://go.dev/blog/errors-are-values)：为什么错误是值。
- [Error handling and Go](https://go.dev/blog/error-handling-and-go)：基础模式。
- [Go Wiki: Error Values FAQ](https://go.dev/wiki/ErrorValueFAQ)：包装和比较的常见问题。
- [Google Go Style: Errors](https://google.github.io/styleguide/go/best-practices.html#errors)：`%w` 的工程边界。
- [Programming with errors — Peter Bourgon](https://peter.bourgon.org/blog/2019/09/11/programming-with-errors)：错误分类和 API 设计。
- [Don't just check errors, handle them gracefully](https://dave.cheney.net/2016/04/27/dont-just-check-errors-handle-them-gracefully)：设计思想，选看。

### 测试、调试与抓包

- [Go `testing`](https://pkg.go.dev/testing)
- [Go `httptest`](https://pkg.go.dev/net/http/httptest)
- [Go Race Detector](https://go.dev/blog/race-detector)
- [Learn Go with Tests](https://quii.gitbook.io/learn-go-with-tests)
- [Wireshark 初学者教程（视频）](https://www.youtube.com/watch?v=NdTu3bDTBbo)
- [Wireshark IPv4 Multicast 实验](https://en.wikiversity.org/wiki/Wireshark/IPv4_multicast)

### LocalSend 协议与项目边界

- [localsend/protocol](https://github.com/localsend/protocol)
- [项目协议契约](protocol.md)
- [项目架构说明](architecture.md)
- [S12 offer 决策记录](decisions/0007-receive-offer-contract.md)

官方源码用于参考行为，不用于复制代码。保持独立实现和许可证边界。

## 5. 建议顺序

1. **能运行、能读入口**：`docs/from-zero.html`、Go 语言之旅、`cmd/cli/main.go`、`app.New`。
2. **接收文件**：MDN HTTP、`handlePrepareUpload`、`handleUpload`、临时文件和 rename。
3. **错误处理**：`Working with Errors in Go 1.13`、`handlers.go` 里的 `errors.Is`、`send.go` 里的 `StatusError` 和 `errors.As`。
4. **网络发现**：Beej UDP 章节、Go `net`、`x/net/ipv4`、`multicast.go`、Wireshark。
5. **TLS 与并发**：`crypto/tls`、OWASP、Go Blog Context、Race Detector、`session.go`、`events.go`。
6. **架构与协议**：Composition Root、`docs/architecture.md`、LocalSend protocol、`docs/protocol.md`。
7. **后补**：`offer.go`、S12/S13 的接线状态、MyGo UI。

## 6. 搜索关键词

```text
Go UDP multicast x/net/ipv4 JoinGroup
Go ListenMulticastUDP multiple interfaces
Go httptest server client example
Go context cancel HTTP request
Go atomic write temp file rename fsync
Go TLS certificate pinning VerifyPeerCertificate
LocalSend protocol v2.2 prepare-upload
Wireshark filter udp port 53317
Go composition root package design
Go race detector concurrency test
Go error wrapping %w errors.Is errors.As
Go errors.Join sentinel error custom error type
```
