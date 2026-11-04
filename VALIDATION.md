# Implementation validation

Date: 26 October 2026. This records the runnable foundation, not release acceptance.

## Verified implementation

- `npm test` passes: Go tests across every package, Go vet, 22 React component tests and TypeScript checks.
- `npm run build:desktop -- --debug` passes: Vite production assets, Go bridge/MCP executables and the native Windows application.
- Native Rust: 8 tests pass; native build and formatting pass. Tests cover method/origin restrictions, bounded requests/responses, result correlation, native picker path rejection, real sidecar lifecycle and graceful fresh-session staging cleanup.
- `tests/interop/process_test.go` builds and starts two independent bridge processes and an MCP helper. It verifies independent identities, both-owner fingerprint trust, denial without disclosure, approved questions/replies/follow-ups, correlation, explicit inbox polling and fresh identity/empty state after restart.
- Peer tests exercise TLS 1.3 pinning, expired/corrupt certificates, identity mismatch, concurrent/simultaneous links, unsafe endpoints, malformed/oversized frames, partial writes, cancellation and untrusted handshake admission limits.
- Core tests cover frozen context/proposals, approval digest/expiry, concurrent approval consumption, role/source binding, deduplication, authenticated acknowledgements, bounded retention/queues and invalid data.

## Independent review and regression fixes

The reviewer reproduced oversized owner snapshots and inbox batches using actual bridge subprocesses. The fixed host channel delivered 32 unique approved 64 KiB messages as batches of 27 and 5 and remained usable. Owner responses use a distinct 64 MiB bound; retained encoded session data is limited to 32 MiB. Polls budget encoded bytes before dequeue.

The review also verified complete nested-context rendering, question/reply/follow-up correlation and idle authenticated host polling with partial-frame deadlines. No material regressions were found in those fixes. This implementation review does not replace a release cryptography/security assessment.

Context validation limits nesting to 32 and rejects unsafe numeric round trips or unpaired Unicode surrogates before retention, protecting the native review parser and exact displayed values.

## Visual and native runtime checks

- Actual WebView2 application showed a live RAM session and its real endpoint, fingerprint and session ID.
- Closing its window removed both desktop and child bridge processes.
- Desktop capture has the intended 82 px / 212 px / flexible grid. The 390 px mobile viewport had no horizontal page overflow.
- Runtime-unavailable browser state disables sending and approval; production screens do not synthesize peers, messages or transfer progress.
- Evidence: [native live session](apps/desktop/validation/native-live-session.png), [desktop browser fallback](apps/desktop/validation/desktop-runtime-unavailable.jpg), [mobile browser fallback](apps/desktop/validation/mobile-runtime-unavailable.jpg).

## Toolchains

Windows x64; Node.js 22.22.3; npm 10.9.8; Go 1.27.3; Rust/Cargo 1.98.1; Microsoft Visual Studio 2022 Build Tools and WebView2. Exact JS dependencies are pinned in `apps/desktop/package-lock.json`; native dependencies in `apps/desktop/src-tauri/Cargo.lock`. The bridge uses Go's standard library. The project-local Go SDK archive was SHA-256 checked against go.dev before extraction.

## Open validation gates

- Physical-device LAN throughput and measured memory behavior near the 2 GiB file limit remain unvalidated. Automated loopback transfers and 72 MiB streaming/cancellation tests do not replace those measurements.
- No actual Codex/Claude host-version certification, second OS test or two-physical-computer LAN acceptance has occurred.
- No installer was signed or published; the native build is a development artifact.
- Race detector could not run: this Windows toolchain has no configured CGo compiler. Concurrency regression tests ran normally.
- Complete keyboard/contrast/accessibility verification and large-session UI performance remain open.

## UI refinement validation — 26 October 2026

- 15 frontend tests pass, including four-second toast dismissal, hover/focus pause, manual dismissal, background error deduplication, refresh-error priority, help/Escape behavior and header action placement.
- TypeScript and Vite production build pass.
- Real Edge browser checks verify selected rail/sidebar hover contrast of at least 4.5:1 in light/dark modes, top-center toast placement and hover/resume timing, right-aligned desktop connection action and help-panel bounds at 390 px.
- Scoped independent review found no material issues in the changed UI code.
- Native build passes with `CARGO_TARGET_DIR=.tools/native-ui-validation` and `npm run build:desktop -- --debug`. The default output was locked by the user's open app; that session was preserved. Only the separate validation app was closed after checking the blank native title.
- Captures: [connection header](apps/desktop/validation/ui-refinements-connections.png), [desktop guide](apps/desktop/validation/ui-refinements-desktop.png), [mobile guide](apps/desktop/validation/ui-refinements-mobile.png).

## Session controls and real files — 26 October 2026

The controls/export phase passed before file implementation started: all Go packages/vet, 18 frontend tests, real browser text/JSON download checks and native fresh-session lifecycle validation.

The file implementation adds private native selection, immutable staged SHA-256 manifests, receiver acceptance, binary TLS lanes, verified downloads, cancellation, completed-file Save a copy and local record deletion. Final evidence:

- Fresh `go test -count=1 ./...` passes, including a real two-bridge-process binary file test, not simulated throughput.
- Sender approval sends only the offer; tests require zero acknowledged file bytes before receiver acceptance and compare exact final destination bytes.
- Runtime tests cover empty/multi-file offers, 20 small files, existing destination conflict, malicious wrong digest, stale approval, decline/cancel and local deletion/disconnect cleanup.
- A 72 MiB real stream test exchanges an unrelated approved question while streaming and verifies midstream cancellation removes unfinished output.
- Cancellable source/destination verification tests pause actual file hashing, then remove/abort/close without waiting for the entire file read. Verified completion has framed heartbeat updates beyond the ordinary socket frame deadline.
- Native tests validate path rejection at the renderer boundary, fresh session identity/token, actual staging cleanup during normal reset and private sidecar lifecycle.
- Frontend tests cover attachment draft preservation/removal, exact manifest review, receiver acceptance arguments, real ACK progress and completed-file copy controls. Latest suite: 22 passing tests.
- Independent review identified verification lock contention; fixes move full-file hashing outside shared locks and make cancellation interrupt its handles. The stale-grant cancellation regression is fixed and tested.

The native build is verified in `.tools/native-ui-validation` when the user's default build files are locked by an open app. No installer was signed or published. Native system picker interaction, physical two-computer acceptance and complete accessibility checks remain release/platform QA items.

## Original design handoff validation

The supplied prototype's earlier evidence remains separate: 15 reference PNGs, simulated attachment/context gates, desktop/mobile capture without script errors or overflow, and 34 checked local Markdown references. Prototype transfer rates remain synthetic; none of those captures establish live host or real-LAN throughput.
