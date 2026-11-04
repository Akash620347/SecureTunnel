package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"securetunnel/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestTwentySmallFilesDoNotExhaustUntrustedHandshakeAdmission(t *testing.T) {
	a, b, aID, bID := filePair(t)
	source := t.TempDir()
	paths := make([]string, 20)
	for index := range paths {
		paths[index] = filepath.Join(source, fmt.Sprintf("file-%02d.bin", index))
		if err := os.WriteFile(paths[index], []byte{byte(index)}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	value, err := a.CallOwner("stage_attachments", raw(map[string]any{"paths": paths}))
	if err != nil {
		t.Fatal(err)
	}
	selectionID := value.(domain.Selection).SelectionID
	var ids []string
	waitUntil(t, func() bool {
		for _, selection := range a.Snapshot().Selections {
			if selection.SelectionID == selectionID && selection.State == "ready" {
				for _, item := range selection.Items {
					ids = append(ids, item.AttachmentID)
				}
				return true
			}
		}
		return false
	})
	value, err = a.CallOwner("propose_question", raw(map[string]any{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "Twenty reviewed files", "body": "", "attachmentIds": ids}))
	if err != nil {
		t.Fatal(err)
	}
	proposal := value.(domain.Proposal)
	if _, err = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": proposal.ProposalID, "digest": proposal.Digest})); err != nil {
		t.Fatal(err)
	}
	waitTransfer(t, b, proposal.Manifest.TransferID, "receiver_review")
	destination := t.TempDir()
	if _, err = b.CallOwner("accept_transfer", raw(map[string]string{"transferId": proposal.Manifest.TransferID, "directory": destination})); err != nil {
		t.Fatal(err)
	}
	waitTransfer(t, a, proposal.Manifest.TransferID, "complete")
	waitTransfer(t, b, proposal.Manifest.TransferID, "complete")
	for index := range paths {
		data, err := os.ReadFile(filepath.Join(destination, filepath.Base(paths[index])))
		if err != nil || !bytes.Equal(data, []byte{byte(index)}) {
			t.Fatalf("file %d incomplete: %v", index, err)
		}
	}
}

func TestSelectionIsAsyncFrozenAndOwnerScoped(t *testing.T) {
	r, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	path := filepath.Join(t.TempDir(), "a.txt")
	if err = os.WriteFile(path, []byte("snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := r.CallOwner("stage_attachments", raw(map[string]any{"paths": []string{path}}))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(v)
	var selection domain.Selection
	json.Unmarshal(data, &selection)
	if selection.SelectionID == "" {
		t.Fatal("no job ID")
	}
	waitUntil(t, func() bool {
		for _, s := range r.Snapshot().Selections {
			if s.SelectionID == selection.SelectionID {
				return s.State == "ready"
			}
		}
		return false
	})
	if _, err = r.callHost("", "stage_attachments", raw(map[string]any{"paths": []string{path}})); err == nil {
		t.Fatal("host staged native path")
	}
	if _, err = r.CallOwner("cancel_selection", raw(map[string]string{"selectionId": selection.SelectionID})); err != nil {
		t.Fatal(err)
	}
}
func waitTransfer(t *testing.T, r *Runtime, id, state string) domain.Transfer {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, v := range r.Snapshot().Transfers {
			if v.TransferID == id {
				if v.State == state {
					return v
				}
				if v.State == "failed" {
					t.Fatalf("transfer failed: %+v", v)
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfer did not reach %s: %+v", state, r.Snapshot().Transfers)
		}
		time.Sleep(time.Millisecond)
	}
}
func filePair(t *testing.T) (*Runtime, *Runtime, string, string) {
	t.Helper()
	a, e := New(context.Background(), Config{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	b, e := New(context.Background(), Config{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(b.Close)
	av, e := a.CallOwner("register_agent", raw(map[string]string{"hostKind": "a"}))
	if e != nil {
		t.Fatal(e)
	}
	bv, e := b.CallOwner("register_agent", raw(map[string]string{"hostKind": "b"}))
	if e != nil {
		t.Fatal(e)
	}
	_, e = b.CallOwner("trust_peer", raw(map[string]string{"fingerprint": a.identity.Fingerprint}))
	if e != nil {
		t.Fatal(e)
	}
	_, e = a.CallOwner("pair_peer", raw(map[string]string{"endpoint": b.peer.Address(), "fingerprint": b.identity.Fingerprint}))
	if e != nil {
		t.Fatal(e)
	}
	waitUntil(t, func() bool { return len(a.Snapshot().Agents) == 2 && len(b.Snapshot().Agents) == 2 })
	return a, b, av.(domain.Agent).AgentID, bv.(domain.Agent).AgentID
}
func fileOffer(t *testing.T, a, b *Runtime, aID, bID, path string) domain.Proposal {
	t.Helper()
	v, e := a.CallOwner("stage_attachments", raw(map[string]any{"paths": []string{path}}))
	if e != nil {
		t.Fatal(e)
	}
	id := v.(domain.Selection).SelectionID
	var item domain.Attachment
	waitUntil(t, func() bool {
		for _, s := range a.Snapshot().Selections {
			if s.SelectionID == id {
				if s.State == "failed" {
					t.Fatalf("selection failed: %+v", s)
				}
				if s.State == "ready" {
					item = s.Items[0]
					return true
				}
			}
		}
		return false
	})
	v, e = a.CallOwner("propose_question", raw(map[string]any{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "File", "body": "", "attachmentIds": []string{item.AttachmentID}}))
	if e != nil {
		t.Fatal(e)
	}
	p := v.(domain.Proposal)
	_, e = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": p.ProposalID, "digest": p.Digest}))
	if e != nil {
		t.Fatal(e)
	}
	waitTransfer(t, b, p.Manifest.TransferID, "receiver_review")
	return p
}
func TestActualFileNeedsReceiverConsentAndCopiesVerifiedBytes(t *testing.T) {
	a, b, aID, bID := filePair(t)
	source := filepath.Join(t.TempDir(), "payload.bin")
	content := bytes.Repeat([]byte("abc\x00xyz"), 200000)
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	p := fileOffer(t, a, b, aID, bID, source)
	id := p.Manifest.TransferID
	if v := waitTransfer(t, a, id, "offered"); v.BytesAcknowledged != 0 {
		t.Fatal("bytes before acceptance")
	}
	dest := t.TempDir()
	if _, e := b.CallOwner("accept_transfer", raw(map[string]string{"transferId": id, "directory": dest})); e != nil {
		t.Fatal(e)
	}
	incoming := waitTransfer(t, b, id, "complete")
	outgoing := waitTransfer(t, a, id, "complete")
	if incoming.BytesAcknowledged != int64(len(content)) || outgoing.BytesAcknowledged != int64(len(content)) {
		t.Fatal("progress does not match bytes")
	}
	got, e := os.ReadFile(filepath.Join(dest, "payload.bin"))
	if e != nil || !bytes.Equal(got, content) {
		t.Fatalf("bytes differ: %v", e)
	}
	copied := filepath.Join(t.TempDir(), "copy.bin")
	v, e := b.CallOwner("copy_received_file", raw(map[string]string{"transferId": id, "attachmentId": p.Manifest.Items[0].AttachmentID, "path": copied}))
	if e != nil {
		t.Fatal(e)
	}
	copyID := v.(map[string]string)["transferId"]
	waitTransfer(t, b, copyID, "complete")
	got, e = os.ReadFile(copied)
	if e != nil || !bytes.Equal(got, content) {
		t.Fatalf("copy differs: %v", e)
	}
	if _, e = b.CallOwner("delete_transfer", raw(map[string]string{"transferId": id})); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dest, "payload.bin")); e != nil {
		t.Fatal("record deletion removed final file")
	}
}
func TestTransferDeclineConflictAndCancelPreserveConsent(t *testing.T) {
	a, b, aID, bID := filePair(t)
	path := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(path, []byte("secret"), 0600)
	p := fileOffer(t, a, b, aID, bID, path)
	id := p.Manifest.TransferID
	if _, e := b.CallOwner("decline_transfer", raw(map[string]string{"transferId": id})); e != nil {
		t.Fatal(e)
	}
	waitTransfer(t, a, id, "declined")
	p = fileOffer(t, a, b, aID, bID, path)
	id = p.Manifest.TransferID
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "x.txt"), []byte("keep"), 0600)
	_, e := b.CallOwner("accept_transfer", raw(map[string]string{"transferId": id, "directory": dir}))
	if domain.Code(e) != "DESTINATION_CONFLICT" {
		t.Fatalf("conflict=%v", e)
	}
	if _, e = b.CallOwner("cancel_transfer", raw(map[string]string{"transferId": id})); e != nil {
		t.Fatal(e)
	}
	waitTransfer(t, a, id, "cancelled")
	got, _ := os.ReadFile(filepath.Join(dir, "x.txt"))
	if string(got) != "keep" {
		t.Fatal("overwritten")
	}
}
func TestTransferCancelInvalidatesUnapprovedProposalAndReleasesStage(t *testing.T) {
	a, _, aID, bID := filePair(t)
	path := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(path, []byte("Q"), 0600)
	v, e := a.CallOwner("stage_attachments", raw(map[string]any{"paths": []string{path}}))
	if e != nil {
		t.Fatal(e)
	}
	sid := v.(domain.Selection).SelectionID
	var item domain.Attachment
	waitUntil(t, func() bool {
		for _, s := range a.Snapshot().Selections {
			if s.SelectionID == sid && s.State == "ready" {
				item = s.Items[0]
				return true
			}
		}
		return false
	})
	v, e = a.CallOwner("propose_question", raw(map[string]any{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "T", "body": "Q", "attachmentIds": []string{item.AttachmentID}}))
	if e != nil {
		t.Fatal(e)
	}
	p := v.(domain.Proposal)
	if _, e = a.CallOwner("cancel_transfer", raw(map[string]string{"transferId": p.Manifest.TransferID})); e != nil {
		t.Fatal(e)
	}
	_, e = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": p.ProposalID, "digest": p.Digest}))
	if domain.Code(e) != "OPERATION_CANCELLED" {
		t.Fatalf("stale approval=%v", e)
	}
	if f, _, err := a.files.store.Open(item.AttachmentID); err == nil {
		f.Close()
		t.Fatal("stage retained")
	}
}
func TestTransferDeletionTombstoneAndSessionEndEraseViews(t *testing.T) {
	a, b, aID, bID := filePair(t)
	path := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(path, []byte("Q"), 0600)
	p := fileOffer(t, a, b, aID, bID, path)
	if _, e := b.CallOwner("delete_transfer", raw(map[string]string{"transferId": p.Manifest.TransferID})); e != nil {
		t.Fatal(e)
	}
	e := domain.Envelope{MessageID: p.MessageID, Payload: domain.Payload{Manifest: p.Manifest}}
	if err := b.receiveOffer(a.identity.Fingerprint, e); err != nil {
		t.Fatal(err)
	}
	if len(b.Snapshot().Transfers) != 0 {
		t.Fatal("deleted transfer recreated by duplicate offer")
	}
	a.Close()
	snap := a.Snapshot()
	if len(snap.Selections) != 0 || len(snap.Transfers) != 0 {
		t.Fatal("session end retained file metadata")
	}
}
func TestRealStreamingRemainsResponsiveAndCancellationRemovesPartial(t *testing.T) {
	a, b, aID, bID := filePair(t)
	path := filepath.Join(t.TempDir(), "large.bin")
	content := bytes.Repeat([]byte("stream"), 12<<20)
	if e := os.WriteFile(path, content, 0600); e != nil {
		t.Fatal(e)
	}
	p := fileOffer(t, a, b, aID, bID, path)
	id := p.Manifest.TransferID
	dest := t.TempDir()
	if _, e := b.CallOwner("accept_transfer", raw(map[string]string{"transferId": id, "directory": dest})); e != nil {
		t.Fatal(e)
	}
	waitUntil(t, func() bool {
		for _, v := range a.Snapshot().Transfers {
			if v.TransferID == id {
				return v.State == "streaming" && v.BytesAcknowledged > 0
			}
		}
		return false
	})
	v, e := a.CallOwner("propose_question", raw(map[string]string{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "Parallel", "body": "Still responsive"}))
	if e != nil {
		t.Fatal(e)
	}
	q := v.(domain.Proposal)
	if _, e = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": q.ProposalID, "digest": q.Digest})); e != nil {
		t.Fatal(e)
	}
	waitUntil(t, func() bool {
		for _, m := range b.Snapshot().Messages {
			if m.MessageID == q.MessageID {
				return true
			}
		}
		return false
	})
	if _, e = b.CallOwner("cancel_transfer", raw(map[string]string{"transferId": id})); e != nil {
		t.Fatal(e)
	}
	waitTransfer(t, a, id, "cancelled")
	waitTransfer(t, b, id, "cancelled")
	entries, e := os.ReadDir(dest)
	if e != nil || len(entries) != 0 {
		t.Fatalf("cancel left output: %v %v", entries, e)
	}
}
func TestPinnedMaliciousFileCannotFinalizeWrongDigest(t *testing.T) {
	a, b, aID, bID := filePair(t)
	manifest := domain.Manifest{TransferID: fileID(), MessageID: fileID(), Items: []domain.Attachment{{AttachmentID: fileID(), Basename: "bad.bin", SHA256: strings.Repeat("0", 64), Bytes: 3}}, TotalBytes: 3}
	envelope := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: a.core.Snapshot().SessionID, MessageID: manifest.MessageID, ConversationID: fileID(), SourceAgentID: aID, RecipientAgentID: bID, Kind: "question", Payload: domain.Payload{Topic: "Malicious hash test", Body: "", Manifest: &manifest}}
	if err := a.send(b.identity.Fingerprint, wireMessage{Type: "message", Envelope: &envelope}); err != nil {
		t.Fatal(err)
	}
	waitTransfer(t, b, manifest.TransferID, "receiver_review")
	dir := t.TempDir()
	if _, err := b.CallOwner("accept_transfer", raw(map[string]string{"transferId": manifest.TransferID, "directory": dir})); err != nil {
		t.Fatal(err)
	}
	header, _ := json.Marshal(fileHeader{TransferID: manifest.TransferID, AttachmentID: manifest.Items[0].AttachmentID, Bytes: 3})
	if err := a.peer.SendFile(context.Background(), b.identity.Fingerprint, b.peer.Address(), header, strings.NewReader("bad"), 3, nil); err == nil {
		t.Fatal("bad hash accepted")
	}
	deadline := time.Now().Add(time.Second)
	for {
		state := ""
		for _, v := range b.Snapshot().Transfers {
			if v.TransferID == manifest.TransferID {
				state = v.State
			}
		}
		if state == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state=%s", state)
		}
		time.Sleep(time.Millisecond)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unverified output retained: %v %v", entries, err)
	}
}
func TestDeletionAndDenialReleaseStagedSources(t *testing.T) {
	for _, method := range []string{"deny_proposal", "delete_proposal", "delete_conversation", "delete_agent", "disconnect_peer"} {
		t.Run(method, func(t *testing.T) {
			a, _, aID, bID := filePair(t)
			path := filepath.Join(t.TempDir(), "secret.txt")
			os.WriteFile(path, []byte("private"), 0600)
			v, e := a.CallOwner("stage_attachments", raw(map[string]any{"paths": []string{path}}))
			if e != nil {
				t.Fatal(e)
			}
			sid := v.(domain.Selection).SelectionID
			var item domain.Attachment
			waitUntil(t, func() bool {
				for _, s := range a.Snapshot().Selections {
					if s.SelectionID == sid && s.State == "ready" {
						item = s.Items[0]
						return true
					}
				}
				return false
			})
			v, e = a.CallOwner("propose_question", raw(map[string]any{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "T", "body": "", "attachmentIds": []string{item.AttachmentID}}))
			if e != nil {
				t.Fatal(e)
			}
			p := v.(domain.Proposal)
			args := map[string]string{}
			switch method {
			case "deny_proposal":
				args["proposalId"] = p.ProposalID
				args["digest"] = p.Digest
			case "delete_proposal":
				args["proposalId"] = p.ProposalID
			case "delete_conversation":
				args["conversationId"] = p.ConversationID
			case "delete_agent":
				args["agentId"] = aID
			case "disconnect_peer":
				for _, peer := range a.Snapshot().Peers {
					args["peerId"] = peer.PeerID
				}
			}
			if _, e = a.CallOwner(method, raw(args)); e != nil {
				t.Fatal(e)
			}
			if f, _, err := a.files.store.OpenContext(context.Background(), item.AttachmentID); err == nil {
				f.Close()
				t.Fatal("source survives owner revocation")
			}
		})
	}
}
func TestEmptyAndMultipleFilesFinalizeEveryReviewedItem(t *testing.T) {
	a, b, aID, bID := filePair(t)
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	second := filepath.Join(dir, "data.txt")
	os.WriteFile(empty, nil, 0600)
	os.WriteFile(second, []byte("data"), 0600)
	v, e := a.CallOwner("stage_attachments", raw(map[string]any{"paths": []string{empty, second}}))
	if e != nil {
		t.Fatal(e)
	}
	sid := v.(domain.Selection).SelectionID
	var ids []string
	waitUntil(t, func() bool {
		for _, s := range a.Snapshot().Selections {
			if s.SelectionID == sid && s.State == "ready" {
				for _, item := range s.Items {
					ids = append(ids, item.AttachmentID)
				}
				return true
			}
		}
		return false
	})
	v, e = a.CallOwner("propose_question", raw(map[string]any{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "Two files", "body": "", "attachmentIds": ids}))
	if e != nil {
		t.Fatal(e)
	}
	p := v.(domain.Proposal)
	if _, e = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})); e != nil {
		t.Fatal(e)
	}
	id := p.Manifest.TransferID
	waitTransfer(t, b, id, "receiver_review")
	destination := t.TempDir()
	if _, e = b.CallOwner("accept_transfer", raw(map[string]string{"transferId": id, "directory": destination})); e != nil {
		t.Fatal(e)
	}
	waitTransfer(t, a, id, "complete")
	waitTransfer(t, b, id, "complete")
	got, e := os.ReadFile(filepath.Join(destination, "empty.txt"))
	if e != nil || len(got) != 0 {
		t.Fatal("empty file missing")
	}
	got, e = os.ReadFile(filepath.Join(destination, "data.txt"))
	if e != nil || string(got) != "data" {
		t.Fatal("second file missing")
	}
}
