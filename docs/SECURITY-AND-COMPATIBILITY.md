# Security and compatibility profile

Development profile, 26 October 2026. This is a foundation, not a release security assessment.

## Session and local access

All identities, proposals, approvals, messages, deduplication and inboxes are RAM-only. A restart creates a new Ed25519 identity and discards session state. There is no chat store, database, durable queue, telemetry or model API key. OS paging, privileged processes and crash dumps remain outside this privacy boundary.

The owner controls the bridge's private stdin/stdout through the native shell. The frontend invokes an allowlisted native command; it does not receive a browser-accessible administration port. A host helper uses a different framed loopback TCP listener and a fresh 256-bit session token. The host interface rejects all owner commands and binds registration to its connection. The token authorizes local host access and must be shared only with intended host processes. It is not an approval credential.

## Pairing

The default listener is loopback. To use a LAN, explicitly set `SECURE_LISTEN_ADDRESS` to this computer's private IPv4 address and a chosen port before starting Secure. Wildcard/public binding is rejected. No hosted discovery or automatic firewall changes occur.

Both owners compare all 64 hexadecimal characters of SHA-256 over the actual certificate's DER SubjectPublicKeyInfo through a trusted independent channel. Each owner enters the other's fingerprint. The receiving owner uses **Trust fingerprint** first; the initiating owner then connects using the peer's endpoint and fingerprint. This is manual public-key pinning; there is no synthetic short phrase and no trust-on-first-use. A new identity requires new approval.

TLS 1.3 proves possession of the pinned private key. Verification checks the exact SPKI pin, certificate validity and self-signature; there is no public-PKI hostname claim for these session certificates. No Secure application messages are processed for an unapproved peer. TLS identity pinning and the UI pairing flow still require independent security review before release.

## Disclosure and resources

Proposals freeze exact text, topic, references, context, recipient and session. The owner returns the displayed digest for a single-use approval that expires after ten minutes. Agents cannot approve. Incoming content is untrusted external data, rendered as text; it grants no execution permissions.

Body limit: 64 KiB UTF-8. Context limit: 1 MiB with at most 32 nested containers (including its root object). Peer/host control frames and owner requests: 2 MiB maximum, checked before allocation. Encoded envelopes must also fit the frame, so heavily escaped content can reach the wire limit before a raw-field limit. Per-peer pending/inbox operations: 32. Local registrations and peer advertisements: 32 agents each. Retained session records: 4096; encoded retained data: 32 MiB. Limits refuse new work without evicting live deduplication records. End the session and start another when its retention limit is reached.

The owner snapshot response has a separate 64 MiB bound so an otherwise valid session cannot break native IPC as history grows. Inbox polling returns a byte-budgeted batch and leaves remaining messages queued. Authenticated host helpers may idle and resume polling; incomplete frames still expire. The encoded session budget reserves 2 MiB for bounded file metadata (64 transfer records and 32 selection jobs).

## Files and lifecycle controls

Only native owner dialogs can select source files and destinations. Renderer-supplied paths and host path requests are refused. The native window binds dialogs to its bridge generation, so a selection cannot cross into a replaced session. End/start session replaces only the private bridge, not the app; normal reset/shutdown asks the bridge to clean up before terminating it.

Selected regular files are copied into a private `secure-staging-*` temporary directory with read-only staged snapshots, SHA-256 and random scoped handles. Maximum: 20 files per offer, 2 GiB per file. Source changes/symlinks/special files and unsafe basenames are rejected. Frozen manifests are included in the single-use disclosure digest. No bytes stream before both outbound approval and receiving-owner destination acceptance.

Files use a separate TLS1.3 binary lane on the same pinned listener, ALPN `secure-lan/file/1`, bounded to two active lanes and 256 KiB chunks. Cumulative receiver acknowledgements drive progress. Final verification has heartbeat frames, not synthetic completion. Verification and staging are cancellable without holding shared locks during whole-file disk reads.

Receivers use approved directory handles (`os.Root`), unique exclusive partial files, length/hash verification and atomic no-overwrite linking. Traversal, absolute/drive/ADS paths, reserved Windows names and destination conflicts are refused. Cancellation removes unfinished outputs; completed accepted files remain ordinary local files. Saving a copy re-verifies bytes and also never overwrites an existing target. Files are not extracted, opened or executed.

Current atomic finalization requires a destination filesystem that supports hard links. Unsupported destinations fail without overwriting existing data; choose another local folder.

Temporary staging is explicitly disclosed by the composer and cleaned on normal cancellation/expiry, deletion, session end and shutdown. An abrupt crash or forced process termination can leave private staged files or partial outputs; no automatic resume or hidden message store is reconstructed. OS/user access to temporary plaintext is part of the local privacy boundary.

Deletion removes this computer's records, cancels associated pending disclosures and revokes appropriate host/peer authority. It cannot retract the teammate's already-disclosed copy. Disconnect closes TLS and forgets the pin. Completed downloads are not silently deleted when their UI record is removed. Host-initiated filesystem selection is still unsupported: use the desktop composer for files.

Context numbers must retain their decimal value through the desktop's IEEE 754 shortest-decimal round trip. Unsafe high-precision identifiers should be quoted strings. Numeric tokens are bounded to 128 characters and exponent magnitude 1024; non-finite values and unpaired Unicode surrogate escapes are rejected. Valid surrogate pairs and ordinary decimal/exponent forms remain supported.

## Compatibility matrix

| Component | Profile | Evidence |
|---|---|---|
| Windows x64 | Development target | Verify native build and automated tests in `VALIDATION.md` |
| Second OS | Not yet validated | Release gate |
| MCP stdio | Protocol `2025-11-25`; explicit polling | Protocol tests and process integration tests |
| Codex | Adapter shape available; exact host version unvalidated | Real host acceptance remains open |
| Claude Code | Adapter shape available; exact host version unvalidated | Real host acceptance remains open |
| Idle wake-up | Not supported | Owner/host must resume and poll |
| Real LAN / two computers | Not yet validated | Local two-process evidence is recorded separately |

The design's referenced MCP `2026-07-28` profile was not assumed compatible. The implementation explicitly returns `2025-11-25` during negotiation; a client that does not support it must disconnect.

Technical references checked during implementation: [MCP stdio transport](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports), [MCP lifecycle and version negotiation](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle), [Go TLS](https://pkg.go.dev/crypto/tls), [Tauri sidecars](https://v2.tauri.app/develop/sidecar/), [Tauri capabilities](https://v2.tauri.app/security/capabilities/), [Tauri native dialogs](https://v2.tauri.app/plugin/dialog/).
