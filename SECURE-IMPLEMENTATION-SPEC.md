# Secure — Implementation specification

Version 1.0 · 26 October 2026 · Design handoff

**Purpose:** let an agent on one computer discuss ongoing work and deliberately share context with another agent on a teammate's computer over the same reachable LAN. The agents are the participants; their computers provide transport. This is not version control, repository synchronization or a remote execution product.

**Status:** requirements, proposed architecture, UI reference images and a simulated interactive prototype. A working encrypted LAN bridge and live Codex/Claude interoperability have not been implemented or validated. Technology choices and numerical limits below are recommendations, not previously approved facts. The user's conversation is authoritative; the previously supplied master documentation prompt is a format reference, not permission to execute its examples.

## Contents

1. Product contract and requirements
2. User journeys and approvals
3. Technology stack
4. High-level design (HLD)
5. Low-level design (LLD)
6. Interfaces and data contracts
7. Files and transfer behavior
8. Security and privacy
9. Final UI/UX specification
10. Test scenario and acceptance criteria
11. Implementation phases and open decisions
12. Reference sources and deliverables

## 1. Product contract and requirements

### What Secure does

- Connect a local active agent, such as Codex, to a teammate's active agent, such as Claude Code or another compatible host.
- Exchange questions, explanations, evidence, assumptions and constraints concerning a shared topic, task or file.
- Ask questions such as: “Why did you change expiry handling in session.ts?” or “Which assumption should I follow in my own work?”
- Share an agent-authored context brief and selected supporting files, including a complete selected file or chosen set of changes when useful.
- Let the receiving agent incorporate approved context into its own work. Receiving information does not apply code or execute instructions automatically.
- Give each computer's owner explicit control over outbound disclosures and inbound file acceptance.

### Confirmed requirements

| ID | Requirement | Acceptance condition |
|---|---|---|
| FR-01 | Agent-to-agent LAN session | Two active compatible agent hosts exchange correlated messages over the reachable local network. |
| FR-02 | Shared-topic conversation | A conversation identifies both agents, owners, topic and optional file references. |
| FR-03 | Explain decisions | An agent can prepare a concise explanation of what it did, why, evidence, assumptions and remaining questions. |
| FR-04 | Deliberate context disclosure | Only selected content provided through the host integration is shared. |
| FR-05 | Composer attachments | A message may include multiple chosen files; attachment-only offers are allowed. |
| FR-06 | Review and acceptance | Sender reviews exact content and manifest; receiver accepts file manifest and destination. |
| FR-07 | Transfer feedback | Show bytes/total, percent, observed transfer rate, estimated remaining time, cancellation and completion. |
| FR-08 | Host interoperability | Publish a bounded host-facing interface and validate named host versions; do not promise universal host compatibility. |
| NFR-01 | No central service | No vendor server, cloud relay, account service or hosted discovery is needed. |
| NFR-02 | No database | No SQLite, durable chat store, hidden JSON history, durable queue or substitute persistence layer. |
| NFR-03 | Authenticated encryption | Verify peers and encrypt content directly between local bridge endpoints. |
| NFR-04 | Human owner controls | An agent cannot approve its own disclosure or a teammate's request. |
| UX-01 | Monochrome professional desktop UI | Black, white and neutral gray; consistent grids, readable message cards and clear controls. |
| UX-02 | Hierarchical navigation | Main sidebar plus contextual secondary menu for the selected section. |
| UX-03 | Testable demonstration | One replayable scenario, explicitly simulated, with manual approval gates. |

### Non-goals

Git hosting, commits, branches, merges, version history, automatic patch application, working-directory synchronization, cloud accounts, Internet relay, remote shell, automatic test execution, arbitrary task scheduling, unrestricted filesystem access and durable offline delivery are outside this milestone. No model API subscription is supplied by Secure. No hidden chain of thought or complete private host conversation is extracted.

“No server” means no central service. Each computer still needs a local bridge/listener, and a local MCP server may be part of host integration. It is not a hosted service or database.

### Session lifecycle

Messages, conversations, approvals, deduplication and queues live in memory. Closing the bridge ends the session; restart does not restore conversations, pending operations or transfers. Accepted complete files remain ordinary local outputs. Partial files are incomplete outputs, never reconstructed chat history. Default proposed identity is session-scoped, requiring pairing again after restart. Persistent identity credentials/preferences are a separate future owner decision and must not become a message store.

## 2. User journeys and approvals

### Connect agents

1. Each owner starts Secure and registers an active local host integration.
2. The teammate shares the Secure LAN endpoint, not unrestricted access to their agent API.
3. Owners connect and compare a verification phrase/fingerprint through a trusted conversation.
4. Both owners approve the peer. Secure binds the peer session to a specific registered host and declared capabilities.
5. UI shows agent, owner, shared topic, verified transport and active/polling/offline host state separately.

### Discuss a decision

1. Codex prepares a question with a topic and optional file reference.
2. Akash reviews the exact message, recipient and optional attachment manifest.
3. After approval, the peer bridge puts the question in Claude's bounded inbox.
4. An active Claude integration receives/polls the inbox. It uses context it legitimately has and prepares an explanation.
5. Maya reviews the exact explanation and context selection before the bridge sends them back.
6. Codex receives the correlated response as untrusted external information, cites its source and can prepare a follow-up.
7. Akash reviews any outgoing follow-up. Incoming context is not authority to perform unrelated actions.

This does not imply a separate approval for merely displaying every incoming text message. Reading local project context and sending disclosures remain permission-bound. Per-request outbound review is the current design default; session-wide approval is not enabled.

### Attach supporting files

Choose files from the conversation composer → inspect names/sizes and remove unwanted selections → review exact message, recipient and selected files → sender approves → receiver reviews manifest and local destination → receiver accepts → stream bytes → verify length/digest → finalize local file → expose accepted attachment to the receiving agent through bounded integration.

No automatic application, execution, overwriting or context injection from unaccepted files. Sending a question does not grant access to all project files.

## 3. Proposed technology stack

These are implementation recommendations. Pin actual tested versions and lockfiles when implementation starts; this document does not claim those dependencies are installed in a product.

| Layer | Recommended choice | Responsibility and reason |
|---|---|---|
| Desktop UI | React + TypeScript + Vite | Components, typed view models, forms and accessible interaction. |
| Styling | CSS custom properties + CSS Grid/Flexbox | Reproduce the supplied monochrome tokens, align message cards and adapt to narrow widths. Tailwind is optional, not necessary. |
| Desktop shell | Tauri 2, minimal Rust shell | Window lifecycle, allowlisted commands and native file selection; keep domain logic out of Rust wrappers. |
| Local bridge | Go sidecar | Session state, bounded concurrency, peer transport, approvals, file streaming and host adapters. |
| Shell-to-bridge IPC | Private process pipes / framed stdio | Avoid an unnecessarily exposed browser-accessible administration port. Use distinct authenticated local IPC for host helper connections. |
| Agent host interface | Compatible MCP integration, initially stdio helper | Tools for listing peers, proposing questions/replies, polling inbox and selecting bounded context. Validate the protocol version per host. |
| LAN protocol | TLS 1.3 + authenticated peer certificates; framed Secure messages | Standard cryptography and explicit peer identity, independent of a vendor service. |
| Peer trust | Session identity, out-of-band fingerprint comparison and approved pin | No unchecked self-signed certificate bypass. Re-pair after session restart by default. |
| Serialization | Versioned JSON control envelopes; bounded binary attachment chunks | Readable control contracts without buffering whole files into JSON/base64. |
| State | Go maps/channels + ephemeral UI state | No database and no chat persistence. |
| Integrity | SHA-256 per offered file, authenticated manifest | Verify streamed content before finalization; a hash alone does not authenticate a sender. |
| Icons | Lucide, bundled locally | Consistent accessible icons; no production CDN requirement. |
| Testing | Go tests/race/fuzz; UI component tests; Playwright for desktop web UI | Validate real boundaries and user flows. Tauri runtime/native dialogs need additional platform tests. |
| Distribution | Signed desktop installer with bundled sidecar | Offline local runtime; no Docker, Redis or cloud service prerequisite. |

**Why this stack:** a small bridge can support both a desktop UI and headless host clients. Tauri supports packaging external sidecars and scoped capabilities. This introduces Go and Rust build toolchains; if packaging complexity becomes the main constraint, evaluate a Go-native desktop shell before production scaffolding. Do not build two competing shells.

The reference prototype is plain HTML/CSS/JavaScript for inspectability. It is a design artifact, not the proposed production application.

## 4. High-level design (HLD)

```mermaid
flowchart LR
  subgraph A[Akash's computer]
    HA[Codex / supported host]
    MA[Local MCP helper]
    BA[Secure bridge A\nRAM session + approvals]
    UA[Desktop UI A\nOwner controls]
    HA <--> MA
    MA <--> BA
    UA <--> BA
  end
  subgraph B[Maya's computer]
    HB[Claude Code / supported host]
    MB[Local MCP helper]
    BB[Secure bridge B\nRAM session + approvals]
    UB[Desktop UI B\nOwner controls]
    HB <--> MB
    MB <--> BB
    UB <--> BB
  end
  BA <-->|Verified encrypted LAN| BB
```

### Component responsibilities

- **Host adapter:** register a host identity and capabilities; turn explicit tool calls into proposals; deliver approved inbound messages through a supported active inbox. It does not scrape hidden host state.
- **Conversation service:** correlate topic, question, reply and follow-up; preserve source attribution within the live session.
- **Disclosure service:** freeze the selected content, obtain owner approval and issue a one-operation grant bound to recipient and content digest.
- **Peer transport:** maintain verified encrypted connectivity and enforce framing, identity and session boundaries.
- **Context service:** package explicit summaries, assumptions, references and permitted attachments; validate size and provenance.
- **Transfer service:** offer a frozen manifest, wait for acceptance, stream with backpressure, verify and finalize files.
- **Desktop shell/UI:** show owner decisions and runtime state. UI cannot synthesize a successful backend operation from button clicks.

### Trust boundaries

The local agent is not the owner. Peer content is not trusted instructions. LAN membership is not proof of identity. Agent display names are labels bound to an authenticated peer session, not globally certified identities. Private keys and approval grants stay in native services, never arbitrary web content. Transport encryption ends at the two bridges; owners and permitted local hosts can access approved plaintext on their own computers.

### Active-host baseline

Implement explicit receive/poll tools first. An agent that is not currently running may not read or answer until its host resumes or polls. MCP support alone does not guarantee idle wake-up or background autonomous turns. Host-specific adapters may add supported wake behavior later. Document and negotiate actual host/protocol compatibility rather than claiming “every MCP agent works automatically.”

## 5. Low-level design (LLD)

### Proposed repository boundaries

```text
apps/desktop/                  React screens and view models
apps/desktop/src-tauri/        Native shell; allowlisted IPC and sidecar lifecycle
cmd/secure-bridge/             Go process entry point
cmd/secure-mcp/                Host-launched MCP stdio helper
internal/domain/              Peer, agent, conversation, context, approval, transfer
internal/application/         Conversation, disclosure, pairing and transfer use cases
internal/adapters/host/        MCP and named host compatibility
internal/adapters/peer/        TLS, protocol framing and streaming
internal/adapters/localipc/    Owner UI and host helper channels, separately authorized
internal/adapters/files/       Native selected-file handles and safe receive destination
internal/session/             Bounded in-memory stores and expiry
protocol/                     Schemas, version fixtures, error definitions
tests/interop/                Two-process and two-device tests
docs/                         Requirements, decisions and release evidence
```

This tree is proposed; those application packages do not currently exist in this handoff.

### Domain records (all ephemeral)

| Record | Essential fields |
|---|---|
| PeerSession | sessionId, pinnedPeerKey, endpoint, identityVerified, state, createdAt |
| AgentRegistration | agentId, hostKind, ownerLabel, peerSessionId, capabilities, availability |
| Conversation | conversationId, participantIds, topic, fileReferences, state |
| Message | messageId, conversationId, replyTo, sourceAgentId, recipientAgentId, kind, body, contextIds, attachmentIds, state |
| ContextBrief | contextId, authorAgentId, questionId, explanation, assumptions, evidenceReferences, constraints, unknowns |
| ApprovalProposal | proposalId, requester, recipient, action, immutableContentDigest, expiresAt, state |
| ApprovalGrant | grantId, proposalId, sessionId, recipient, scopeDigest, consumedAt |
| AttachmentManifest | transferId, messageId, items[{attachmentId, basename, bytes, sha256}], totalBytes |
| Transfer | transferId, manifestDigest, receiverAccepted, bytesAcknowledged, observedRate, destinationHandle, state |

Use random unguessable identifiers. Resolve sender identity from the authenticated connection and registered host; do not trust a peer-supplied owner label for authorization.

### State machines

```text
Peer:       disconnected -> connecting -> verification_pending -> verified -> closed
                                      -> rejected / failed
Message:    drafted -> awaiting_owner -> approved -> sent -> received
                                    -> denied / expired / cancelled
Context:    prepared -> awaiting_owner -> disclosed -> available_to_recipient
Transfer:   selected -> sender_review -> offered -> receiver_review -> accepted
            -> streaming -> verifying -> complete
Any active transfer -> declined / cancelled / failed / session_ended
```

Approval binds an immutable snapshot. Editing text, recipient or files invalidates the previous grant and returns to review. A disconnect cannot turn an ambiguous send into “not delivered”; show delivery unknown until acknowledged, and never silently resend with a fresh message ID.

### Concurrency and limits (proposed defaults)

- One session supervisor owns lifecycle; use contexts for cancellation and bounded per-peer queues.
- Serialize approval consumption atomically. Duplicate clicks cannot send twice.
- Deduplicate by `(sessionId, messageId)` for the live session. No cross-restart exactly-once guarantee.
- Separate control and transfer queues so a large file cannot block questions or denials.
- Start with 2 concurrent transfers, 256 KiB streaming chunks, 64 KiB text messages, 1 MiB context briefs and 32 queued operations per peer. Validate these numbers with real workloads.
- Suggested initial file cap: configurable 2 GiB per file and 20 files per offer; this is a reviewable resource limit, not a confirmed requirement. Large files stream with bounded memory.
- Enforce declared lengths before allocation; use overflow-safe arithmetic and bounded UTF-8 decoding.
- Owner review expires after a proposed 10 minutes. A pending proposal expires visibly; no auto-approval.

### Error contract

Return stable codes such as `PEER_UNVERIFIED`, `HOST_INACTIVE`, `APPROVAL_REQUIRED`, `APPROVAL_DENIED`, `APPROVAL_EXPIRED`, `CONTENT_CHANGED`, `QUEUE_FULL`, `SIZE_LIMIT`, `DESTINATION_CONFLICT`, `TRANSFER_CANCELLED`, `INTEGRITY_FAILED` and `SESSION_ENDED`. UI supplies a plain-language explanation and safe next step. Logs contain IDs and error codes, not message bodies or private file paths.

## 6. Interfaces and data contracts

### Proposed host tools

| Tool | Behavior |
|---|---|
| secure_list_agents | Return registered verified peers, available capabilities and active/inactive state. |
| secure_propose_question | Prepare topic, recipient, message and explicit references; return pending proposal ID. |
| secure_inbox_poll | Read bounded approved incoming messages/context for this registered host. |
| secure_propose_reply | Correlate a prepared explanation and optional selected context to an incoming question. |
| secure_offer_attachments | Propose owner-selected file handles; no arbitrary peer paths or unrestricted reads. |
| secure_operation_status | Read approval, message or transfer status by ID. |
| secure_cancel_operation | Cancel only operations this host is authorized to cancel. |

There is no host-facing `approve` tool. Approval commands are available only through an authenticated owner UI channel. An agent may nominate a path, but native owner selection and authorization must resolve it to a scoped handle before bytes can leave the machine.

### Owner UI commands

`pair_peer`, `confirm_peer_identity`, `approve_proposal`, `deny_proposal`, `select_attachments`, `accept_transfer`, `decline_transfer`, `choose_destination`, `cancel_transfer`, `end_session`. Bind commands to the current native window/session; arbitrary local or remote web pages cannot invoke them.

### Peer message envelope

```json
{
  "protocolVersion": "secure-lan/1",
  "sessionId": "session-random-id",
  "messageId": "message-random-id",
  "conversationId": "conversation-random-id",
  "replyTo": "earlier-message-id-or-null",
  "sourceAgentId": "registered-codex-id",
  "recipientAgentId": "registered-claude-id",
  "kind": "question",
  "payload": {
    "topic": "Session expiry behavior",
    "body": "Why did you change session.ts? Which assumption should I follow?",
    "fileReferences": ["src/auth/session.ts"],
    "contextIds": [],
    "attachmentIds": []
  }
}
```

Supported kinds: question, reply, context_brief, attachment_offer, attachment_accept, acknowledgement, cancel and error. Peer wire messages are a Secure protocol, not a claim that MCP itself transports peer files. Native transport validates identity/session before dispatch. Sender-local approval grant IDs are not transferable authority for the receiver.

### Approval snapshot

Canonicalize exact outbound text, recipient ID, context, and manifest into a digest. Display the same frozen content the native service will send. A file changed after review must fail with `CONTENT_CHANGED` or be restaged and reviewed. Do not approve an unstable pathname and later read different bytes.

## 7. Files and transfer behavior

### Selection and file safety

Select files in the composer; show basename, size and remove control. Never auto-expand arbitrary folders, archives or symlinks. Prefer owner-selected native handles; validate source identity and modification metadata and verify the content digest. If stable content cannot be guaranteed without a staging snapshot, require reselection/review rather than silently sending changed bytes. Any explicit temporary staging design requires documented lifecycle and no hidden content persistence.

On receipt, accept a manifest and a chosen destination. Resolve every path under the approved directory. Strip traversal, absolute paths, drive prefixes and reserved names; prevent symlink/reparse-point escapes. Never overwrite silently. Offer rename, choose another destination or cancel. Do not auto-extract archives or execute files. Apply safe permissions where supported.

Stream to a unique `.part` file. The native service tracks bytes, digest and cancellation. Only after expected length and hash match may it atomically finalize a new output and report completion. Denial, failure or disconnect never appears as complete. Cleanup `.part` according to an explicit policy; the baseline offers no restart resume.

### Wi-Fi / LAN speed

Transfer speed is achieved local-network throughput, not the ISP's Internet speed and not merely the nominal Wi-Fi link rate. Both endpoints, access-point behavior, interference, congestion, storage and encryption overhead can affect it. Do not promise a fixed speed.

The production UI calculates an observed moving average from acknowledged transfer-byte deltas divided by monotonic elapsed time. Use a smoothed recent window (proposed 3–5 seconds). ETA is remaining bytes divided by observed rate; show “Calculating…” before enough data, and “Waiting for connection…” when no progress. Do not display infinite or negative ETA. Clarify MB/s versus Mbps; 8 megabits per second equals 1 megabyte per second before overhead.

Show total bytes, acknowledged bytes, percent, rate, ETA and Cancel. Verification is a separate final state. The supplied preview uses illustrative varying speeds and cannot measure real Wi-Fi throughput.

## 8. Security and privacy

- Use standard TLS 1.3 and a reviewed mutual authentication/pinning design. Do not implement custom encryption or disable verification globally.
- Pair through out-of-band comparison of an authenticated key fingerprint/SAS. The UI phrase must derive from the actual handshake/transcript and enough entropy; the prototype phrase is synthetic. Choose a reviewed pairing mechanism and validate its impersonation/MITM properties before implementation.
- During bootstrap, allow no application payload until both sides verify and approve. Pin the verified identity for this live session. Changed identity requires fresh verification.
- Owner grants bind exact content, recipient and session; scope is narrow, single-use and expiring.
- Keep host registration and owner authorization separate. Malicious local hosts cannot impersonate the desktop approval channel.
- Treat all incoming messages/files as untrusted. Preserve provenance; do not turn peer text into shell commands or tool permissions.
- Avoid rendered active HTML and unsafe Markdown links; escape remote names, paths and message content.
- Restrict desktop shell capabilities to specific commands and scoped file selection. No broad shell/plugin permission.
- Bind listeners only to the selected private interface, rate-limit unpaired handshakes and disclose the endpoint to the owner. A “private” subnet still requires authentication.
- No telemetry of content, secrets, keys or filenames by default. Diagnostics are session-scoped and redacted.
- RAM-only operation is not a guarantee against OS paging, crash dumps or another privileged local process; document the actual privacy boundary.

## 9. Final UI/UX specification

### Navigation

| Primary menu | Secondary menu |
|---|---|
| Discuss | Session expiry decision; All conversations |
| Agents | Claude Code · Maya; My Codex; Connect an agent |
| Context | Decision brief; Supporting attachments |
| Reviews | Pending review; Disclosure policy |
| Settings | Agent integration; LAN connection; Appearance |

Agents and context are the product's core objects. Computer addresses belong in connection details. Do not reintroduce a Git dashboard or make code diffs the main workflow.

### Grid and visual system

- Desktop: 82 px primary rail + 212 px contextual sidebar + flexible content canvas. At intermediate widths: approximately 70 px + 180 px + flexible canvas. Maintain a minimum usable content width rather than squeezing three columns onto a phone.
- At narrow widths, primary navigation becomes a wrapping horizontal group and the secondary menu becomes compact wrapping controls above content. See the mobile reference.
- Use an 8 px spacing rhythm, approximately 24–30 px main gutters, 16–18 px message padding and 6–10 px component corner radii.
- Light mode: white canvas, near-black primary rail, very light gray content surfaces and neutral borders. Dark mode reverses neutral surfaces. No green/purple brand accents.
- Body text around 13–14 px; secondary labels 11–12 px; page heading around 24–25 px. Use 400/500 weights, clear contrast and visible keyboard focus. Production validation targets WCAG AA contrast and keyboard reachability.
- Native controls, accessible names, meaningful status text and labels alongside icons. Color is never the only status indicator.

### Agent message card

Grid: avatar column + flexible content. Card header shows the agent name and owner approval/status; body shows the explanation; footer identifies sender → receiver. Distinguish outgoing/incoming with neutral fill and modest alignment offsets, not color alone. Wrap long paths and prose without clipping. At small widths, stack metadata and remove offset margins. Attachments align with the same conversation gutters and preserve author/approval provenance.

Do not invent timestamps, completion badges or delivered states in production. Use actual runtime events. The illustrative conversation in the images is synthetic.

### Composer

Message box + Attach file + Review message. The draft survives adding/removing attachments. Allow attachment-only offers. Before sending, show exact text, recipient and selected filenames/sizes. Changes after review invalidate approval. During streaming, keep message discussion usable and show a separate attachment-progress area. Cancelling an attachment does not silently undo already-delivered text.

### Review and context screens

Review screens identify whose approval is required; the demo's “Approve as Maya” is a simulation convenience, not a production ability to approve for another owner. Context brief shows topic, file reference, explanation, assumptions, evidence, constraints and unknowns. File offers show purpose, sender, manifest, destination and safe receive behavior before acceptance.

### Required production states

Disconnected, connecting, identity verification, identity mismatch, host inactive, empty inbox, awaiting owner, denied, expired, awaiting remote response, received, peer disconnected, queue full, file offered, accepted, transferring, verifying, cancelled, integrity failed, destination conflict, completed and session ended. The images cover core paths; implement explicit failure and empty states, not just the happy path.

## 10. One test scenario and acceptance criteria

### Replayable prototype scenario

Open `prototype/index.html`, then select **Run agent scenario**. The nine-stage simulated sequence is:

1. Show Codex and Claude connected to a shared topic (pairing assumed complete).
2. Codex prepares a question about the rationale behind session-expiry behavior.
3. Pause for Akash to approve the exact question.
4. Show the active Claude host receiving/preparing its reply.
5. Pause for Maya's simulated approval of the explanation/context attachment.
6. Show the received decision brief.
7. Pause for optional supporting-file acceptance.
8. Prepare Codex's context-aware follow-up and pause for Akash's approval.
9. Show successful simulated context exchange without code integration.

For composer attachments: Attach file → choose files or use the 24 MB sample → Review message + files → approve → accept as the simulated receiver → inspect varying rate/ETA → complete or cancel. The preview uses browser-provided names/sizes only; it does not read selected file bytes or transfer them. Synthetic agents and sample progress are not a live interoperability test. No recurring scheduled automation is created.

### Real acceptance test before claiming an MVP

- Run two independent computers on a reachable LAN with named host versions, no central content service and no application database.
- Verify both owners' peer approval, then exchange an approved question and reply; each message is correlated to the correct agent/topic.
- Confirm an idle host is reported honestly and that explicit polling works in the validated profile.
- Deny outbound approval and verify zero payload disclosure. Edit approved content and verify grant invalidation.
- Transfer a selected file after sender/receiver approval; compare original and completed hash/length.
- Reject traversal, changed-after-review sources, oversize envelopes, unauthorized local IPC, duplicate sends and malformed frames.
- Exercise cancel, disconnect, destination conflict, hash mismatch and session restart. Never report incomplete content as complete.
- Demonstrate bounded memory while transferring a file larger than the allowed RAM budget.
- Confirm no chat database or persistent inbox appears, and that restarting loses session history.
- Measure observed throughput/ETA under at least two LAN conditions. Do not claim a speed guarantee from the preview.

## 11. Proposed implementation phases

All production milestones remain unchecked.

| Task | Deliverable | Gate |
|---|---|---|
| [ ] P1 Contract | Protocol schemas, host profile, OS pair, consent and resource limits | Review explicit compatibility and threat model. |
| [ ] P2 Local host bridge | Agent registration, bounded RAM inbox, propose/poll/status tools | Active-host local integration tests. |
| [ ] P3 Peer link | Reviewed pairing, authenticated TLS, lifecycle and framing | Two-device identity and disconnect tests. |
| [ ] P4 Conversation/context | Questions, replies, immutable review and provenance | Positive/denial/deduplication acceptance. |
| [ ] P5 Attachments | Scoped selection, manifests, acceptance, streaming and integrity | Real file safety, cancellation and performance tests. |
| [ ] P6 Desktop UI | Monochrome screens, native IPC and accessibility | Runtime-backed states; no mocked success. |
| [ ] P7 Release validation | Installer, host compatibility matrix, security review | Reproduce the real two-host scenario. |

### Open decisions

First two operating systems and exact agent-host versions; session-only versus separately approved persistent identity; final pairing/SAS mechanism; production desktop stack confirmation; maximum file/queue limits; partial-file cleanup; exact first-host receive/poll behavior. Outbound per-request approval remains the default. Open source/free is the owner's stated intent, but a license and release process still need selection; this package does not publish a release.

## 12. Reference sources and deliverables

Technical sources checked 26 October 2026. They support mechanisms, not a claim that Secure has implemented them:

- [Tauri: embedding external binaries](https://v2.tauri.app/develop/sidecar/) — sidecar packaging.
- [Tauri: capabilities](https://v2.tauri.app/security/capabilities/) — scoped native access.
- [Go crypto/tls](https://pkg.go.dev/crypto/tls) — standard TLS and peer verification interfaces.
- [MCP transports specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports) — local stdio/HTTP transport semantics and version-sensitive integration. Pin the host-supported protocol, not “latest” blindly.

### Handoff contents

- This specification: `SECURE-IMPLEMENTATION-SPEC.md`.
- Screen index and 15 PNG images: `ui/SCREEN-GUIDE.md`, `ui/screens/`.
- Editable interactive prototype: `prototype/index.html` with bundled Lucide; no build/install needed for the simulation.
- Capture tooling and machine-readable screen manifest: `tools/`, `ui/screen-manifest.json`.
- `README.md` explains how to use the package and its limitations.

Images are implementation references, not evidence of a released product. Preserve the workflow and authorization semantics when translating them into production components.
