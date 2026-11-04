package application

import (
	"encoding/json"
	"securetunnel/internal/domain"
	"strings"
	"testing"
)

func TestAttachmentManifestFrozenAndBodyOptional(t *testing.T) {
	s, a, b := setup(t)
	manifest := domain.Manifest{TransferID: "transfer", Items: []domain.Attachment{{AttachmentID: "item", Basename: "file.txt", SHA256: strings.Repeat("a", 64), Bytes: 3}}, TotalBytes: 3}
	raw, _ := json.Marshal(map[string]string{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "topic": "File", "body": ""})
	p, err := s.ProposeWithManifest("propose_question", raw, manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Items[0].Basename = "mutated"
	if p.Manifest.Items[0].Basename != "file.txt" || p.Manifest.MessageID != p.MessageID {
		t.Fatal("manifest not frozen/bound")
	}
	var sent domain.Envelope
	s.SetSender(func(_ string, e domain.Envelope) error { sent = e; return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	if sent.Payload.Manifest.Items[0].Basename != "file.txt" {
		t.Fatal("manifest lost")
	}
	_, err = call(t, s, "host", a.AgentID, "propose_question", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "topic": "File", "body": "Q", "manifest": manifest})
	assertCode(t, err, "INVALID_PARAMS")
}
