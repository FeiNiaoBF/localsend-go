# AGENTS.md

先读 [README.md](README.md)：项目入口、状态、命令。线路契约：[docs/protocol.md](docs/protocol.md)。边界、生命周期、信任：[docs/architecture.md](docs/architecture.md)。

改代码之前先读 [LESSONS.md](LESSONS.md)：最近的改动踩过什么坑，哪条规则本该拦住它。在一个版本复盘之前这份文件是空的，不要编造条目。

issue 记在 GitHub。用 `gh issue list --state open` 取活。只有当一条 issue 的 “Acceptance, agent-verifiable” 全部通过时才能关闭，并在评论里写明跑了哪些命令。那一栏为空，就不是 agent 能关的 issue。

流程约定见 [docs/workflow.md](docs/workflow.md)，标签约定见 [.github/labels.md](.github/labels.md)，UI 改动先看 [.agents/skills/file-issue/SKILL.md](.agents/skills/file-issue/SKILL.md)。

改 TLS 信任、接收授权默认值、协议 wire 行为、公开 CLI 标志，或新增依赖之前先问。不要声称跑过没跑的检查，也不要把路线图上的东西当成现有行为。只删除自己产生的文件，明确到路径。

`go test ./...` 不构建也不测试带 build tag 的 desktop 包，还要跑 `go build -tags mygo ./cmd/desktop` 和 `go test -tags mygo ./cmd/desktop -count=1`。CI（`.github/workflows/ci.yml`）是权威。守卫测试在 `internal/repo`，新增约束写成那里的检查，不要只在文档里加一段话。

文档写中文，提交信息用 `type(scope): summary`。
