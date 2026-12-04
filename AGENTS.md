# AGENTS.md

Read [README.md](README.md) first: project entry, status, commands. Wire contract: [docs/protocol.md](docs/protocol.md). Boundaries, lifecycle, trust: [docs/architecture.md](docs/architecture.md).

Ask before changing TLS trust, receive authorization defaults, protocol wire behavior, public CLI flags, or adding a dependency. Never claim a check you did not run, and never present roadmap items as current behavior. Delete only artifacts you created, by explicit path.

`go test ./...` does not build or test the build-tagged desktop package; also run `go build -tags mygo ./cmd/desktop` and `go test -tags mygo ./cmd/desktop -count=1`. CI (`.github/workflows/ci.yml`) is authoritative. Guards live in `internal/repo`; add a check there instead of a new paragraph.

Docs are Chinese; commits are `type(scope): summary`.
