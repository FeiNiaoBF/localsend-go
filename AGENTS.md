# AGENTS.md

Instructions for coding agents working in this repository. Humans should start at [README.md](README.md). Keep this file focused on repository-specific facts that the code and generic Go knowledge do not make obvious.

## Project state

- Go module `localsend-go`, Go 1.27.3, CLI in `cmd/cli`.
- Current deliverable is the stage 1 protocol MVP as runnable source and a Windows MyGo native desktop MVP homepage at `cmd/desktop` behind the `mygo` build tag: LocalSend v2.2 device discovery, file receive, file send, desktop file selection, device cards, send progress/cancel, receive confirmation, and persisted desktop settings. No production desktop UI, installer, or cross-platform desktop runtime exists yet.
- Target official client: LocalSend 1.18.2. Core bidirectional interoperability has been verified; PIN, official error injection, Linux/macOS runtime, and cross-VLAN/VPN are not covered.
- Verified on Windows 11 x64. Linux and macOS have only been cross-compiled, not run.
- Current status and limits: [README.md](README.md). Exact checks and unverified items: [docs/verification.md](docs/verification.md). Future stages: [docs/roadmap.md](docs/roadmap.md).

Do not describe roadmap items as existing behavior. Do not invent commands, test results, endpoint behavior, or compatibility claims.

## Source of truth

| Topic | Authoritative document |
| --- | --- |
| Project entry, status, quick start | [README.md](README.md) |
| Wire contract, status codes, deviations | [docs/protocol.md](docs/protocol.md) |
| Module boundaries, lifecycle, trust boundaries | [docs/architecture.md](docs/architecture.md) |
| Discovery behavior and limits | [docs/discovery.md](docs/discovery.md) |
| Receive behavior, limits, cleanup | [docs/transfer.md](docs/transfer.md) |
| Send behavior and trust | [docs/send.md](docs/send.md) |
| Commands, environments, results, gaps | [docs/verification.md](docs/verification.md) |
| Planned stages, not current behavior | [docs/roadmap.md](docs/roadmap.md) |
| Design decisions and trade-offs | [docs/decisions/](docs/decisions/README.md) |
| Historical protocol/license assessment | [docs/archive/2026-11-11-initial-assessment.md](docs/archive/2026-11-11-initial-assessment.md) |

Link to these documents; do not copy their full tables or limits into new files.

## Commands

Run from the repository root.

```powershell
go test ./... -count=1
go vet ./...
go build ./...
go build -tags mygo ./cmd/desktop
go test -tags mygo ./cmd/desktop -count=1
gofmt -l ./cmd/desktop
GOOS=linux go build ./...
GOOS=darwin go build ./...
```

Focused iteration:

```powershell
go test ./internal/transfer -count=1
go test ./internal/transfer -run TestName -count=1
go run ./cmd/cli -h
go run ./cmd/cli send -h
```

- Before finishing a behavior change, run the focused test, then `go test ./... -count=1`, `go vet ./...`, and `go build ./...`.
- Cross-build Linux and macOS when changing platform-specific code or public CLI flags; cross-build success is not runtime verification.
- Do not claim a command was run unless it was. Do not duplicate test counts outside `docs/verification.md`.
- Real network and official-client interoperability tests need an isolated LAN and the pinned client; do not run or claim them without explicit instruction.

## Go style

- Run `gofmt`; exported packages, types, functions, and constants have short doc comments.
- Prefer clear names and structure over comments. Add a comment only for a non-obvious invariant, protocol or security constraint, or reason the code cannot express. Do not narrate control flow or restate code.
- Wrap errors with `%w` and keep context. Do not log an error and continue on a boundary failure.
- Use `log/slog` for logging; do not add a logging dependency.
- Prefer table-driven tests for protocol validation and state transitions. Keep tests deterministic and isolated; use `t.Helper` in helpers.
- Do not panic on untrusted input; return an error and let the caller map it to a protocol response.

## Architecture rules

- `internal/app` is the composition root. It owns the HTTP listener, discovery service, receive service, identity, routes, and shutdown order.
- Dependency direction is one-way: `cmd/cli → internal/app → discovery/transfer/httpserver → protocol/security`. `internal/protocol/v2` and `internal/security` must not import feature packages or UI code.
- `internal/discovery` owns multicast, registration, and the device store. `internal/transfer` owns receive sessions and the send path. `internal/httpserver` owns listening, TLS wrapping, and connection limits.
- The desktop UI must use `app.NewUI` plus application-level commands/events/snapshots from `internal/app`; it must not import discovery, transfer, httpserver, security, or protocol internals. A test enforces this for `cmd/desktop`.
- Prefer the standard library. The production CLI dependencies are `golang.org/x/net/ipv4` for multicast interface control and `golang.org/x/sys/unix` for Linux `SO_REUSEPORT`. MyGo v0.7.4 is imported only by `cmd/desktop` behind the `mygo` build tag; do not import it into production packages.
- Add structure when a delivered feature needs it. Avoid speculative abstractions, service decomposition, dependency injection frameworks, and event buses.

## Protocol and security invariants

- Treat LocalSend v2.2 as the pinned target. Record deliberate deviations in `docs/protocol.md`.
- Keep v2 wire types and serialization constraints in `internal/protocol/v2`; validate untrusted input at the boundary.
- Use `context.Context` for cancellation and bounded operations. Stream files with `io.Reader` / `io.Copy`; do not load whole files into memory.
- Never disable TLS certificate verification globally. Discovery uses scoped TOFU; the sender pins the peer certificate SHA-256 for transfers. HTTP mode has no identity and must stay explicitly marked as unauthenticated.
- Treat session IDs, file tokens, file names, sizes, and checksums as untrusted. Check authorization, lifetime, association, and resource limits.
- Receive into a temporary file inside the receive directory, verify size and optional SHA-256, then publish with `rename`. Remove incomplete output on rejection, failure, cancellation, or expiry.
- Failed, cancelled, and rejected transfers are terminal. The core owns state; UI code sends commands and observes events.
- Receive is disabled by default. Do not change the `-receive-dir` / `-accept` authorization model without an explicit request.

## Discovery

- Keep UDP announcement, listening, registration, and device-store responsibilities independently understandable and testable.
- Account for multiple interfaces, VPNs, multicast behavior, and host firewalls. Discovery success does not prove that TCP upload or download is reachable.
- Validate protocol constants and payloads against the selected official specification, not copied examples or assumptions.
- Do not add legacy subnet scanning or IPv6 multicast implicitly; both are documented gaps and need an explicit decision.

## Verification and definition of done

- Add focused tests for deterministic protocol parsing, validation, state transitions, cancellation, cleanup, and error paths.
- Keep automated unit/integration checks separate from official-client interoperability tests. Mock or Go-to-Go success is not compatibility proof.
- Cover rejection, cancellation, invalid tokens, bad checksums, empty files, large files, and failed-receive cleanup when changing those paths.
- A behavior change is done when the focused test and the full checks pass, and the affected documentation is updated.
- A documentation-only change is done when relative links resolve, commands are accurate, and no implementation claims were added.
- Report the exact commands and environment used, plus behavior that was not exercised. Do not add unrelated tooling or broaden verification claims.

## Documentation rules

- `README.md` is the project entry point for source developers and early trial users. It must state that the current deliverable is a stage 1 source version, not a release, and keep purpose, status, quick start, safety boundary, and documentation map.
- `docs/roadmap.md` is planning only. Do not describe stage 2 or stage 3 as current behavior or a release commitment.
- Maintain one authoritative location per fact. Feature behavior belongs in the feature document; wire contract in `protocol.md`; system relationships in `architecture.md`; commands/results in `verification.md`; decisions with alternatives in `docs/decisions/`.
- If behavior, commands, supported platforms, protocol assumptions, or limitations change, update the feature document and the README summary. If the change introduces a decision with real alternatives, add an ADR. If verification changes, update `verification.md` only for checks actually run.
- Do not maintain a second test-count block, endpoint table, or limits list in another document.
- Keep the 2026-11-11 assessment archived and historical. It is a dated investigation, not current status; link to `docs/archive/2026-11-11-initial-assessment.md` rather than rewriting its conclusions.
- Write documentation in Chinese, keeping identifiers, commands, protocol names, and filenames in English. Use relative links and update the README documentation map when adding or removing documents.
- Do not leave links to untracked diagrams; if `docs/call-graph.html` or `docs/sequence-register.html` changes, include the files with the documentation change or remove the links.
- Do not create FAQ, troubleshooting, changelog, contributing, or governance files without a concrete reader need.

## Git workflow

- Keep commits scoped. Stage only files changed for the task; do not include unrelated user work.
- Use commit subjects in the existing form `type(scope): summary`, for example `fix(discovery): ...` or `docs: ...`.
- Review the complete diff before finishing; do not revert or rewrite changes you did not make.

## CI

- `.github/workflows/ci.yml` ignores `docs/**`, `design/**`, Markdown files, and `.gitignore`. Pure documentation or design changes do not run cloud CI.
- Use `workflow_dispatch` when a documentation-only change still needs cloud validation.
- If a non-core code tweak does not need cloud verification, add `[skip ci]` to the commit message. Do not use this for protocol, security, transfer, or discovery changes.
- Before committing Go changes, run `gofmt`, `go vet ./...`, and `go test ./... -count=1` locally. Do not use cloud CI as a local debugging loop.

## Licensing

- Preserve the project's Apache-2.0 notices in `LICENSE` and `COPYRIGHT`.
- Do not copy LocalSend source code or substantial protocol-document text into this repository without checking the applicable license and attribution. Prefer an independent implementation and link to the official specification.
- Check every added dependency and asset under its own license before distribution.

## Boundaries

- **Cleanup safety:** delete only artifacts created by the current task. Before removing files outside the repository, enumerate the exact paths and confirm they are inside the intended test directory. Never clean `%TEMP%`, a home directory, or a shared directory with broad globs or `Get-ChildItem -Include`; on Windows, `-Include` without a wildcard path can enumerate unrelated files. Prefer a dedicated test directory removed by explicit path, or leave artifacts and report their location.
- **Always:** keep changes focused; preserve unrelated user changes; validate at protocol boundaries; update the affected documentation; review the complete diff before finishing.
- **Ask first:** adding a dependency; changing TLS trust, receive authorization, protocol behavior, or public CLI flags; deleting or renaming documents; adding generated assets or new tooling.
- **Never:** globally disable TLS verification; publish an unverified receive file; claim official-client interoperability without running it; commit secrets or credentials; rewrite historical records to look like current behavior; overwrite user content or unrelated files.
