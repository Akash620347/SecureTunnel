package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestIndependentSessionsPairAndOnlyDiscloseAfterApproval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := New(ctx, Config{OwnerLabel: "Akash"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(ctx, Config{OwnerLabel: "Maya"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	register := func(r *Runtime, kind, owner string) string {
		value, err := r.CallOwner("register_agent", raw(map[string]string{"hostKind": kind, "ownerLabel": owner}))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(value)
		var agent struct {
			AgentID string `json:"agentId"`
		}
		json.Unmarshal(data, &agent)
		return agent.AgentID
	}
	aID := register(a, "Codex", "Akash")
	bID := register(b, "Claude Code", "Maya")
	if _, err = b.CallOwner("trust_peer", raw(map[string]string{"fingerprint": a.identity.Fingerprint})); err != nil {
		t.Fatal(err)
	}
	if _, err = a.CallOwner("pair_peer", raw(map[string]string{"endpoint": b.peer.Address(), "fingerprint": b.identity.Fingerprint})); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(a.core.Snapshot().Agents) < 2 || len(b.core.Snapshot().Agents) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("peer agents were not advertised")
		}
		time.Sleep(time.Millisecond)
	}
	value, err := a.CallOwner("propose_question", raw(map[string]string{"sourceAgentId": aID, "recipientAgentId": bID, "topic": "Expiry", "body": "Why did the expiry behavior change?"}))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(value)
	var proposal struct {
		ProposalID string `json:"proposalId"`
		Digest     string `json:"digest"`
	}
	json.Unmarshal(data, &proposal)
	if len(b.core.Snapshot().Messages) != 0 {
		t.Fatal("unapproved payload reached receiver")
	}
	if _, err = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": proposal.ProposalID, "digest": proposal.Digest})); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for len(b.core.Snapshot().Messages) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("approved message not received")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err = a.CallOwner("approve_proposal", raw(map[string]string{"proposalId": proposal.ProposalID, "digest": proposal.Digest})); err == nil {
		t.Fatal("approval reused")
	}
	if len(b.core.Snapshot().Messages) != 1 {
		t.Fatal("duplicate delivery")
	}
}
func raw(value any) json.RawMessage { data, _ := json.Marshal(value); return data }
