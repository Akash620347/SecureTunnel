# Foundation component contract

Module: `securetunnel`. Go 1.25+, standard library only for bridge foundation.

## Owner IPC

Private bridge stdin/stdout uses one JSON request/response per line. Requests are bounded at 2 MiB; owner snapshot responses at 64 MiB, supporting the bounded 32 MiB retained session content plus record metadata. Host/peer frames remain 2 MiB. No logs on stdout.

Request: `{ "id": "opaque-id", "method": "snapshot", "params": {} }`.
Response: `{ "id": "opaque-id", "result": <value> }` or `{ "id": "opaque-id", "error": { "code": "STABLE_CODE", "message": "safe text" } }`.

Owner methods: `snapshot`, `register_agent`, `propose_question`, `propose_reply`, `approve_proposal`, `deny_proposal`, `cancel_operation`, `pair_peer`, `end_session`.
`pair_peer` params: `{endpoint: string, fingerprint: string}`. Fingerprints are SHA-256 of DER SPKI, 64 lowercase hex characters (separators may be normalized). Both owners enter the other fingerprint. Runtime also exposes `trust_peer` to add an inbound approved pin without dialing.

## Application core API (owned by core task)

`application.New(application.Config{OwnerLabel string}) *application.Service`.
`(*Service).Call(role string, hostID string, method string, params json.RawMessage) (any, error)`.
`(*Service).Snapshot() domain.Snapshot`.
`(*Service).SetSender(func(peerID string, envelope domain.Envelope) error)`.
`(*Service).AddPeer(peer domain.Peer)`.
`(*Service).Receive(peerID string, envelope domain.Envelope) error`.
`(*Service).SetPeerAgents(peerID string, agents []domain.Agent) error` binds authenticated advertisements to a verified peer.
`(*Service).SetHostAvailability(agentID, state string) error` tracks local helper lifecycle.
`(*Service).Acknowledge(peerID, messageID string) error` verifies the receiving peer before marking delivery.
`(*Service).Close()`.
All methods concurrency safe. Roles `owner` and `host`. Host calls bound to registered `hostID`.

Types use camelCase JSON. Snapshot fields: `sessionId`, `ownerLabel`, `ended`, `agents` (local + peer), `peers`, `proposals`, `messages`, `conversations`, `transfers` (empty if unavailable). Peer: `peerId`, `endpoint`, `fingerprint`, `state`. Agent: `agentId`, `hostKind`, `ownerLabel`, `availability`, `peerId`, `capabilities`.
Proposal: `proposalId`, `requester`, `recipientAgentId`, `topic`, `body`, `kind`, `conversationId`, `replyTo`, `fileReferences`, optional `context`, `digest`, `state`, `expiresAt`, `messageId`. A reviewed reply may answer an incoming question or reply within the same conversation and reversed participants, supporting follow-up discussion.
Message: envelope plus `state`, `receivedAt`. Envelope exact fields from spec (protocolVersion, sessionId, messageId, conversationId, replyTo, sourceAgentId, recipientAgentId, kind, payload). Payload contains `topic`, `body`, `fileReferences`, optional `context`.
`register_agent` params `{hostKind, ownerLabel}` returns Agent. `propose_question` params `{sourceAgentId, recipientAgentId, topic, body, fileReferences?}`. `propose_reply` adds `{replyTo, conversationId, context?}`. Approval/deny params `{proposalId, digest}`. Poll `{limit?}`. Status `{operationId}`. Cancel `{operationId}`.

## Peer transport API (owned by peer task)

Package `internal/adapters/peer`, independent of domain.
`NewIdentity() (*Identity, error)`; `Identity.Fingerprint string`.
`NewNode(Config{Identity *Identity, ListenAddress string, OnMessage func(peerID string, payload json.RawMessage) error, OnConnect func(Info), OnDisconnect func(peerID string)}) (*Node,error)`.
`Info{PeerID, Endpoint, Fingerprint string}`.
`(*Node).Start(context.Context) error`; `Address() string`; `Trust(fingerprint string) error`; `Connect(context.Context, endpoint, fingerprint string) (Info,error)`; `Send(peerID string, payload json.RawMessage) error`; `Close() error`.
TLS only pinned peers. Listener defaults loopback (owner must explicitly select a private LAN address). Frames use big-endian uint32 length and bounded UTF-8 JSON. Max 2 MiB. OnConnect runs for authenticated pinned peers. PeerID equals fingerprint; no domain identity claims from unverified labels.

## Runtime/client snapshot

Bridge `snapshot` result extends core snapshot with `runtime: {endpoint, fingerprint, hostEndpoint, hostToken, protocolVersion}`. Owner only may see host credentials. Native client sends/receives through Tauri `bridge_call` `{method,params}`; native state owns child process. Browser-only preview reports runtime unavailable; it never fabricates connected agents/messages.

## Host IPC / MCP (owned by root)

Host helper connects to IPv4 loopback TCP using a random session token, framed JSON requests `{token, hostId?, method, params}`. Only host methods dispatched; owner methods rejected. Registration returns hostId and must be tied to one connection. MCP uses standard newline JSON-RPC 2.0 stdio, protocol `2025-11-25` (add older negotiated versions only with tests). Tool names as spec. `secure_offer_attachments` must fail explicitly until native-scoped selected file support is wired; it may never read arbitrary paths.
