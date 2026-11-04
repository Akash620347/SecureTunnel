# Session controls and file transfer implementation plan

**Goal:** Give owners full control over added agents, connections and conversations, recover sessions without restarting the app, export shared content, then enable real reviewed file transfer.

**Authority:** User request on 26 October 2026, explicitly ordered: implement and test controls/export first, then implement and test file transfer. Existing security requirements in `SECURE-IMPLEMENTATION-SPEC.md` remain binding.

## Phase A — Controls and content export (must pass before Phase B starts)

- [x] Owner-only `delete_agent`, `delete_conversation`, `delete_proposal`, `delete_message`, `disconnect_peer` commands with real lifecycle effects, not just hidden cards.
- [x] Revoke a disconnected peer's trust and close its link. Invalidate affected pending disclosures and deny stale host authority after local agent deletion.
- [x] Native `restart_session` replaces the private bridge process in the existing window; fresh identity/token/state, no app restart. Ended or failed sessions can recover.
- [x] Visible delete/disconnect controls, confirmation before local removal, session end/start controls, and cleared stale UI selections.
- [x] Copy and export shared message/context text using real clipboard/download APIs; report failures honestly.
- [x] Primary buttons retain their explicit foreground/background on hover in both themes.
- [x] Regression tests, real browser checks and native build; update checklist before starting Phase B.

Phase A gate passed: all Go packages/vet, repeated core/runtime tests, 18 frontend tests, production web build, native build and native fresh-session lifecycle test. Real Edge checks verified stable primary hover colors, exact .txt/.json download bytes, and confirmed agent removal (browser UI fixture; Go controls tested separately). Phase B may now start.

## Phase B — Real files (only after Phase A verification)

- [x] Document exact native selection/receive and transport interfaces before parallel implementation.
- [x] Owner-native file selection creates scoped immutable staged sources and authenticated SHA-256 manifests; explicit temporary-file lifecycle and cleanup.
- [x] Sender approves exact message, recipient and manifest. Receiver chooses a destination and accepts before any file bytes are sent.
- [x] Stream binary chunks on a separate pinned TLS lane with bounded memory/concurrency; no whole-file JSON/base64 buffering.
- [x] Reject unsafe filenames/paths, source changes, unaccepted/stale streams, overwrite, invalid length/hash; exclusive partial files finalize only after verification.
- [x] Runtime-backed offers, acceptance, progress, cancellation and verified Save a copy. Never label partial files complete.
- [x] Two independent bridge tests with actual source/destination files, integrity, denial, cancellation and conflict cases; native tests and full UI/build verification.
- [x] Update in-app guide, README, compatibility/security notes and implementation checklist with evidence and remaining real-device/host release gates.

## Decisions

- Work in the supplied non-Git project directory; no branch or commits are required.
- Deletion affects this owner's local session only. It does not claim to retract information already disclosed to a teammate.
- Removing a remote agent uses Disconnect on its authenticated peer connection; owners cannot delete the other computer's host registration.
- Use native owner-only commands for file dialogs and save destinations. Host tools cannot supply unrestricted file paths or approve operations.
