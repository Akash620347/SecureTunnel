package interop

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"securetunnel/internal/domain"
	"testing"
	"time"
)

func processFilesSnapshot(t *testing.T, p *process) domain.Snapshot {
	t.Helper()
	var s domain.Snapshot
	if e := json.Unmarshal(p.rpc(t, "snapshot", map[string]any{}, false), &s); e != nil {
		t.Fatal(e)
	}
	return s
}
func processFileState(t *testing.T, p *process, id, state string) domain.Transfer {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		for _, v := range processFilesSnapshot(t, p).Transfers {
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
			t.Fatalf("transfer did not reach %s", state)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func TestTwoBridgeProcessesTransferRealBinaryOnlyAfterAcceptance(t *testing.T) {
	root, e := filepath.Abs(filepath.Join("..", ".."))
	if e != nil {
		t.Fatal(e)
	}
	suffix := ""
	if goruntime.GOOS == "windows" {
		suffix = ".exe"
	}
	bin := filepath.Join(t.TempDir(), "secure-bridge"+suffix)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, filepath.Join(goruntime.GOROOT(), "bin", "go"+suffix), "build", "-o", bin, "./cmd/secure-bridge")
	command.Dir = root
	if out, e := command.CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	a := start(t, bin, []string{"--owner", "Sender"}, nil)
	b := start(t, bin, []string{"--owner", "Receiver"}, nil)
	as, bs := snap(t, a), snap(t, b)
	var aa, ba domain.Agent
	json.Unmarshal(a.rpc(t, "register_agent", map[string]string{"hostKind": "a"}, false), &aa)
	json.Unmarshal(b.rpc(t, "register_agent", map[string]string{"hostKind": "b"}, false), &ba)
	b.rpc(t, "trust_peer", map[string]string{"fingerprint": as.Runtime.Fingerprint}, false)
	a.rpc(t, "pair_peer", map[string]string{"endpoint": bs.Runtime.Endpoint, "fingerprint": bs.Runtime.Fingerprint}, false)
	until(t, a, func(s snapshot) bool { return len(s.Agents) == 2 })
	until(t, b, func(s snapshot) bool { return len(s.Agents) == 2 })
	source := filepath.Join(t.TempDir(), "real.bin")
	content := bytes.Repeat([]byte{0, 1, 2, 3, 255, 0, 65}, 200000)
	if e := os.WriteFile(source, content, 0600); e != nil {
		t.Fatal(e)
	}
	var job domain.Selection
	json.Unmarshal(a.rpc(t, "stage_attachments", map[string]any{"paths": []string{source}}, false), &job)
	var item domain.Attachment
	deadline := time.Now().Add(8 * time.Second)
	for item.AttachmentID == "" {
		for _, s := range processFilesSnapshot(t, a).Selections {
			if s.SelectionID == job.SelectionID {
				if s.State == "failed" {
					t.Fatalf("stage failed: %+v", s)
				}
				if s.State == "ready" {
					item = s.Items[0]
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("stage timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
	var p domain.Proposal
	json.Unmarshal(a.rpc(t, "propose_question", map[string]any{"sourceAgentId": aa.AgentID, "recipientAgentId": ba.AgentID, "topic": "Real file", "body": "", "attachmentIds": []string{item.AttachmentID}}, false), &p)
	if p.Manifest == nil {
		t.Fatal("no manifest")
	}
	a.rpc(t, "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest}, false)
	id := p.Manifest.TransferID
	processFileState(t, b, id, "receiver_review")
	if v := processFileState(t, a, id, "offered"); v.BytesAcknowledged != 0 {
		t.Fatal("bytes sent before receiver acceptance")
	}
	destination := t.TempDir()
	b.rpc(t, "accept_transfer", map[string]string{"transferId": id, "directory": destination}, false)
	processFileState(t, a, id, "complete")
	v := processFileState(t, b, id, "complete")
	if v.BytesAcknowledged != int64(len(content)) {
		t.Fatal("false acknowledged count")
	}
	got, e := os.ReadFile(filepath.Join(destination, "real.bin"))
	if e != nil || !bytes.Equal(got, content) {
		t.Fatalf("two-process file mismatch: %v", e)
	}
}
