# AGENTS.md

## Purpose and project state

This repository is an early-stage Go implementation intended to interoperate with LocalSend and later provide a desktop UI through MyGo. The current protocol target is LocalSend v2.2. Treat that as a versioned target to verify against the official specification and client before relying on endpoint details.

The repository may not yet contain an implementation. Do not describe roadmap items as existing behavior, and do not invent working commands, test results, or compatibility claims.

## Working principles

- Preserve protocol compatibility as the primary requirement. Use the pinned v2.2 specification and record any deliberate deviation.
- Keep the Go core independent of MyGo. UI code should call application-level operations and subscribe to state/events; protocol packages must not depend on UI code.
- Add structure when a delivered feature needs it. Avoid speculative frameworks, service decomposition, complex dependency injection, and broad abstractions without a concrete use.
- Keep changes focused and update README or relevant protocol/architecture documentation when behavior, commands, supported platforms, protocol assumptions, or limitations change.
- Follow idiomatic Go and the existing repository conventions. Prefer the standard library where it is sufficient; explain new dependencies through their concrete need.
- Write comments to the standard of a maintained project: explain intent, invariants, protocol or security constraints, trade-offs, and non-obvious reasons that the code cannot express. Do not restate what the code already makes obvious; a comment that merely repeats the implementation is not acceptable. Keep comments accurate when behavior changes.

## Protocol and security

- Keep v2 protocol types and serialization constraints in the protocol layer. Validate incoming data at boundaries.
- Use `context.Context` for cancellation and bounded operations. Stream file data with `io.Reader` / `io.Copy` rather than loading whole files into memory.
- Never disable TLS certificate verification globally. Implement an explicit, reviewable peer identity and trust flow for self-signed certificates.
- Treat session IDs and file tokens as untrusted protocol inputs. Validate authorization, lifetime, association, file size, and request limits.
- Sanitize file names and resolve destination paths safely. Prevent path traversal and resource exhaustion.
- Receive into a temporary file, verify expected size and applicable integrity checks, then publish the completed file. Remove incomplete output on rejection, failure, or cancellation.
- Make transfer-state transitions explicit. Failed, cancelled, and rejected transfers are terminal. The core owns state; UI code sends commands and observes events.

## Discovery

- Keep UDP announcement, listening, registration, and peer registry responsibilities understandable and independently verifiable.
- Account for multiple network interfaces, VPNs, multicast behavior, and host firewalls. Do not treat discovery as proof that a TCP connection is reachable.
- Validate protocol constants and payloads against the selected official version rather than relying solely on copied examples.

## Verification

- Add focused tests for deterministic protocol parsing, validation, state transitions, cancellation, and cleanup when implementing those behaviors.
- Separate automated unit/integration checks from real interoperability tests with official LocalSend clients. Mock success is not proof of compatibility.
- Report exactly which commands and environments were used. State when Windows/Linux behavior or official-client interoperability has not been exercised.
- Cover rejection, cancellation, invalid tokens, bad integrity values, empty files, and large files across the MVP verification plan. Failed receives must not appear as complete files.
- Do not add unrelated tooling or claim broader verification than was performed.

## Licensing and documentation

- Preserve this project's Apache-2.0 copyright/license notices. Do not copy LocalSend source code or substantial protocol-document text into this repository without checking and preserving the applicable license and attribution. The LocalSend application is Apache-2.0, but the separate protocol repository has no license file visible; prefer independent implementations and link to its specification. Check every added dependency and asset under its own license before distribution.
- Keep README useful as the project entry point for purpose, current status, supported behavior, and next steps.
- Record protocol sources, the selected official client version, and meaningful implementation decisions in documentation as those are established.
- Distinguish confirmed facts, implementation behavior, and proposed design. Mark unresolved platform or MyGo capabilities for verification.
- Before finishing a change, review the complete diff and ensure no user content or unrelated files were overwritten.
