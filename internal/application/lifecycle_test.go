package application

import (
	"fmt"
	"securetunnel/internal/domain"
	"testing"
)

func TestOwnerDeletionRevokesAuthorityAndPendingDisclosures(t *testing.T) {
	s, a, b := setup(t)
	other := mustCall(t, s, "owner", "", "register_agent", map[string]string{"hostKind": "other"}).(domain.Agent)
	p := propose(t, s, a, b, "private")
	for _, method := range []string{"delete_agent", "delete_conversation", "delete_proposal", "delete_message", "disconnect_peer"} {
		_, err := call(t, s, "host", a.AgentID, method, map[string]string{})
		assertCode(t, err, "FORBIDDEN")
	}
	_, err := call(t, s, "owner", "", "delete_agent", map[string]string{"agentId": b.AgentID})
	assertCode(t, err, "FORBIDDEN")
	mustCall(t, s, "owner", "", "delete_agent", map[string]string{"agentId": a.AgentID})
	_, err = call(t, s, "host", a.AgentID, "inbox_poll", map[string]string{})
	assertCode(t, err, "HOST_INACTIVE")
	_, err = call(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "NOT_FOUND")
	snap := s.Snapshot()
	if len(snap.Agents) != 2 || len(snap.Proposals) != 0 || len(snap.Conversations) != 0 {
		t.Fatalf("retained deleted state: %+v", snap)
	}
	mustCall(t, s, "host", other.AgentID, "inbox_poll", map[string]string{})
}
func TestConversationDeletionRejectsLateTrafficAndPreservesOtherHistory(t *testing.T) {
	s, a, b := setup(t)
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "q", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	p := propose(t, s, a, b, "independent")
	mustCall(t, s, "owner", "", "delete_conversation", map[string]string{"conversationId": "c"})
	e.MessageID = "late"
	assertCode(t, s.Receive("peer-b", e), "NOT_FOUND")
	inbox := mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]string{}).([]domain.Message)
	if len(inbox) != 0 {
		t.Fatal(inbox)
	}
	if len(s.Snapshot().Proposals) != 1 {
		t.Fatal("independent proposal removed")
	}
	mustCall(t, s, "owner", "", "delete_proposal", map[string]string{"proposalId": p.ProposalID})
	if len(s.Snapshot().Proposals) != 0 {
		t.Fatal("proposal remains")
	}
	mustCall(t, s, "owner", "", "disconnect_peer", map[string]string{"peerId": "peer-b"})
	if len(s.Snapshot().Peers) != 0 || len(s.Snapshot().Agents) != 1 {
		t.Fatal("peer remains")
	}
}
func TestDeletedConversationNotRecreatedBySendCompletion(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Q")
	s.SetSender(func(string, domain.Envelope) error {
		mustCall(t, s, "owner", "", "delete_conversation", map[string]string{"conversationId": p.ConversationID})
		return nil
	})
	_, _ = call(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	snap := s.Snapshot()
	if len(snap.Messages) != 0 || len(snap.Proposals) != 0 {
		t.Fatalf("resurrected: %+v", snap)
	}
}
func TestDeleteMessageInvalidatesRepliesAndAcknowledgements(t *testing.T) {
	s, a, b := setup(t)
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "q", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	p := mustCall(t, s, "host", a.AgentID, "propose_reply", map[string]string{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "conversationId": "c", "replyTo": "q", "topic": "T", "body": "R"}).(domain.Proposal)
	mustCall(t, s, "owner", "", "delete_message", map[string]string{"messageId": "q"})
	_, err := call(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "NOT_FOUND")
	if len(s.Snapshot().Messages) != 0 || len(s.Snapshot().Conversations) != 1 {
		t.Fatal("incorrect removal")
	}
	assertCode(t, s.Acknowledge("peer-b", "q"), "NOT_FOUND")
}
func TestDisconnectCancelsOnlyAffectedPendingApprovals(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Q")
	s.AddPeer(domain.Peer{PeerID: "peer-c", State: "verified"})
	c := domain.Agent{AgentID: "agent-c", HostKind: "other", Availability: "polling"}
	if err := s.SetPeerAgents("peer-c", []domain.Agent{c}); err != nil {
		t.Fatal(err)
	}
	independent := propose(t, s, a, c, "other")
	mustCall(t, s, "owner", "", "disconnect_peer", map[string]string{"peerId": "peer-b"})
	s.AddPeer(domain.Peer{PeerID: "peer-b", State: "verified"})
	if err := s.SetPeerAgents("peer-b", []domain.Agent{b}); err != nil {
		t.Fatal(err)
	}
	_, err := call(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "OPERATION_CANCELLED")
	s.SetSender(func(string, domain.Envelope) error { return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": independent.ProposalID, "digest": independent.Digest})
	found := false
	for _, agent := range s.Snapshot().Agents {
		if agent.AgentID == b.AgentID {
			found = true
		}
	}
	if !found {
		t.Fatal("repaired agent missing from snapshot")
	}
}
func TestTerminalProposalRemovalDoesNotReappearOnAcknowledgementOrDisconnect(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Q")
	s.SetSender(func(string, domain.Envelope) error { return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	mustCall(t, s, "owner", "", "delete_proposal", map[string]string{"proposalId": p.ProposalID})
	s.AddPeer(domain.Peer{PeerID: "peer-b", State: "closed"})
	if len(s.Snapshot().Proposals) != 0 {
		t.Fatal("deleted proposal resurrected by disconnect")
	}
	s.AddPeer(domain.Peer{PeerID: "peer-b", State: "verified"})
	if err := s.Acknowledge("peer-b", p.MessageID); err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Proposals) != 0 {
		t.Fatal("deleted proposal resurrected by ack")
	}
}

func TestConversationTombstonesAndDedupRemainBounded(t *testing.T) {
	s, a, b := setup(t)
	s.deletedConversations = make(map[string]bool, maxRecords)
	for i := 0; i < maxRecords; i++ {
		s.deletedConversations[fmt.Sprint(i)] = true
	}
	_, err := call(t, s, "host", a.AgentID, "propose_question", map[string]string{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "topic": "T", "body": "Q"})
	assertCode(t, err, "QUEUE_FULL")
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "q", ConversationID: "new", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	assertCode(t, s.Receive("peer-b", e), "QUEUE_FULL")
	s.deletedConversations = make(map[string]bool)
	for i := 0; i < maxRecords; i++ {
		s.dedup[fmt.Sprint(i)] = "digest"
	}
	assertCode(t, s.Receive("peer-b", e), "QUEUE_FULL")
}
func TestWithdrawnAgentInvalidatesOldApprovalEvenIfReadvertised(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Q")
	if err := s.SetPeerAgents("peer-b", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPeerAgents("peer-b", []domain.Agent{b}); err != nil {
		t.Fatal(err)
	}
	_, err := call(t, s, "owner", "", "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "OPERATION_CANCELLED")
}
