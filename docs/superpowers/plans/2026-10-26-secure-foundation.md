# Secure Foundation Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans with independent work delegated through dispatching-parallel-agents. Steps use checkbox syntax for tracking.

**Goal:** Start the real Secure application from the supplied handoff, producing a runnable desktop foundation, an approval-controlled Go bridge, authenticated peer transport and a bounded MCP helper.

**Architecture:** A Go process owns ephemeral state and serves the owner over private stdio. A distinct authenticated loopback framed channel accepts host helpers. TLS peer links use ephemeral certificates and explicit full fingerprint pins. React renders only bridge-reported state; Tauri owns the bridge process and native selection.

**Tech Stack:** Go standard library, React/TypeScript/Vite, Tauri 2, Vitest and Go tests.

**Spec:** `SECURE-IMPLEMENTATION-SPEC.md`; visual references in `ui/` and `prototype/index.html`.

## Global Constraints

- No central service, application database, persistent chat history, auto-execution or agent self-approval.
- TLS 1.3; session-scoped identities; both owners verify full fingerprints before application payload.
- 64 KiB message text; 1 MiB context; 32 queued operations per peer; 10-minute approval TTL.
- Proposed attachment limits: 20 files, 2 GiB per file, 256 KiB chunks, 2 concurrent transfers.
- No claimed live host compatibility, two-device validation or signed release without evidence.

## Review Focus

- A host tries an owner command: local IPC rejects it before dispatch.
- Repeated or expired approval: no duplicate payload or disclosure.
- Unknown or changed peer identity: no application payload.
- Malformed/oversized frame: reject before allocating its declared size.
- Disconnect or file error: honest failure state and no completed partial file.

## Shared interfaces

See `docs/IMPLEMENTATION-CONTRACT.md`. Changes to shared interfaces must be communicated before implementation.

### Task 1 — Ephemeral application core
- [x] Write failing tests for registration, immutable proposals, denial/expiry, single-use approval, inbox limits, deduplication and reset.
- [x] Implement `internal/domain` and `internal/application`, with thread-safe state and snapshot API.
- [x] Run package tests and report supported calls and exact types.

### Task 2 — TLS peer transport
- [x] Write failing tests for pinned mutual TLS, identity mismatch, size bounds and disconnected sends.
- [x] Implement `internal/adapters/peer` with session certificates, bounded framed JSON, pin list and context shutdown.
- [x] Run peer tests and expose the agreed transport API.

### Task 3 — Desktop owner interface
- [x] Test approval review/denial and unavailable-runtime behavior before implementation.
- [x] Implement the React reference layout, runtime client and Tauri private stdio bridge owner commands.
- [x] Include pairing, registration/status, discussions, reviews and settings with real empty/error states.
- [x] Run frontend tests, TypeScript checks/build and native check when toolchain permits.

### Task 4 — Bridge entry points and host helper
- [x] Write failing integration tests for owner/host separation, RPC bounds, MCP initialization and proposal/poll operations.
- [x] Implement `cmd/secure-bridge`, `cmd/secure-mcp`, local IPC and runtime orchestration using tasks 1 and 2.
- [x] Test two independent bridge processes exchanging approved questions, replies and reviewed follow-ups.

### Task 5 — Scoped file foundation and integration

Continuation milestone; not included in the completed runnable foundation. No transfer success is simulated in production.
- [ ] Write failing tests for traversal/reserved names, changed sources, digest mismatch, exclusive finalization and cleanup.
- [ ] Implement scoped selection/receive primitives; wire only complete and verified features into the runtime.
- [ ] Document any remaining streaming and native-dialog work explicitly.

### Task 6 — Verification and handoff
- [x] Run all Go tests/vet/build, frontend tests/build, native check and relevant end-to-end tests.
- [x] Obtain an independent review and fix material findings.
- [x] Update README, validation evidence and checklist with exact completed work and remaining gates.

## Execution ruling

The user supplied the complete design and explicitly asked to start implementation. Proceed from that design without another design approval cycle. Independent components run in parallel; this plan and the checklist remain in the requested folder. No Git commits are planned because the folder has no repository.
