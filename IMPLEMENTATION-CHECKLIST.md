# Secure implementation checklist

Updated: 26 October 2026. Source of truth: `SECURE-IMPLEMENTATION-SPEC.md`.

Checked items mean implemented and verified locally. Phase acceptance stays open until every gate is met. The original prototype remains a simulation.

## Preparation
- [x] Read the supplied requirements, HLD, LLD, contracts, security requirements and UI guide.
- [x] Inspect the existing handoff and installed toolchains (no production code or Git repository exists).
- [x] Adopt React + TypeScript + Vite, Tauri 2, and a Go bridge; session-only identity and state.
- [x] Record an implementation plan and shared component interfaces.

## P1 — Contracts and constraints
- [x] Versioned envelopes, stable errors, resource limits and JSON schema.
- [x] Document owner/host separation, fingerprint pairing and session lifecycle.
- [x] Record the initial MCP protocol profile and honest platform/host validation matrix.

## P2 — Local host bridge
- [x] In-memory registration, bounded inbox, proposal/status/cancel operations.
- [x] Authenticated host-only local IPC and MCP stdio helper without approval tools.
- [x] Active polling integration tests and session-reset tests.

## P3 — Peer link
- [x] Ephemeral identity, TLS 1.3, explicit fingerprint pinning on both peers.
- [x] Bounded framing, identity mismatch rejection and disconnect handling.
- [x] Local two-process communication tests, including a separate MCP helper process.
- [ ] Two independent computers on a reachable LAN.

## P4 — Conversation and context
- [x] Correlated questions/replies with untrusted source attribution.
- [x] Frozen disclosure snapshots, expiring approval and single-use sends.
- [x] Denial, changed digests, duplicate actions, queue pressure and invalid inputs tested.

## P5 — Attachments
- [x] Owner-selected scoped files and immutable manifest review.
- [x] Receiver acceptance, safe destination and exclusive partial outputs.
- [x] Bounded streaming, hash/length verification, cancellation and cleanup.
- [ ] Large-file memory and real-LAN performance measurements.

## P6 — Desktop UI
- [x] Responsive monochrome React screens following supplied reference.
- [x] Tauri owner commands and private bridge process lifecycle.
- [x] Real runtime states, owner reviews, host setup and session controls.
- [x] Frontend tests, production web build and native Windows build verification.
- [ ] Native dialogs, keyboard navigation and accessibility validation.

## P7 — Release validation
- [ ] Reproduce the full scenario with named Codex/Claude host versions.
- [ ] Test on the second supported operating system.
- [ ] Security review and pairing mechanism review.
- [ ] Select license, sign installer and document release process.

## UI refinements — 26 October 2026

- [x] Fix selected navigation hover colors; verify at least 4.5:1 text contrast in light and dark themes.
- [x] Move temporary feedback to top-center toasts with a cross button and 4-second timer.
- [x] Pause toast dismissal while hovered or keyboard-focused; resume with remaining time.
- [x] Prevent background polling from repeatedly reopening the same error notification.
- [x] Align New connection and New conversation actions in their page headers.
- [x] Distinguish sidebar group headings from submenu items, add a divider, and increase heading weight.
- [x] Add a right-edge arrow toggle for a plain-English setup, connection, review and troubleshooting guide.
- [x] Verify guide keyboard dismissal and a 390 px mobile layout without horizontal overflow.
- [x] Build the updated native app with duplicate Windows title text removed; preserve the existing user window and verify in a separate output folder.

UI verification: 15 frontend tests pass; production web build passes; Edge browser regressions pass for toast placement/timing, both hover themes, header alignment and guide/mobile behavior. Independent scoped review found no material issues. Native build passed using `CARGO_TARGET_DIR=.tools/native-ui-validation` because Windows locked the currently running app's default output files. Close the current window and restart `npm run dev` to pick up native title changes.

## Verification log

- `go test ./internal/adapters/localipc ./internal/adapters/host` — pass; authentication, role separation, bounded framing and MCP tools.
- `go test ./internal/runtime` — pass; two session instances exchange only an approved message over real TLS.
- `npm test` — pass; all Go packages and vet, 8 frontend component tests and TypeScript checks.
- `npm run build:desktop -- --debug` — pass; produces the Windows application with frontend assets and bundled bridge.
- Native Rust tests — 6 pass, including scoped IPC, response bounds and actual sidecar process lifecycle; cargo check/build/fmt pass.
- Actual Windows WebView2 smoke: live session and real listening endpoint/fingerprint rendered; closing the window stopped the bridge.
- Independent review reproduced and verified fixes for aggregated snapshot limits, inbox batching, complete nested-context review, follow-up correlation and authenticated host idle/resume.
- Real two-process review reproduction delivered 32 unique approved messages in batches of 27 and 5 without disconnecting the host.
- Desktop and 390 px mobile captures inspected; no horizontal overflow. Captures live under `apps/desktop/validation/`.
- Go SDK 1.27.3 downloaded from go.dev into `.tools/` and verified against its published SHA-256; no global Go installation changes.
- Race detector is not yet available: this Windows environment has no configured CGo compiler.

## Current continuation point

Session controls and real file transfer are implemented. Physical two-device/named-host acceptance, final accessibility checks, measured large-file memory/LAN throughput and release security/signing remain open. Files can now be selected, reviewed, accepted and downloaded; partial files never count as completed.

## Session management and files — 26 October 2026

- [x] Delete local agents, messages/context, conversations and reviews with confirmed owner-only operations.
- [x] Disconnect/delete peer connections, revoke pins and host bindings, prevent stale grants or deleted records from reappearing.
- [x] End and start a fresh session inside the same window; fresh keys/token/state, graceful private staging cleanup.
- [x] Copy exact message/context content and export real text/JSON downloads.
- [x] Preserve primary action colors and opacity on hover in both themes.
- [x] Complete and test the controls/export phase before beginning file transfer, as requested.
- [x] Native picker path scoping, asynchronous immutable staging, removable selections and digest-bound file reviews.
- [x] Separate same-port pinned TLS binary lanes, receiver acceptance, actual ACK progress, cancellation and verified Save a copy.
- [x] Test malformed/unsafe files, conflicts, empty/multiple files, stale approval, delete/disconnect/end cleanup and exact two-process binary delivery.
- [x] Test 20 small reviewed files without exhausting the untrusted-handshake admission budget.
- [x] Keep large-file verification cancellable and send verification heartbeats until the receiver finishes.
- [x] Update guide and security/lifecycle documentation. Browser UI, native build and regression evidence are recorded in `VALIDATION.md`.

## Decisions

- Work directly in this supplied folder: it is a handoff directory, not a Git checkout.
- Start with Windows development and loopback/two-process automated testing. A second OS and real host versions are validation gates, not assumed compatibility.
- Use full SHA-256 public-key fingerprints compared out of band, entered and approved by both owners; do not invent a short verification phrase.
- Preserve the supplied prototype and images as design references.
