package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"securetunnel/internal/domain"
)

func call(t *testing.T, s *Service, role, host, method string, params any) (any, error) {
	t.Helper()
	b, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return s.Call(role, host, method, b)
}

func mustCall(t *testing.T, s *Service, role, host, method string, params any) any {
	t.Helper()
	v, err := call(t, s, role, host, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return v
}

func setup(t *testing.T) (*Service, domain.Agent, domain.Agent) {
	t.Helper()
	s := New(Config{OwnerLabel: "Akash"})
	t.Cleanup(s.Close)
	local := mustCall(t, s, "owner", "", "register_agent", map[string]any{"hostKind": "codex", "ownerLabel": "Akash"}).(domain.Agent)
	s.AddPeer(domain.Peer{PeerID: "peer-b", Fingerprint: strings.Repeat("a", 64), State: "verified"})
	remote := domain.Agent{AgentID: "remote-agent", HostKind: "claude", OwnerLabel: "Maya", Availability: "polling", Capabilities: []string{"question", "reply"}}
	if err := s.SetPeerAgents("peer-b", []domain.Agent{remote}); err != nil {
		t.Fatal(err)
	}
	remote.PeerID = "peer-b"
	return s, local, remote
}

func propose(t *testing.T, s *Service, local, remote domain.Agent, body string) domain.Proposal {
	t.Helper()
	return mustCall(t, s, "host", local.AgentID, "propose_question", map[string]any{"sourceAgentId": local.AgentID, "recipientAgentId": remote.AgentID, "topic": "Expiry", "body": body, "fileReferences": []string{"session.go"}}).(domain.Proposal)
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	if domain.Code(err) != code {
		t.Fatalf("error = %v (%s), want %s", err, domain.Code(err), code)
	}
}

// Removing the role guard would allow a registered host to approve its own disclosure.
func TestHostCannotApproveOrImpersonateAnotherHost(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Why?")
	_, err := call(t, s, "host", a.AgentID, "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "FORBIDDEN")
	_, err = call(t, s, "host", "not-registered", "propose_question", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": "secret", "topic": "T"})
	assertCode(t, err, "HOST_INACTIVE")
	_, err = call(t, s, "host", a.AgentID, "propose_question", map[string]any{"sourceAgentId": "other", "recipientAgentId": b.AgentID, "body": "secret", "topic": "T"})
	assertCode(t, err, "FORBIDDEN")
}

// A mutable returned slice must not change the content sent after approval.
func TestProposalAndSnapshotAreFrozenCopies(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Exact text")
	p.FileReferences[0] = "secret.txt"
	snapshot := s.Snapshot()
	snapshot.Proposals[0].Body = "changed"
	snapshot.Proposals[0].FileReferences[0] = "other.txt"
	var sent domain.Envelope
	s.SetSender(func(peer string, e domain.Envelope) error { sent = e; return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	if sent.Payload.Body != "Exact text" || sent.Payload.FileReferences[0] != "session.go" {
		t.Fatalf("mutated disclosure: %+v", sent)
	}
	if sent.RecipientAgentID != b.AgentID || sent.SessionID != s.Snapshot().SessionID {
		t.Fatal("incorrect binding")
	}
}

// Atomic consumption prevents duplicate owner clicks from producing two deliveries.
func TestApprovalIsSingleUseAndDoesNotHoldStateLockWhileSending(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Why?")
	var sends atomic.Int32
	s.SetSender(func(_ string, _ domain.Envelope) error { sends.Add(1); _ = s.Snapshot(); return nil })
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sender ran under state lock")
	}
	if sends.Load() != 1 {
		t.Fatalf("sent %d times", sends.Load())
	}
}

// Missing digest, changed digest and expiry must all leave content undisclosed.
func TestApprovalChecksDigestDenialAndExpiry(t *testing.T) {
	s, a, b := setup(t)
	clock := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	var sends int
	s.SetSender(func(string, domain.Envelope) error { sends++; return nil })
	p := propose(t, s, a, b, "Why?")
	_, err := call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": "wrong"})
	assertCode(t, err, "CONTENT_CHANGED")
	mustCall(t, s, "owner", "", "deny_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	_, err = call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "APPROVAL_DENIED")
	p = propose(t, s, a, b, "Second")
	clock = clock.Add(10 * time.Minute)
	_, err = call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "APPROVAL_EXPIRED")
	if sends != 0 {
		t.Fatal("disclosed unapproved content")
	}
}

// Peer state and byte limits must prevent creating sendable proposals.
func TestVerifiedRecipientAndMessageBounds(t *testing.T) {
	s, a, b := setup(t)
	for _, body := range []string{strings.Repeat("x", 65537), strings.Repeat("界", 21846)} {
		_, err := call(t, s, "host", a.AgentID, "propose_question", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": body, "topic": "T"})
		assertCode(t, err, "SIZE_LIMIT")
	}
	s.AddPeer(domain.Peer{PeerID: "peer-b", State: "disconnected"})
	_, err := call(t, s, "host", a.AgentID, "propose_question", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": "Why?", "topic": "T"})
	assertCode(t, err, "PEER_UNVERIFIED")
}

// Deliveries are correlated, verified, host-scoped and deduplicated for this session.
func TestReceiveDedupInboxAndCorrelatedReply(t *testing.T) {
	s, a, b := setup(t)
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "remote-session", MessageID: "q-1", ConversationID: "c-1", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "Expiry", Body: "Why?", FileReferences: []string{"session.go"}}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	inbox := mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{"limit": 8}).([]domain.Message)
	if len(inbox) != 1 || inbox[0].MessageID != "q-1" {
		t.Fatalf("inbox: %+v", inbox)
	}
	ctx := json.RawMessage(`{"explanation":"Expiry is deliberate","assumptions":["ten minutes"]}`)
	p := mustCall(t, s, "host", a.AgentID, "propose_reply", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": "Ten minutes", "topic": "Expiry", "replyTo": "q-1", "conversationId": "c-1", "context": ctx}).(domain.Proposal)
	var sent domain.Envelope
	s.SetSender(func(_ string, e domain.Envelope) error { sent = e; return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	if sent.ReplyTo != "q-1" || sent.ConversationID != "c-1" || string(sent.Payload.Context) != string(ctx) {
		t.Fatalf("reply correlation/context lost: %+v", sent)
	}
	forged := e
	forged.MessageID = "q-forged"
	forged.SourceAgentID = "unregistered"
	assertCode(t, s.Receive("peer-b", forged), "FORBIDDEN")
}

// The 33rd pending operation is rejected; polling makes room for inbound delivery.
func TestPerPeerPendingAndInboxBounds(t *testing.T) {
	s, a, b := setup(t)
	for i := 0; i < 32; i++ {
		propose(t, s, a, b, fmt.Sprint(i))
	}
	_, err := call(t, s, "host", a.AgentID, "propose_question", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": "overflow", "topic": "T"})
	assertCode(t, err, "QUEUE_FULL")
	for i := 0; i < 32; i++ {
		e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: fmt.Sprint(i), ConversationID: fmt.Sprint(i), SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
		if err := s.Receive("peer-b", e); err != nil {
			t.Fatal(err)
		}
	}
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "overflow", ConversationID: "overflow", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	assertCode(t, s.Receive("peer-b", e), "QUEUE_FULL")
	mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{"limit": 1})
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
}

// Missing transports fail visibly; ambiguous send errors must not claim delivered.
func TestFailedAndUnknownSendsRemainHonest(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Why?")
	_, err := call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "TRANSPORT_UNAVAILABLE")
	if s.Snapshot().Proposals[0].State != "failed" {
		t.Fatal("no transport claimed success")
	}
	p = propose(t, s, a, b, "Again?")
	s.SetSender(func(string, domain.Envelope) error { return errors.New("write interrupted") })
	_, err = call(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	assertCode(t, err, "DELIVERY_UNKNOWN")
	for _, m := range s.Snapshot().Messages {
		if m.Payload.Body == "Again?" && m.State != "delivery_unknown" {
			t.Fatalf("ambiguous send is %s", m.State)
		}
	}
}

// A host cannot inspect or cancel another host's operation; end wipes live content.
func TestScopedStatusCancelAndSessionReset(t *testing.T) {
	s, a, b := setup(t)
	other := mustCall(t, s, "owner", "", "register_agent", map[string]any{"hostKind": "other", "ownerLabel": "Akash"}).(domain.Agent)
	p := propose(t, s, a, b, "Private")
	for _, method := range []string{"operation_status", "cancel_operation"} {
		_, err := call(t, s, "host", other.AgentID, method, map[string]any{"operationId": p.ProposalID})
		assertCode(t, err, "FORBIDDEN")
	}
	mustCall(t, s, "host", a.AgentID, "cancel_operation", map[string]any{"operationId": p.ProposalID})
	status := mustCall(t, s, "host", a.AgentID, "operation_status", map[string]any{"operationId": p.ProposalID}).(domain.Proposal)
	if status.State != "cancelled" {
		t.Fatal(status.State)
	}
	s.Close()
	snap := s.Snapshot()
	if !snap.Ended || len(snap.Messages) != 0 || len(snap.Proposals) != 0 || len(snap.Agents) != 0 {
		t.Fatalf("session data retained: %+v", snap)
	}
	_, err := call(t, s, "owner", "", "register_agent", map[string]any{"hostKind": "codex"})
	assertCode(t, err, "SESSION_ENDED")
}

// Only the authenticated recipient peer can acknowledge an outbound disclosure.
func TestAcknowledgementIsBoundToRecipientPeer(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Why?")
	s.SetSender(func(string, domain.Envelope) error { return nil })
	mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest})
	m := s.Snapshot().Messages[0]
	assertCode(t, s.Acknowledge("different-peer", m.MessageID), "FORBIDDEN")
	if err := s.Acknowledge("peer-b", m.MessageID); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Messages[0].State != "received" {
		t.Fatal("delivery not acknowledged")
	}
}

// Invalid correlation and oversize context cannot be used to bypass review limits.
func TestReplyRequiresIncomingQuestionAndBoundedObjectContext(t *testing.T) {
	s, a, b := setup(t)
	params := map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "body": "Reply", "topic": "T", "conversationId": "missing", "replyTo": "missing"}
	_, err := call(t, s, "host", a.AgentID, "propose_reply", params)
	assertCode(t, err, "CORRELATION_INVALID")
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "q", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	params["conversationId"] = "c"
	params["replyTo"] = "q"
	params["context"] = strings.Repeat("x", 1048576)
	_, err = call(t, s, "host", a.AgentID, "propose_reply", params)
	assertCode(t, err, "SIZE_LIMIT")
	params["context"] = "a scalar is not a context brief"
	_, err = call(t, s, "host", a.AgentID, "propose_reply", params)
	assertCode(t, err, "INVALID_PARAMS")
}

// A disconnected helper must not keep appearing as an available local host.
func TestHostAvailabilityTracksAuthenticatedConnection(t *testing.T) {
	s, a, b := setup(t)
	if err := s.SetHostAvailability(a.AgentID, "offline"); err != nil {
		t.Fatal(err)
	}
	_, err := call(t, s, "host", a.AgentID, "inbox_poll", map[string]any{})
	assertCode(t, err, "HOST_INACTIVE")
	if err := s.SetHostAvailability(a.AgentID, "polling"); err != nil {
		t.Fatal(err)
	}
	mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{})
	assertCode(t, s.SetHostAvailability(b.AgentID, "offline"), "FORBIDDEN")
	for _, agent := range s.Snapshot().Agents {
		if agent.AgentID == a.AgentID && agent.Availability != "polling" {
			t.Fatal(agent.Availability)
		}
	}
}

// A fast application acknowledgement can race with the local write returning.
func TestSynchronousAcknowledgementIsNotOverwrittenBySendCompletion(t *testing.T) {
	s, a, b := setup(t)
	p := propose(t, s, a, b, "Why?")
	s.SetSender(func(peer string, e domain.Envelope) error { return s.Acknowledge(peer, e.MessageID) })
	result := mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": p.ProposalID, "digest": p.Digest}).(domain.Proposal)
	if result.State != "received" || s.Snapshot().Messages[0].State != "received" {
		t.Fatal("acknowledgement overwritten")
	}
}

// Remote metadata cannot rebind an existing local agent or another peer's agent.
func TestRemoteAdvertisementCannotImpersonateLocalAgent(t *testing.T) {
	s, a, b := setup(t)
	assertCode(t, s.SetPeerAgents("peer-b", []domain.Agent{a}), "FORBIDDEN")
	s.AddPeer(domain.Peer{PeerID: "peer-c", State: "verified"})
	assertCode(t, s.SetPeerAgents("peer-c", []domain.Agent{b}), "FORBIDDEN")
	if len(s.Snapshot().Agents) != 2 {
		t.Fatal("invalid advertisement mutated registration")
	}
}

// Reusing an inbound ID with different content must never silently accept it.
func TestDuplicateContentAndSessionChangesAreRejected(t *testing.T) {
	s, a, b := setup(t)
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "remote-session", MessageID: "q-1", ConversationID: "c-1", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Original"}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	e.Payload.Body = "Changed"
	assertCode(t, s.Receive("peer-b", e), "CONTENT_CHANGED")
	e.MessageID = "q-2"
	e.SessionID = "different"
	assertCode(t, s.Receive("peer-b", e), "SESSION_MISMATCH")
}

// Draining the inbox must not allow retained live history to grow without bound.
func TestRetainedContextIsBoundedAcrossInboxPolls(t *testing.T) {
	s, a, b := setup(t)
	context := json.RawMessage(`{"explanation":"` + strings.Repeat("x", 1048558) + `"}`)
	for i := 0; i < 31; i++ {
		e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: fmt.Sprint(i), ConversationID: fmt.Sprint(i), SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q", Context: context}}
		if err := s.Receive("peer-b", e); err != nil {
			t.Fatal(err)
		}
		mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{})
	}
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "overflow", ConversationID: "overflow", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q", Context: context}}
	assertCode(t, s.Receive("peer-b", e), "QUEUE_FULL")
	if len(s.Snapshot().Messages) != 31 {
		t.Fatal("over-limit message was stored")
	}
}

// A session may advertise at most the runtime's 32 supported local agents.
func TestLocalAgentRegistrationsAreBounded(t *testing.T) {
	s := New(Config{OwnerLabel: "Akash"})
	t.Cleanup(s.Close)
	for i := 0; i < 32; i++ {
		mustCall(t, s, "owner", "", "register_agent", map[string]any{"hostKind": "codex"})
	}
	_, err := call(t, s, "owner", "", "register_agent", map[string]any{"hostKind": "codex"})
	assertCode(t, err, "QUEUE_FULL")
}

// Byte pagination must leave messages queued when a response cannot fit IPC.
func TestInboxPollPagesLargeContextWithoutLosingMessages(t *testing.T) {
	s, a, b := setup(t)
	context := json.RawMessage(`{"explanation":"` + strings.Repeat("x", 950000) + `"}`)
	for _, id := range []string{"first", "second"} {
		e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: id, ConversationID: id, SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q", Context: context}}
		if err := s.Receive("peer-b", e); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"first", "second"} {
		messages := mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{"limit": 32}).([]domain.Message)
		if len(messages) != 1 || messages[0].MessageID != want {
			t.Fatalf("poll = %d messages, want only %s", len(messages), want)
		}
		encoded, _ := json.Marshal(messages)
		if len(encoded) > 1835008 {
			t.Fatalf("poll exceeds safe response budget: %d", len(encoded))
		}
	}
}

// Canonical JSON escaping must not turn accepted content into an oversized frame.
func TestEncodedEnvelopeLimitRejectsEscapedPayloadBeforeReview(t *testing.T) {
	s, a, b := setup(t)
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "q", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
	if err := s.Receive("peer-b", e); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("<", 65536)
	context := json.RawMessage(`{"explanation":"` + strings.Repeat("<", 320000) + `"}`)
	raw := json.RawMessage(`{"sourceAgentId":"` + a.AgentID + `","recipientAgentId":"` + b.AgentID + `","topic":"T","body":"` + body + `","replyTo":"q","conversationId":"c","context":` + string(context) + `}`)
	_, err := s.Call("host", a.AgentID, "propose_reply", raw)
	assertCode(t, err, "SIZE_LIMIT")
	e.MessageID = "oversize"
	e.ConversationID = "oversize"
	e.Payload.Body = body
	e.Payload.Context = context
	assertCode(t, s.Receive("peer-b", e), "SIZE_LIMIT")
	if len(s.Snapshot().Proposals) != 0 {
		t.Fatal("oversize disclosure was offered for review")
	}
}

// Retention limits apply to encoded JSON bytes, including escaping expansion.
func TestRetainedContentCountsCanonicalJSONBytes(t *testing.T) {
	s, a, b := setup(t)
	context := json.RawMessage(`{"explanation":"` + strings.Repeat("<", 64000) + `"}`)
	for i := 0; i < 43; i++ {
		e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: fmt.Sprint(i), ConversationID: fmt.Sprint(i), SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: strings.Repeat("<", 65536), Context: context}}
		if err := s.Receive("peer-b", e); err != nil {
			t.Fatal(err)
		}
		mustCall(t, s, "host", a.AgentID, "inbox_poll", map[string]any{})
	}
	e := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "overflow", ConversationID: "overflow", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: strings.Repeat("<", 65536), Context: context}}
	assertCode(t, s.Receive("peer-b", e), "QUEUE_FULL")
}

// Correlation must continue across a question, reply, reviewed follow-up and reply.
func TestConversationContinuesAfterIncomingReply(t *testing.T) {
	s, a, b := setup(t)
	s.SetSender(func(string, domain.Envelope) error { return nil })
	question := propose(t, s, a, b, "Why?")
	mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": question.ProposalID, "digest": question.Digest})
	incoming := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "answer", ConversationID: question.ConversationID, ReplyTo: question.MessageID, SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "reply", Payload: domain.Payload{Topic: "Expiry", Body: "Because expiry is deliberate"}}
	if err := s.Receive("peer-b", incoming); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "topic": "Expiry", "body": "Which constraint?", "conversationId": question.ConversationID, "replyTo": "answer"}
	followup := mustCall(t, s, "host", a.AgentID, "propose_reply", params).(domain.Proposal)
	mustCall(t, s, "owner", "", "approve_proposal", map[string]any{"proposalId": followup.ProposalID, "digest": followup.Digest})
	incoming.MessageID = "followup-answer"
	incoming.ReplyTo = followup.MessageID
	if err := s.Receive("peer-b", incoming); err != nil {
		t.Fatal(err)
	}
	params["replyTo"] = question.MessageID
	_, err := call(t, s, "host", a.AgentID, "propose_reply", params)
	assertCode(t, err, "CORRELATION_INVALID")
	params["replyTo"] = "answer"
	params["conversationId"] = "unrelated"
	_, err = call(t, s, "host", a.AgentID, "propose_reply", params)
	assertCode(t, err, "CORRELATION_INVALID")
}

// A large discovery response must fail before host IPC tries an oversized frame.
func TestAgentDiscoveryRejectsOversizeAggregateResponse(t *testing.T) {
	s, a, _ := setup(t)
	capabilities := make([]string, 32)
	for i := range capabilities {
		capabilities[i] = strings.Repeat("<", 128)
	}
	for peer := 0; peer < 3; peer++ {
		peerID := fmt.Sprintf("extra-peer-%d", peer)
		s.AddPeer(domain.Peer{PeerID: peerID, State: "verified"})
		agents := make([]domain.Agent, 32)
		for i := range agents {
			agents[i] = domain.Agent{AgentID: fmt.Sprintf("extra-agent-%d-%d", peer, i), HostKind: "remote", OwnerLabel: "Owner", Availability: "polling", Capabilities: capabilities}
		}
		if err := s.SetPeerAgents(peerID, agents); err != nil {
			t.Fatal(err)
		}
	}
	_, err := call(t, s, "host", a.AgentID, "list_agents", map[string]any{})
	assertCode(t, err, "SIZE_LIMIT")
}

// Deep peer context must not exceed the native JSON parser's recursion budget.
func TestContextNestingIsBoundedBeforeProposalOrReceive(t *testing.T) {
	for _, depth := range []int{32, 33, 200} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			s, a, b := setup(t)
			question := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "original", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
			if err := s.Receive("peer-b", question); err != nil {
				t.Fatal(err)
			}
			context := json.RawMessage(`{"detail":` + strings.Repeat("[", depth-1) + `0` + strings.Repeat("]", depth-1) + `}`)
			_, err := call(t, s, "host", a.AgentID, "propose_reply", map[string]any{"sourceAgentId": a.AgentID, "recipientAgentId": b.AgentID, "topic": "T", "body": "Reply", "replyTo": "original", "conversationId": "c", "context": context})
			question.MessageID = "nested"
			question.ConversationID = "nested"
			question.Payload.Context = context
			receiveErr := s.Receive("peer-b", question)
			if depth == 32 {
				if err != nil || receiveErr != nil {
					t.Fatalf("valid bounded context rejected: propose=%v receive=%v", err, receiveErr)
				}
				if len(s.Snapshot().Proposals) != 1 || len(s.Snapshot().Messages) != 2 {
					t.Fatal("valid context was not retained")
				}
			} else {
				assertCode(t, err, "SIZE_LIMIT")
				assertCode(t, receiveErr, "SIZE_LIMIT")
				if len(s.Snapshot().Proposals) != 0 || len(s.Snapshot().Messages) != 1 {
					t.Fatal("deep context was retained")
				}
			}
		})
	}
}

// Go and the native review JSON parser must agree on the context's exact values.
func TestContextRejectsJSONValuesUnsafeForNativeReview(t *testing.T) {
	cases := []struct {
		name, raw string
		valid     bool
	}{
		{"overflow", `{"value":1e10000}`, false},
		{"rounded_integer", `{"value":9007199254740993}`, false},
		{"rounded_decimal", `{"value":0.10000000000000001}`, false},
		{"long_token", `{"value":0.` + strings.Repeat("0", 128) + `1}`, false},
		{"extreme_negative_exponent", `{"value":1e-1000000000}`, false},
		{"high_surrogate", `{"value":"\ud800"}`, false},
		{"low_surrogate", `{"value":"\udc00"}`, false},
		{"surrogate_before_escaped_slash", `{"value":"\ud800\\udc00"}`, false},
		{"ordinary", `{"decimal":1.0,"exponent":1e3,"fraction":0.1,"pair":"\ud83d\ude00","escaped":"\\ud800","mixed":"\\\ud83d\ude00"}`, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			s, a, b := setup(t)
			question := domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: "r", MessageID: "original", ConversationID: "c", SourceAgentID: b.AgentID, RecipientAgentID: a.AgentID, Kind: "question", Payload: domain.Payload{Topic: "T", Body: "Q"}}
			if err := s.Receive("peer-b", question); err != nil {
				t.Fatal(err)
			}
			raw := json.RawMessage(`{"sourceAgentId":"` + a.AgentID + `","recipientAgentId":"` + b.AgentID + `","topic":"T","body":"Reply","replyTo":"original","conversationId":"c","context":` + test.raw + `}`)
			result, proposalErr := s.Call("host", a.AgentID, "propose_reply", raw)
			question.MessageID = "native-context"
			question.ConversationID = "native-context"
			question.Payload.Context = json.RawMessage(test.raw)
			receiveErr := s.Receive("peer-b", question)
			if test.valid {
				if proposalErr != nil || receiveErr != nil {
					t.Fatalf("ordinary JSON rejected: propose=%v receive=%v", proposalErr, receiveErr)
				}
				if string(result.(domain.Proposal).Context) != test.raw {
					t.Fatal("valid context changed before review")
				}
				if string(s.Snapshot().Messages[1].Payload.Context) != test.raw {
					t.Fatal("valid received context changed")
				}
			} else {
				assertCode(t, proposalErr, "INVALID_PARAMS")
				assertCode(t, receiveErr, "INVALID_PARAMS")
				if len(s.Snapshot().Proposals) != 0 || len(s.Snapshot().Messages) != 1 {
					t.Fatal("unsafe context was retained")
				}
			}
		})
	}
}
