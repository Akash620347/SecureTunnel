# File transfer component interfaces

Phase A verified before file implementation starts. Existing module `securetunnel`; no central service/database/history. Owner consent is per operation. Work in separate packages with these interfaces; communicate necessary changes.

## Safe file primitives — `internal/adapters/files`

Independent of domain. `Item{AttachmentID,Basename,SHA256 string; Bytes int64}` with camelCase JSON.

- `NewStore() (*Store,error)`: private per-session staging directory, no original file modification.
- `(*Store).Stage(ctx context.Context,path string) (Item,error)`: owner-selected regular file only, <=2GiB; copy in <=256KiB chunks, reject changed source, freeze snapshot/digest; cancellation cleanup. Must be run in a background manager job, not hold owner IPC.
- `(*Store).OpenContext(ctx context.Context,id string) (*os.File,Item,error)`: verify staged snapshot without holding the shared store lock; cancellation/remove/close interrupt verification. `Open(id)` remains a compatibility wrapper. No arbitrary path lookup by host/peer. Caller closes file.
- `(*Store).Remove(id string) error`; `Close() error`: remove only owned temporary outputs; context cancellation/closed store prevents late stages surviving cleanup.
- `NewReceiver(directory string,item Item) (*Receiver,error)`: approved native-selected directory, safe basename only, exclusive random .part, scoped os.Root operations, no overwrite/reparse escape.
- Receiver implements `Write([]byte)(int,error)`, `ExpectedBytes() int64`, `FinishContext(ctx)error` (cancellable exact size/hash then exclusive atomic finalization), compatible `Finish()error`, `Abort()error`, `Path()string` (final owner-only path).
- `CopyVerified(ctx context.Context,sourcePath,destinationPath string,item Item) error`: save a copy of a completed accepted attachment through the same exclusive verification/finalization rules. Never overwrite the chosen destination.

Stable coded errors (use domain.Error or equivalent code/message JSON) for unsafe names, conflicts, changed source, integrity, size/cancel/session errors. Symlinks and special source files rejected. No archive extraction or execution. Temp content lifecycle must be documented.

## Binary peer lane — `internal/adapters/peer`

Reuse existing Node TLS1.3 identity and owner-approved pins. Keep existing JSON control channel unchanged. Add ALPN `secure-lan/file/1` on the same listener, alongside `secure-lan/1`; no second port required. Existing clients without ALPN remain control compatible.

```
type FileSink interface {
  Write([]byte)(int,error)
  ExpectedBytes() int64
  Finish() error
  Abort() error
}
Config.OnFile func(peerID string,header json.RawMessage)(FileSink,error)
(*Node).SendFile(ctx context.Context,peerID,endpoint string,header json.RawMessage,source io.Reader,total int64,onAck func(int64)) error
```

Header JSON is small and contains `{transferId,attachmentId,bytes}`. Receiver callback validates peer, frozen manifest, owner acceptance and single-use attachment before returning sink. Transport returns ready/error BEFORE sender sends any file bytes. Do not install a file lane as a new control peer or replace its link.

Chunks: uint32 big-endian length, 1..256KiB raw binary; receiver returns uint64 cumulative acknowledged bytes after successful sink Write. Zero chunk terminates; Finish verifies total+SHA before final framed JSON `{complete:true}` or coded error. Sender reads exactly total bytes, refuses changed/extra source data, and waits for verified final result before reporting complete. Empty files allowed. 2 concurrent file lanes; per-frame deadlines refreshed; context/end-session/disconnect closes streams and aborts sink. Respect pin revocation even during handshake. No JSON/base64 file content.

## Runtime orchestration — root runtime/core integrator

Integrator owns Go domain/application/runtime transfer changes and new `internal/transfers` if useful; not peer/files packages. Snapshot adds `selections` and real `transfers` to owner result.

Selection: `{selectionId,state,items:[Item],errorCode?,errorMessage?}`; state preparing/ready/cancelled/failed. `stage_attachments{paths:[]}` is PRIVATE OWNER IPC, generated only by native dialog. It immediately returns a selection job; staging runs asynchronously. `cancel_selection{selectionId}`, `remove_attachment{attachmentId}` and snapshot show progress/results. Bound selected jobs/handles, metadata and expiry.

Frontend proposal adds `attachmentIds:[]`. Runtime resolves owner-scoped staged IDs and freezes manifest before core review; reject fabricated external manifests. Proposal and payload add optional `manifest:{transferId,messageId,items:[Item],totalBytes}`. Digest includes manifest; attachment-only proposals allowed. Exact recipient/source/topic still required. Owner approve sends text+offer only, never file bytes before acceptance. Deny/delete/expiry/session end releases owned stages/cancels affected streams.

Receiver owner methods: `accept_transfer{transferId,directory}` (directory provided only by native folder picker), `decline_transfer{transferId}`, `cancel_transfer{transferId}`, `delete_transfer{transferId}`, private `copy_received_file{transferId,attachmentId,path}` (only native Save As supplies path). Deletion removes transfer metadata/temporary outputs; already accepted final files stay ordinary files, never silently deleted. Copy only an owned completed incoming file and reverify bytes.

Transfer owner view: `{transferId,messageId,peerId,direction,state,items,totalBytes,bytesAcknowledged,rateBytesPerSecond,etaSeconds?,errorCode?,errorMessage?}`. Directions incoming/outgoing/local (verified Save a copy jobs). States sender_review/offered/receiver_review/accepted/streaming/verifying/complete/declined/cancelled/failed. Calculate actual rates from acknowledged bytes and elapsed monotonic time; no synthetic progress. Local copy progress stays at zero until verification finishes. Optional owner destination display; never expose full native paths to peer/host.

Peer control wire may add types transfer_accept, transfer_decline, transfer_cancel and verified endpoint advertisement. Both directions know the peer's LISTENING endpoint from authenticated advertisement; do not use incoming ephemeral socket port for a file dial. Validate advertised endpoint against pinned peer on actual TLS dial. Preserve conversation responsiveness while lanes stream. End/disconnect cancels transfer contexts and cleans partial/staged outputs.

## Native/frontend — root

Native `bridge_call` intercepts `select_attachments` (file picker), `accept_transfer` (folder picker) and `save_received_file` (Save As), strips/rejects any frontend-supplied paths and invokes private Go owner methods with actual picker results. Cancellation is normal (no false success). Use Tauri dialog Rust extension with narrowly scoped owner interface; no general JS filesystem/shell plugin access.

UI: Attach files, pending selection + removable files, exact review manifest, incoming Accept & download / Decline, real progress + Cancel, complete-file Save a copy, Delete transfer record. Discussion remains usable during streaming. Owner-selected temporary snapshots are explicitly disclosed and removed on normal cancellation/expiry/session end. Crashes may leave private temp files; no hidden chat history or automatic resume.
