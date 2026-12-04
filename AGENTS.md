# AGENTS.md

Repository-specific rules for coding agents. Humans start at [README.md](README.md). Never describe roadmap items as current behavior, and never claim a command, test result, or official-client check you did not run.

## Checks

```powershell
gofmt -l .
go vet ./...
go test ./... -count=1
go build ./...
go build -tags mygo ./cmd/desktop
go test -tags mygo ./cmd/desktop -count=1
```

`.github/workflows/ci.yml` is authoritative and adds cross-builds and the Windows GUI PE-subsystem check. `go test ./...` alone neither builds nor tests `cmd/desktop` (build tag). Run the cross-builds and the GUI build when you change platform-specific code, flags, or startup.

Guards in `internal/repo` (package graph, dependency allowlist, doc links, doc language) and `internal/app/ui_imports_test.go` (desktop import gate) turn prose rules into failures. Add a check there instead of a new paragraph. Behavior pins live in the package tests: temp-file publish, streamed bodies, terminal transfer states, receive defaults, TLS pinning.

## Boundaries

- **Ask first:** a new dependency, TLS trust changes, receive authorization defaults, protocol wire behavior, public CLI flags, deleting or renaming docs.
- **Never:** disable TLS verification globally; publish an unverified receive file; commit `bin/`; present `docs/archive/` as current behavior.
- **Cleanup:** delete only artifacts you created, by explicit path. Never wipe `%TEMP%`, home, or shared folders with broad globs.

## Design constraints the tests do not fully cover

- Stream file data with `io.Reader`/`io.Copy`; never buffer a whole file in memory. Bound work with `context.Context`.
- Receive into `.localsend-*.part` inside the receive directory, verify, then `rename`. Clean up on rejection, failure, cancellation, and expiry.
- Transfer state is terminal once failed, cancelled, or rejected. The core owns it; the UI sends commands and reads `Events()`/`ReceiveEvents()` plus authoritative snapshots. No event bus.
- Discovery success proves multicast/register reachability only. Do not add legacy subnet scanning or IPv6 multicast without an explicit decision.

## Docs and Git

Wire contract: [docs/protocol.md](docs/protocol.md). Boundaries, lifecycle, trust: [docs/architecture.md](docs/architecture.md). Feature behavior: [discovery](docs/discovery.md), [receive](docs/transfer.md), [send](docs/send.md). Decisions: [docs/decisions/README.md](docs/decisions/README.md). Full map: README.

Write docs in Chinese; keep identifiers, commands, protocol names, and paths in English. Keep one authoritative location per fact. Commits: `type(scope): summary`. Preserve the Apache-2.0 notices in `LICENSE` and `COPYRIGHT`.
