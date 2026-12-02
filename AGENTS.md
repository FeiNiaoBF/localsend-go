# AGENTS.md

Instructions for coding agents working in this repository. Humans should start at [README.md](README.md). Keep this file focused on repository-specific facts, invariants, and boundaries that the code does not make obvious.

## Project state

- Go module `localsend-go`; the Go version is pinned in `go.mod`.
- Current deliverable: stage 1 protocol core and CLI (`cmd/cli`), plus the stage 2 Windows MyGo native desktop homepage MVP (`cmd/desktop`, `-tags mygo`), as runnable source. There is no installer or production desktop UI.
- Implemented: LocalSend v2.2 discovery, file receive/send, per-transfer offer authorization (`-ask` and the desktop modal), desktop file selection, device cards, send progress/cancel, persisted desktop settings (`desktop.json`), close-to-tray background receiving, and desktop interop with official LocalSend CLI 1.18.2 and GUI 1.19.0.
- Target official client: LocalSend 1.18.2. Core and desktop CLI interoperability is verified, as is desktop GUI interop with 1.19.0; the target 1.18.2 GUI was not re-tested. PIN, official error injection, partial accept, parallel send, Linux/macOS native runtime, and cross-VLAN/VPN are not covered.
- Status and gaps: [README.md](README.md) and [docs/verification.md](docs/verification.md). Plans: [docs/roadmap.md](docs/roadmap.md).

Do not describe roadmap items as current behavior. Do not invent commands, test results, protocol behavior, or compatibility claims.

## Hard boundaries

- **Always:** keep changes scoped; preserve unrelated user changes; validate untrusted input at protocol boundaries; run the required checks; review the full diff.
- **Ask first:** adding a third-party dependency; changing TLS trust, receive authorization defaults, protocol behavior, or public CLI flags; deleting or renaming documents; adding generated assets or new tooling.
- **Never:** disable TLS verification globally; publish an unverified receive file; claim a command, test count, or official-client check was run unless it was; commit secrets or `bin/` artifacts; rewrite `docs/archive/` to look like current behavior.
- **Cleanup safety:** delete only artifacts created by the current task, using explicit paths. Never clean `%TEMP%`, home directories, or shared folders with broad globs or `Get-ChildItem -Include`.

## Source of truth

| Topic | Authoritative document |
| --- | --- |
| Project entry, status, quick start | [README.md](README.md) |
| Wire contract, status codes, deviations | [docs/protocol.md](docs/protocol.md) |
| Module boundaries, lifecycle, trust | [docs/architecture.md](docs/architecture.md) |
| Discovery / receive / send details | [docs/discovery.md](docs/discovery.md), [docs/transfer.md](docs/transfer.md), [docs/send.md](docs/send.md) |
| Commands, results, known gaps | [docs/verification.md](docs/verification.md) |
| Planned stages, not current behavior | [docs/roadmap.md](docs/roadmap.md) |
| Architecture decisions | [docs/decisions/README.md](docs/decisions/README.md) |

Link to these documents; do not duplicate their tables, test counts, or limits elsewhere.

## Architecture and desktop UI

```text
cmd/cli ─────┐
             ├─→ internal/app ─→ discovery / transfer / httpserver → protocol/v2 & security
cmd/desktop ─┘
```

- `internal/app` is the composition root and the only UI port (`app.NewUI`). `internal/protocol/v2` and `internal/security` must not import feature packages or UI code.
- The `cmd/desktop` import-gate test enforces that its only `localsend-go/internal/...` import is `internal/app`. Keep its other imports to MyGo and the standard library.
- Desktop state follows notifications plus authoritative snapshots: `Events()` and `ReceiveEvents()` invalidate the UI; read state from `app.Devices()` and `app.Sessions()`. Do not add an event bus.
- Each desktop send owns a `context.CancelFunc`; cancellation must go through that context. Do not add blocking network or long disk I/O to the render path; move slow work into goroutines.
- Prefer the standard library. Dependencies are `golang.org/x/net/ipv4`, `golang.org/x/sys/unix`, and MyGo behind `-tags mygo`. Do not split packages, add DI frameworks, or add abstractions without a concrete feature need.

## Protocol and security invariants

- Pin LocalSend v2.2; record deliberate deviations in `docs/protocol.md`.
- Stream files with `io.Reader` / `io.Copy` and bound operations with `context.Context`; never buffer whole files in memory.
- Discovery uses scoped TOFU; transfers pin the peer certificate SHA-256. HTTP mode has no identity and must stay explicitly unauthenticated.
- Receive into a temp file inside the receive directory, verify size and optional SHA-256, then publish with `rename`. Remove incomplete files on rejection, failure, cancellation, or expiry.
- Failed, cancelled, and rejected transfers are terminal. The core owns state; UI sends commands and observes events.
- Core receive is disabled without a receive directory. CLI defaults to deny, `-ask` prompts per transfer, and `-accept` auto-accepts; desktop defaults to ask. Do not change these defaults without an explicit request.
- Discovery success proves multicast/register reachability, not TCP or transfer reachability. Do not add legacy subnet scanning or IPv6 multicast without an explicit decision.

## Commands and definition of done

Run from the repository root.

```powershell
# Core checks: required for all Go changes.
gofmt -l .
go vet ./...
go test ./... -count=1
go build ./...

# Desktop checks: required when touching cmd/desktop or internal/app.
go build -tags mygo ./cmd/desktop
go test -tags mygo ./cmd/desktop -count=1
# Windows GUI product build (check when changing startup/build behavior).
go build -tags mygo -ldflags "-H=windowsgui" -o bin/localsend-go-desktop.exe ./cmd/desktop

# Cross-builds: required when changing platform-specific code or CLI flags.
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
```

- **Go style:** use `gofmt`, `log/slog`, `%w` error wrapping, and table-driven tests (`t.Helper`). Exported symbols get short doc comments; comments explain non-obvious reasons, not control flow. Never panic on untrusted input.
- **Done:** focused tests, the core checks, and the desktop checks when applicable pass; relative doc links resolve; affected authoritative docs are updated. Report the exact commands and any unverified behavior.
- **CI:** `.github/workflows/ci.yml` skips `docs/**`, `design/**`, Markdown, and `.gitignore`. Use `workflow_dispatch` when cloud validation is still needed. Use `[skip ci]` only for trivial non-core tweaks, never for protocol, security, transfer, or discovery. Do not use cloud CI as a local debugging loop.

## Documentation and Git

- Write documentation in Chinese; keep code identifiers, commands, protocol names, and paths in English.
- Keep `README.md` accurate to the current stage 1 + stage 2 source deliverable. Never present `docs/roadmap.md` as implemented. Keep one authoritative location per fact; update the feature document, README summary, verification record, or ADR that owns the change.
- Keep `docs/archive/` historical. Do not maintain duplicate test counts, endpoint tables, or limits outside their authoritative document.
- Use scoped commits in `type(scope): summary` form. Preserve Apache-2.0 notices in `LICENSE` and `COPYRIGHT`, and check third-party licenses before copying code or adding assets.
