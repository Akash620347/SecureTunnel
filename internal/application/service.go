// Package application implements the approval-controlled, in-memory Secure session.
package application

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"securetunnel/internal/domain"
)

const (
	maxBody           = 64 << 10
	maxContext        = 1 << 20
	maxContextNesting = 32
	maxQueue          = 32
	approvalTTL       = 10 * time.Minute
	// Never evict deduplication records in a live session. Refuse new records at
	// the cap instead, so an unbounded session cannot exhaust process memory.
	maxRecords       = 4096
	maxRetainedBytes = 32 << 20
	maxEnvelopeBytes = (2 << 20) - 1024
	maxPollBytes     = 7 << 18
)

type Config struct {
	OwnerLabel string
	Now        func() time.Time
}

type Service struct {
	mu                   sync.Mutex
	now                  func() time.Time
	sessionID            string
	ownerLabel           string
	ended                bool
	retainedBytes        int
	metadataReserve      int
	recordCosts          map[string]int
	sender               func(string, domain.Envelope) error
	agents               map[string]domain.Agent
	agentBindings        map[string]string
	peers                map[string]domain.Peer
	proposals            map[string]domain.Proposal
	proposalPeers        map[string]string
	messages             map[string]domain.Message
	messagePeers         map[string]string
	messageProposals     map[string]string
	conversations        map[string]domain.Conversation
	inboxes              map[string][]string
	peerInboxCount       map[string]int
	peerSessions         map[string]string
	dedup                map[string]string
	deletedConversations map[string]bool
	agentOrder           []string
	peerOrder            []string
	proposalOrder        []string
	messageOrder         []string
	conversationOrder    []string
}

type sendTask struct {
	proposalID string
	peerID     string
	envelope   domain.Envelope
	sender     func(string, domain.Envelope) error
}

func New(config Config) *Service {
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		now: now, sessionID: newID(), ownerLabel: config.OwnerLabel,
		agents: make(map[string]domain.Agent), agentBindings: make(map[string]string),
		peers: make(map[string]domain.Peer), proposals: make(map[string]domain.Proposal),
		proposalPeers: make(map[string]string), messages: make(map[string]domain.Message),
		messagePeers: make(map[string]string), messageProposals: make(map[string]string),
		conversations: make(map[string]domain.Conversation), inboxes: make(map[string][]string),
		peerInboxCount: make(map[string]int), peerSessions: make(map[string]string), dedup: make(map[string]string),
		recordCosts:          make(map[string]int),
		deletedConversations: make(map[string]bool),
	}
}

// Call dispatches commands after checking the channel role and registered host.
// The runtime must authenticate the channel; role is never read from JSON params.
func (s *Service) Call(role, hostID, method string, params json.RawMessage) (any, error) {
	method = strings.TrimPrefix(method, "secure_")
	s.mu.Lock()
	result, task, err := s.callLocked(role, hostID, method, params)
	s.mu.Unlock()
	if err != nil || task == nil {
		return result, err
	}

	// Transport may synchronously deliver an acknowledgement. Never hold the
	// session mutex while calling it, and consume approval before releasing it.
	sendErr := task.sender(task.peerID, cloneEnvelope(task.envelope))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return nil, failure("SESSION_ENDED", "The session has ended.")
	}
	p, proposalExists := s.proposals[task.proposalID]
	m, messageExists := s.messages[task.envelope.MessageID]
	if !messageExists {
		return nil, failure("NOT_FOUND", "The local disclosure was removed while sending.")
	}
	if m.State != "received" {
		if sendErr != nil {
			m.State, p.State = "delivery_unknown", "delivery_unknown"
		} else if m.State == "sending" {
			m.State, p.State = "sent", "sent"
		}
	}
	s.messages[m.MessageID] = m
	if proposalExists {
		s.proposals[p.ProposalID] = p
	}
	if sendErr != nil && m.State != "received" {
		return cloneProposal(p), failure("DELIVERY_UNKNOWN", "The send was interrupted; delivery is unknown. This approval cannot be reused.")
	}
	return cloneProposal(p), nil
}

func (s *Service) callLocked(role, hostID, method string, raw json.RawMessage) (any, *sendTask, error) {
	if role != "owner" && role != "host" {
		return nil, nil, failure("FORBIDDEN", "This channel is not authorized.")
	}
	ownerOnly := method == "snapshot" || method == "approve_proposal" || method == "deny_proposal" || method == "end_session" || method == "delete_agent" || method == "delete_conversation" || method == "delete_proposal" || method == "delete_message" || method == "disconnect_peer"
	if ownerOnly && role != "owner" {
		return nil, nil, failure("FORBIDDEN", "Only the owner can perform this operation.")
	}
	if s.ended && method != "snapshot" {
		return nil, nil, failure("SESSION_ENDED", "The session has ended.")
	}
	if role == "host" && method != "register_agent" {
		a, ok := s.agents[hostID]
		if !ok || a.PeerID != "" || a.Availability == "offline" {
			return nil, nil, failure("HOST_INACTIVE", "Register an active local host first.")
		}
	}
	s.expireLocked()
	switch method {
	case "delete_agent", "delete_conversation", "delete_proposal", "delete_message", "disconnect_peer":
		v, err := s.deleteLocked(method, raw)
		return v, nil, err
	case "snapshot":
		return s.snapshotLocked(), nil, nil
	case "register_agent":
		var params struct {
			HostKind   string `json:"hostKind"`
			OwnerLabel string `json:"ownerLabel"`
		}
		if err := decode(raw, &params); err != nil {
			return nil, nil, err
		}
		if role == "host" && hostID != "" {
			return nil, nil, failure("FORBIDDEN", "This connection already has a registered host.")
		}
		if !label(params.HostKind, 256) || len(params.OwnerLabel) > 256 {
			return nil, nil, failure("INVALID_PARAMS", "Provide a bounded host kind and owner label.")
		}
		localCount := 0
		for _, agent := range s.agents {
			if agent.PeerID == "" {
				localCount++
			}
		}
		if localCount >= 32 || len(s.agentBindings) >= maxRecords {
			return nil, nil, failure("QUEUE_FULL", "The session agent limit has been reached.")
		}
		if params.OwnerLabel == "" {
			params.OwnerLabel = s.ownerLabel
		}
		a := domain.Agent{AgentID: newID(), HostKind: params.HostKind, OwnerLabel: params.OwnerLabel, Availability: "polling", Capabilities: []string{"question", "reply", "context", "inbox_poll"}}
		if !s.reserveRecordsLocked(recordCharge{"agent/" + a.AgentID, a}) {
			return nil, nil, capacityError()
		}
		s.agents[a.AgentID], s.agentBindings[a.AgentID] = a, ""
		s.agentOrder = append(s.agentOrder, a.AgentID)
		return cloneAgent(a), nil, nil
	case "list_agents":
		out := []domain.Agent{}
		for _, id := range s.agentOrder {
			a, exists := s.agents[id]
			if !exists {
				continue
			}
			if a.PeerID == "" || s.peers[a.PeerID].State == "verified" {
				out = append(out, cloneAgent(a))
			}
		}
		encoded, err := json.Marshal(out)
		if err != nil || len(encoded) > maxEnvelopeBytes {
			return nil, nil, failure("SIZE_LIMIT", "The complete agent list exceeds the host response limit. Reduce active peer registrations.")
		}
		return out, nil, nil
	case "propose_question", "propose_reply":
		p, err := s.proposeLocked(role, hostID, method, raw, nil)
		return p, nil, err
	case "approve_proposal", "deny_proposal":
		return s.reviewLocked(method, raw)
	case "inbox_poll":
		var params struct {
			Limit int `json:"limit"`
		}
		if err := decode(raw, &params); err != nil {
			return nil, nil, err
		}
		if params.Limit == 0 {
			params.Limit = maxQueue
		}
		if params.Limit < 1 || params.Limit > maxQueue {
			return nil, nil, failure("INVALID_PARAMS", "Poll limit must be between 1 and 32.")
		}
		if hostID == "" {
			return nil, nil, failure("HOST_INACTIVE", "Inbox polling requires a registered host.")
		}
		ids := s.inboxes[hostID]
		count := min(len(ids), params.Limit)
		out := make([]domain.Message, 0, count)
		encodedBytes := 2 // JSON array brackets, plus one comma per extra item.
		for _, id := range ids[:count] {
			message := s.messages[id]
			encoded, err := json.Marshal(message)
			if err != nil {
				return nil, nil, failure("SIZE_LIMIT", "The stored message cannot be encoded safely.")
			}
			budget := maxPollBytes
			if len(out) == 0 {
				budget = (2 << 20) - 512
			}
			nextBytes := encodedBytes + len(encoded)
			if len(out) > 0 {
				nextBytes++
			}
			if nextBytes > budget {
				break
			}
			encodedBytes = nextBytes
			out = append(out, cloneMessage(message))
			s.peerInboxCount[s.messagePeers[id]]--
		}
		s.inboxes[hostID] = append([]string(nil), ids[len(out):]...)
		return out, nil, nil
	case "operation_status", "cancel_operation":
		var params struct {
			OperationID string `json:"operationId"`
		}
		if err := decode(raw, &params); err != nil {
			return nil, nil, err
		}
		result, err := s.operationLocked(role, hostID, method, params.OperationID)
		return result, nil, err
	case "offer_attachments":
		return nil, nil, failure("UNSUPPORTED", "Choose files in the desktop composer. Host-initiated attachment selection is not supported.")
	case "end_session":
		s.closeLocked()
		return map[string]bool{"ended": true}, nil, nil
	default:
		return nil, nil, failure("METHOD_NOT_FOUND", "This method is not supported.")
	}
}

type proposalParams struct {
	SourceAgentID    string          `json:"sourceAgentId"`
	RecipientAgentID string          `json:"recipientAgentId"`
	Topic            string          `json:"topic"`
	Body             string          `json:"body"`
	FileReferences   []string        `json:"fileReferences"`
	ReplyTo          string          `json:"replyTo"`
	ConversationID   string          `json:"conversationId"`
	Context          json.RawMessage `json:"context"`
}

func (s *Service) proposeLocked(role, hostID, method string, raw json.RawMessage, manifest *domain.Manifest) (domain.Proposal, error) {
	var params proposalParams
	if err := decode(raw, &params); err != nil {
		return domain.Proposal{}, err
	}
	if role == "host" && params.SourceAgentID != hostID {
		return domain.Proposal{}, failure("FORBIDDEN", "A host can propose only as itself.")
	}
	source, ok := s.agents[params.SourceAgentID]
	if !ok || source.PeerID != "" || source.Availability == "offline" {
		return domain.Proposal{}, failure("HOST_INACTIVE", "The source must be an active local host.")
	}
	recipient, ok := s.agents[params.RecipientAgentID]
	if !ok || recipient.PeerID == "" || s.peers[recipient.PeerID].State != "verified" {
		return domain.Proposal{}, failure("PEER_UNVERIFIED", "Select an agent on a verified peer.")
	}
	if recipient.Availability == "offline" {
		return domain.Proposal{}, failure("HOST_INACTIVE", "The recipient host is offline.")
	}
	payload := domain.Payload{Manifest: cloneManifest(manifest), Topic: params.Topic, Body: params.Body, FileReferences: params.FileReferences, Context: params.Context}
	if err := validatePayload(payload); err != nil {
		return domain.Proposal{}, err
	}
	if s.pendingCountLocked(recipient.PeerID) >= maxQueue {
		return domain.Proposal{}, failure("QUEUE_FULL", "This peer already has 32 pending operations.")
	}
	if len(s.proposals) >= maxRecords || len(s.conversations)+len(s.deletedConversations) >= maxRecords {
		return domain.Proposal{}, failure("QUEUE_FULL", "The live session record limit has been reached. Start a new session.")
	}
	kind, conversationID := "question", newID()
	if method == "propose_reply" {
		kind, conversationID = "reply", params.ConversationID
		original, exists := s.messages[params.ReplyTo]
		if !exists || (original.Kind != "question" && original.Kind != "reply") || original.RecipientAgentID != source.AgentID || original.SourceAgentID != recipient.AgentID || original.ConversationID != conversationID || s.messagePeers[original.MessageID] != recipient.PeerID || s.messageProposals[original.MessageID] != "" {
			return domain.Proposal{}, failure("CORRELATION_INVALID", "Reply to an incoming message from this recipient in the same conversation.")
		}
	} else if params.ReplyTo != "" || params.ConversationID != "" || len(params.Context) != 0 {
		return domain.Proposal{}, failure("INVALID_PARAMS", "A new question cannot claim an existing reply or context.")
	}
	p := domain.Proposal{ProposalID: newID(), MessageID: newID(), Requester: source.AgentID, RecipientAgentID: recipient.AgentID, Topic: payload.Topic, Body: payload.Body, Kind: kind, ConversationID: conversationID, ReplyTo: params.ReplyTo, FileReferences: cloneStrings(payload.FileReferences), Context: cloneRaw(payload.Context), State: "awaiting_owner", ExpiresAt: s.now().Add(approvalTTL)}
	if manifest != nil {
		p.Manifest = cloneManifest(manifest)
		p.Manifest.MessageID = p.MessageID
	}
	p.Digest = s.proposalDigest(p)
	if err := validateEnvelopeBytes(s.proposalEnvelope(p)); err != nil {
		return domain.Proposal{}, err
	}
	charges := []recordCharge{{"proposal/" + p.ProposalID, p}}
	conversation := domain.Conversation{ConversationID: conversationID, ParticipantIDs: []string{source.AgentID, recipient.AgentID}, Topic: payload.Topic, FileReferences: cloneStrings(payload.FileReferences), State: "active"}
	if kind == "question" {
		charges = append(charges, recordCharge{"conversation/" + conversationID, conversation})
	}
	if !s.reserveRecordsLocked(charges...) {
		return domain.Proposal{}, capacityError()
	}
	s.proposals[p.ProposalID], s.proposalPeers[p.ProposalID] = p, recipient.PeerID
	s.proposalOrder = append(s.proposalOrder, p.ProposalID)
	if kind == "question" {
		s.conversations[conversationID] = conversation
		s.conversationOrder = append(s.conversationOrder, conversationID)
	}
	return cloneProposal(p), nil
}

func (s *Service) reviewLocked(method string, raw json.RawMessage) (any, *sendTask, error) {
	var params struct {
		ProposalID string `json:"proposalId"`
		Digest     string `json:"digest"`
	}
	if err := decode(raw, &params); err != nil {
		return nil, nil, err
	}
	p, ok := s.proposals[params.ProposalID]
	if !ok {
		return nil, nil, failure("NOT_FOUND", "The proposal does not exist in this session.")
	}
	if subtle.ConstantTimeCompare([]byte(params.Digest), []byte(p.Digest)) != 1 || p.Digest != s.proposalDigest(p) {
		return nil, nil, failure("CONTENT_CHANGED", "Review the current exact content and digest before deciding.")
	}
	if p.State != "awaiting_owner" {
		code := map[string]string{"denied": "APPROVAL_DENIED", "expired": "APPROVAL_EXPIRED", "cancelled": "OPERATION_CANCELLED"}[p.State]
		if code == "" {
			code = "APPROVAL_CONSUMED"
		}
		return nil, nil, failure(code, "This proposal can no longer be approved.")
	}
	if method == "deny_proposal" {
		p.State = "denied"
		s.proposals[p.ProposalID] = p
		return cloneProposal(p), nil, nil
	}
	peerID := s.proposalPeers[p.ProposalID]
	recipient, exists := s.agents[p.RecipientAgentID]
	if !exists || recipient.PeerID != peerID || s.peers[peerID].State != "verified" {
		return nil, nil, failure("PEER_UNVERIFIED", "The reviewed recipient is no longer on a verified peer.")
	}
	if recipient.Availability == "offline" {
		return nil, nil, failure("HOST_INACTIVE", "The reviewed recipient is offline.")
	}
	if len(s.messages) >= maxRecords {
		return nil, nil, failure("QUEUE_FULL", "The live session message limit has been reached.")
	}
	e := s.proposalEnvelope(p)
	if err := validateEnvelopeBytes(e); err != nil {
		return nil, nil, err
	}
	message := domain.Message{Envelope: e, State: "sending", ReceivedAt: s.now()}
	if !s.reserveRecordsLocked(recordCharge{"message/" + e.MessageID, message}) {
		return nil, nil, capacityError()
	}
	p.State = "sending"
	s.messages[e.MessageID] = message
	s.messageOrder = append(s.messageOrder, e.MessageID)
	s.messagePeers[e.MessageID], s.messageProposals[e.MessageID] = peerID, p.ProposalID
	if s.sender == nil {
		p.State = "failed"
		m := s.messages[e.MessageID]
		m.State = "failed"
		s.messages[e.MessageID] = m
		s.proposals[p.ProposalID] = p
		return cloneProposal(p), nil, failure("TRANSPORT_UNAVAILABLE", "No peer transport is available; this proposal was not sent.")
	}
	s.proposals[p.ProposalID] = p
	return nil, &sendTask{proposalID: p.ProposalID, peerID: peerID, envelope: e, sender: s.sender}, nil
}

func (s *Service) operationLocked(role, hostID, method, id string) (any, error) {
	if p, ok := s.proposals[id]; ok {
		if role == "host" && p.Requester != hostID {
			return nil, failure("FORBIDDEN", "This host does not own that operation.")
		}
		if method == "cancel_operation" {
			if p.State == "awaiting_owner" {
				p.State = "cancelled"
				s.proposals[id] = p
			} else if p.State != "cancelled" {
				return nil, failure("OPERATION_FINAL", "This disclosure has already been decided or sent.")
			}
		}
		return cloneProposal(p), nil
	}
	if m, ok := s.messages[id]; ok {
		if role == "host" && m.SourceAgentID != hostID && m.RecipientAgentID != hostID {
			return nil, failure("FORBIDDEN", "This host is not a participant in that message.")
		}
		if method == "cancel_operation" {
			return nil, failure("OPERATION_FINAL", "A sent or received message cannot be recalled.")
		}
		return cloneMessage(m), nil
	}
	return nil, failure("NOT_FOUND", "The operation does not exist in this session.")
}

func (s *Service) Snapshot() domain.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	return s.snapshotLocked()
}

func (s *Service) snapshotLocked() domain.Snapshot {
	out := domain.Snapshot{SessionID: s.sessionID, OwnerLabel: s.ownerLabel, Ended: s.ended, Agents: []domain.Agent{}, Peers: []domain.Peer{}, Proposals: []domain.Proposal{}, Messages: []domain.Message{}, Conversations: []domain.Conversation{}, Transfers: []domain.Transfer{}}
	for _, id := range s.agentOrder {
		if a, ok := s.agents[id]; ok {
			out.Agents = append(out.Agents, cloneAgent(a))
		}
	}
	for _, id := range s.peerOrder {
		out.Peers = append(out.Peers, s.peers[id])
	}
	for _, id := range s.proposalOrder {
		out.Proposals = append(out.Proposals, cloneProposal(s.proposals[id]))
	}
	for _, id := range s.messageOrder {
		out.Messages = append(out.Messages, cloneMessage(s.messages[id]))
	}
	for _, id := range s.conversationOrder {
		c := s.conversations[id]
		c.ParticipantIDs = cloneStrings(c.ParticipantIDs)
		c.FileReferences = cloneStrings(c.FileReferences)
		out.Conversations = append(out.Conversations, c)
	}
	return out
}

func (s *Service) SetSender(sender func(string, domain.Envelope) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.sender = sender
	}
}

// SetHostAvailability is called by the authenticated host-channel lifecycle.
// A remote advertisement cannot use this hook to change a local registration.
func (s *Service) SetHostAvailability(agentID, state string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return failure("SESSION_ENDED", "The session has ended.")
	}
	a, exists := s.agents[agentID]
	if !exists || a.PeerID != "" {
		return failure("FORBIDDEN", "Only a registered local host can change connection availability.")
	}
	if state != "active" && state != "polling" && state != "offline" {
		return failure("INVALID_PARAMS", "The host availability is invalid.")
	}
	a.Availability = state
	s.agents[agentID] = a
	return nil
}

// AddPeer is a transport-only hook. The caller must already have verified the pin.
func (s *Service) AddPeer(peer domain.Peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || !label(peer.PeerID, 256) {
		return
	}
	old, exists := s.peers[peer.PeerID]
	if !exists {
		if len(s.peers) >= 128 {
			return
		}
	}
	if peer.Endpoint == "" {
		peer.Endpoint = old.Endpoint
	}
	if peer.Fingerprint == "" {
		peer.Fingerprint = old.Fingerprint
	}
	if len(peer.Endpoint) > 4096 || len(peer.Fingerprint) > 256 || len(peer.State) > 64 {
		return
	}
	if !s.reserveRecordsLocked(recordCharge{"peer/" + peer.PeerID, peer}) {
		return
	}
	if !exists {
		s.peerOrder = append(s.peerOrder, peer.PeerID)
	}
	s.peers[peer.PeerID] = peer
	if peer.State != "verified" {
		for id, a := range s.agents {
			if a.PeerID == peer.PeerID {
				a.Availability = "offline"
				s.agents[id] = a
			}
		}
		for id, m := range s.messages {
			if s.messagePeers[id] == peer.PeerID && m.SessionID == s.sessionID && (m.State == "sending" || m.State == "sent") {
				m.State = "delivery_unknown"
				s.messages[id] = m
				if pid := s.messageProposals[id]; pid != "" {
					if p, exists := s.proposals[pid]; exists {
						p.State = "delivery_unknown"
						s.proposals[pid] = p
					}
				}
			}
		}
	}
}

// SetPeerAgents binds remote display metadata to a verified transport identity.
// IDs remain bound for the entire live session, even if later withdrawn.
func (s *Service) SetPeerAgents(peerID string, agents []domain.Agent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return failure("SESSION_ENDED", "The session has ended.")
	}
	if s.peers[peerID].State != "verified" {
		return failure("PEER_UNVERIFIED", "Authenticate the peer before registering its agents.")
	}
	if len(agents) > 32 {
		return failure("SIZE_LIMIT", "Too many remote agents in this session.")
	}
	seen := make(map[string]bool, len(agents))
	newBindings := 0
	for _, a := range agents {
		if !label(a.AgentID, 256) || !label(a.HostKind, 256) || len(a.OwnerLabel) > 256 || len(a.Capabilities) > 32 || seen[a.AgentID] {
			return failure("INVALID_PARAMS", "The remote agent advertisement is invalid.")
		}
		if bound, exists := s.agentBindings[a.AgentID]; exists && bound != peerID {
			return failure("FORBIDDEN", "An advertised agent ID belongs to a different host or peer.")
		}
		if _, exists := s.agentBindings[a.AgentID]; !exists {
			newBindings++
		}
		if a.Availability != "active" && a.Availability != "polling" && a.Availability != "offline" {
			return failure("INVALID_PARAMS", "The remote host availability is invalid.")
		}
		for _, capability := range a.Capabilities {
			if !label(capability, 128) {
				return failure("INVALID_PARAMS", "A remote capability is invalid.")
			}
		}
		seen[a.AgentID] = true
	}
	if len(s.agentBindings)+newBindings > maxRecords {
		return failure("QUEUE_FULL", "The live session agent limit has been reached.")
	}
	charges := make([]recordCharge, 0, len(agents))
	for id, a := range s.agents {
		if a.PeerID == peerID && !seen[id] {
			charges = append(charges, recordCharge{"agent/" + id, nil})
		}
	}
	for _, a := range agents {
		a.PeerID = peerID
		charges = append(charges, recordCharge{"agent/" + a.AgentID, a})
	}
	if !s.reserveRecordsLocked(charges...) {
		return capacityError()
	}
	for id, a := range s.agents {
		if a.PeerID == peerID && !seen[id] {
			delete(s.agents, id)
			for pid, p := range s.proposals {
				if p.RecipientAgentID == id && p.State == "awaiting_owner" {
					p.State = "cancelled"
					s.proposals[pid] = p
				}
			}
		}
	}
	for _, a := range agents {
		if _, exists := s.agents[a.AgentID]; !exists && !contains(s.agentOrder, a.AgentID) {
			s.agentOrder = append(s.agentOrder, a.AgentID)
		}
		a.PeerID = peerID
		a = cloneAgent(a)
		s.agents[a.AgentID], s.agentBindings[a.AgentID] = a, peerID
	}
	return nil
}

func (s *Service) Receive(peerID string, envelope domain.Envelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return failure("SESSION_ENDED", "The session has ended.")
	}
	if s.peers[peerID].State != "verified" {
		return failure("PEER_UNVERIFIED", "The sending peer is not verified.")
	}
	if envelope.ProtocolVersion != domain.ProtocolVersion {
		return failure("PROTOCOL_VERSION", "The peer protocol version is unsupported.")
	}
	if s.deletedConversations[envelope.ConversationID] {
		return failure("NOT_FOUND", "This conversation was removed locally.")
	}
	if !label(envelope.SessionID, 256) || !label(envelope.MessageID, 256) || !label(envelope.ConversationID, 256) || len(envelope.ReplyTo) > 256 {
		return failure("INVALID_PARAMS", "The peer envelope identifiers are invalid.")
	}
	source, exists := s.agents[envelope.SourceAgentID]
	if !exists || source.PeerID != peerID {
		return failure("FORBIDDEN", "The sending agent is not registered to this peer.")
	}
	recipient, exists := s.agents[envelope.RecipientAgentID]
	if !exists || recipient.PeerID != "" {
		return failure("FORBIDDEN", "The recipient is not a registered local host.")
	}
	if recipient.Availability == "offline" {
		return failure("HOST_INACTIVE", "The recipient host is offline.")
	}
	if envelope.Kind != "question" && envelope.Kind != "reply" {
		return failure("UNSUPPORTED", "Only questions and replies are available in this foundation.")
	}
	if err := validatePayload(envelope.Payload); err != nil {
		return err
	}
	if envelope.Payload.Manifest != nil && envelope.Payload.Manifest.MessageID != envelope.MessageID {
		return failure("CORRELATION_INVALID", "The attachment manifest belongs to another message.")
	}
	if err := validateEnvelopeBytes(envelope); err != nil {
		return err
	}
	if session := s.peerSessions[peerID]; session != "" && session != envelope.SessionID {
		return failure("SESSION_MISMATCH", "The peer session changed; pair the new session again.")
	}
	key := peerID + "\x00" + envelope.SessionID + "\x00" + envelope.MessageID
	digest := envelopeDigest(envelope)
	if previous, exists := s.dedup[key]; exists {
		if previous != digest {
			return failure("CONTENT_CHANGED", "A duplicate message ID contained different content.")
		}
		return nil
	}
	if _, exists := s.messages[envelope.MessageID]; exists {
		return failure("DUPLICATE_ID", "This message ID is already in use in the live session.")
	}
	if s.peerInboxCount[peerID] >= maxQueue {
		return failure("QUEUE_FULL", "The receiving peer inbox already contains 32 unread messages.")
	}
	if len(s.dedup) >= maxRecords || len(s.messages) >= maxRecords || len(s.conversations)+len(s.deletedConversations) >= maxRecords {
		return failure("QUEUE_FULL", "The live session record limit has been reached. Start a new session.")
	}
	if envelope.Kind == "reply" {
		original, exists := s.messages[envelope.ReplyTo]
		if !exists || (original.Kind != "question" && original.Kind != "reply") || s.messageProposals[original.MessageID] == "" || original.SourceAgentID != recipient.AgentID || original.RecipientAgentID != source.AgentID || original.ConversationID != envelope.ConversationID || s.messagePeers[original.MessageID] != peerID {
			return failure("CORRELATION_INVALID", "The reply is not correlated with a message sent to this peer.")
		}
	} else if envelope.ReplyTo != "" {
		return failure("CORRELATION_INVALID", "A new question cannot claim to be a reply.")
	}
	conversation, conversationExists := s.conversations[envelope.ConversationID]
	if conversationExists {
		if len(conversation.ParticipantIDs) != 2 || !contains(conversation.ParticipantIDs, source.AgentID) || !contains(conversation.ParticipantIDs, recipient.AgentID) {
			return failure("CORRELATION_INVALID", "The conversation belongs to other participants.")
		}
	} else {
		conversation = domain.Conversation{ConversationID: envelope.ConversationID, ParticipantIDs: []string{source.AgentID, recipient.AgentID}, Topic: envelope.Payload.Topic, FileReferences: cloneStrings(envelope.Payload.FileReferences), State: "active"}
	}
	message := domain.Message{Envelope: cloneEnvelope(envelope), State: "received", ReceivedAt: s.now()}
	charges := []recordCharge{{"message/" + envelope.MessageID, message}}
	if !conversationExists {
		charges = append(charges, recordCharge{"conversation/" + envelope.ConversationID, conversation})
	}
	if !s.reserveRecordsLocked(charges...) {
		return capacityError()
	}
	if !conversationExists {
		s.conversations[envelope.ConversationID] = conversation
		s.conversationOrder = append(s.conversationOrder, envelope.ConversationID)
	}
	s.messages[envelope.MessageID] = message
	s.messageOrder = append(s.messageOrder, envelope.MessageID)
	s.messagePeers[envelope.MessageID] = peerID
	s.inboxes[recipient.AgentID] = append(s.inboxes[recipient.AgentID], envelope.MessageID)
	s.peerInboxCount[peerID]++
	s.peerSessions[peerID], s.dedup[key] = envelope.SessionID, digest
	return nil
}

func (s *Service) Acknowledge(peerID, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return failure("SESSION_ENDED", "The session has ended.")
	}
	m, exists := s.messages[messageID]
	if !exists {
		return failure("NOT_FOUND", "The acknowledged message does not exist.")
	}
	if s.peers[peerID].State != "verified" || s.messagePeers[messageID] != peerID || m.SessionID != s.sessionID {
		return failure("FORBIDDEN", "This peer cannot acknowledge that message.")
	}
	if m.State == "failed" {
		return failure("OPERATION_FINAL", "This message was not sent.")
	}
	m.State = "received"
	s.messages[messageID] = m
	if pid := s.messageProposals[messageID]; pid != "" {
		if p, exists := s.proposals[pid]; exists {
			p.State = "received"
			s.proposals[pid] = p
		}
	}
	return nil
}

func (s *Service) Close() { s.mu.Lock(); defer s.mu.Unlock(); s.closeLocked() }
func (s *Service) closeLocked() {
	s.ended = true
	s.retainedBytes = 0
	s.recordCosts = nil
	s.sender = nil
	s.agents = nil
	s.agentBindings = nil
	s.peers = nil
	s.proposals = nil
	s.proposalPeers = nil
	s.messages = nil
	s.messagePeers = nil
	s.messageProposals = nil
	s.conversations = nil
	s.inboxes = nil
	s.peerInboxCount = nil
	s.peerSessions = nil
	s.dedup = nil
	s.deletedConversations = nil
	s.agentOrder = nil
	s.peerOrder = nil
	s.proposalOrder = nil
	s.messageOrder = nil
	s.conversationOrder = nil
}

func (s *Service) expireLocked() {
	for id, p := range s.proposals {
		if p.State == "awaiting_owner" && !s.now().Before(p.ExpiresAt) {
			p.State = "expired"
			s.proposals[id] = p
		}
	}
}
func (s *Service) pendingCountLocked(peerID string) int {
	count := 0
	for id, p := range s.proposals {
		if s.proposalPeers[id] == peerID && (p.State == "awaiting_owner" || p.State == "sending") {
			count++
		}
	}
	return count
}
func (s *Service) proposalDigest(p domain.Proposal) string {
	p.Digest = ""
	p.State = ""
	b, _ := json.Marshal(struct {
		SessionID string          `json:"sessionId"`
		Proposal  domain.Proposal `json:"proposal"`
	}{s.sessionID, p})
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}
func envelopeDigest(e domain.Envelope) string {
	b, _ := json.Marshal(e)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validatePayload(p domain.Payload) error {
	if p.Manifest != nil {
		if err := validateManifest(p.Manifest); err != nil {
			return err
		}
	}
	if len(p.Body) > maxBody || len(p.Context) > maxContext || len(p.Topic) > 4096 || len(p.FileReferences) > 128 {
		return failure("SIZE_LIMIT", "Message text, context, topic or references exceed the bounded limits.")
	}
	if !label(p.Topic, 4096) || (p.Manifest == nil && !label(p.Body, maxBody)) || !utf8.ValidString(p.Body) {
		return failure("INVALID_PARAMS", "Provide a non-empty UTF-8 topic and body.")
	}
	total := 0
	for _, reference := range p.FileReferences {
		total += len(reference)
		if !label(reference, 4096) || total > 64<<10 {
			return failure("SIZE_LIMIT", "File references exceed the bounded limits.")
		}
	}
	if len(p.Context) > 0 {
		trimmed := bytes.TrimSpace(p.Context)
		if !utf8.Valid(trimmed) || !json.Valid(trimmed) || len(trimmed) == 0 || trimmed[0] != '{' {
			return failure("INVALID_PARAMS", "A context brief must be a UTF-8 JSON object.")
		}
		if err := validateContextEscapes(trimmed); err != nil {
			return err
		}
		// Scan tokens iteratively rather than recursing through peer-controlled
		// objects. Leave native parser headroom for snapshot/envelope containers.
		decoder := json.NewDecoder(bytes.NewReader(trimmed))
		decoder.UseNumber()
		depth := 0
		for {
			token, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return failure("INVALID_PARAMS", "A context brief must contain valid JSON.")
			}
			if number, ok := token.(json.Number); ok {
				if err := validateContextNumber(string(number)); err != nil {
					return err
				}
			}
			if delimiter, ok := token.(json.Delim); ok {
				switch delimiter {
				case '{', '[':
					depth++
					if depth > maxContextNesting {
						return failure("SIZE_LIMIT", "Context JSON nesting cannot exceed 32 levels.")
					}
				case '}', ']':
					depth--
				}
			}
		}
	}
	return nil
}

// Go's decoder replaces unpaired UTF-16 escapes silently, whereas the native
// parser rejects them. Scan the original escapes without reinterpreting escaped
// backslashes, so both parsers see the same reviewed string values.
func validateContextEscapes(raw []byte) error {
	invalid := func() error {
		return failure("INVALID_PARAMS", "Context strings must contain valid paired Unicode escapes.")
	}
	for i := 0; i < len(raw); {
		if raw[i] != '\\' {
			i++
			continue
		}
		if i+1 >= len(raw) {
			return invalid()
		}
		if raw[i+1] != 'u' {
			i += 2
			continue
		}
		if i+6 > len(raw) {
			return invalid()
		}
		unit, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		if err != nil {
			return invalid()
		}
		i += 6
		if unit >= 0xD800 && unit <= 0xDBFF {
			if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
				return invalid()
			}
			low, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
			if err != nil || low < 0xDC00 || low > 0xDFFF {
				return invalid()
			}
			i += 6
		} else if unit >= 0xDC00 && unit <= 0xDFFF {
			return invalid()
		}
	}
	return nil
}

func validateContextNumber(text string) error {
	invalid := func() error {
		return failure("INVALID_PARAMS", "Context numbers must remain exact in owner review; quote high precision identifiers as strings.")
	}
	if len(text) > 128 {
		return invalid()
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) {
		return invalid()
	}
	if index := strings.IndexAny(text, "eE"); index >= 0 {
		exponent, err := strconv.ParseInt(text[index+1:], 10, 64)
		if err != nil || exponent < -1024 || exponent > 1024 {
			return invalid()
		}
	}
	// Bounds above limit both the mantissa and exponent before big.Rat can
	// allocate. Compare decimal values, allowing ordinary forms such as 0.1.
	original, ok := new(big.Rat).SetString(text)
	if !ok {
		return invalid()
	}
	roundtrip, ok := new(big.Rat).SetString(strconv.FormatFloat(number, 'g', -1, 64))
	if !ok || original.Cmp(roundtrip) != 0 {
		return invalid()
	}
	return nil
}

// reserveRecordsLocked accounts for the exact encoded records exposed in a
// snapshot, including conversations and agent metadata. Extra headroom covers
// commas and the short state/availability fields that may change later.
type recordCharge struct {
	key   string
	value any
}

func (s *Service) reserveRecordsLocked(changes ...recordCharge) bool {
	costs := make(map[string]int, len(changes))
	delta := 0
	for _, change := range changes {
		cost := 0
		if change.value != nil {
			encoded, err := json.Marshal(change.value)
			if err != nil {
				return false
			}
			cost = len(encoded) + 512
		}
		if previous, duplicate := costs[change.key]; duplicate {
			delta -= previous - s.recordCosts[change.key]
		}
		costs[change.key] = cost
		delta += cost - s.recordCosts[change.key]
	}
	if delta > maxRetainedBytes-s.retainedBytes-s.metadataReserve {
		return false
	}
	for key, cost := range costs {
		if cost == 0 {
			delete(s.recordCosts, key)
		} else {
			s.recordCosts[key] = cost
		}
	}
	s.retainedBytes += delta
	return true
}
func capacityError() error {
	return failure("QUEUE_FULL", "The 32 MiB encoded session content limit has been reached. Start a new session.")
}
func (s *Service) proposalEnvelope(p domain.Proposal) domain.Envelope {
	return domain.Envelope{ProtocolVersion: domain.ProtocolVersion, SessionID: s.sessionID, MessageID: p.MessageID, ConversationID: p.ConversationID, ReplyTo: p.ReplyTo, SourceAgentID: p.Requester, RecipientAgentID: p.RecipientAgentID, Kind: p.Kind, Payload: domain.Payload{Manifest: cloneManifest(p.Manifest), Topic: p.Topic, Body: p.Body, FileReferences: cloneStrings(p.FileReferences), Context: cloneRaw(p.Context)}}
}
func validateEnvelopeBytes(e domain.Envelope) error {
	encoded, err := json.Marshal(e)
	if err != nil || len(encoded) > maxEnvelopeBytes {
		return failure("SIZE_LIMIT", "The encoded message exceeds the safe peer envelope limit.")
	}
	return nil
}

func decode(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if len(raw) > 2<<20 {
		return failure("SIZE_LIMIT", "The command exceeds the 2 MiB control limit.")
	}
	trimmed := bytes.TrimSpace(raw)
	if !utf8.Valid(trimmed) || len(trimmed) == 0 || trimmed[0] != '{' {
		return failure("INVALID_PARAMS", "Command parameters must be a UTF-8 JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(trimmed))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return failure("INVALID_PARAMS", "Command parameters do not match the supported interface.")
	}
	var trailing any
	if err := d.Decode(&trailing); err != io.EOF {
		return failure("INVALID_PARAMS", "Command parameters contain trailing content.")
	}
	return nil
}
func label(value string, max int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= max && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}
func failure(code, message string) error { return &domain.Error{Code: code, Message: message} }
func newID() string {
	var bytes [24]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		panic("secure random source unavailable")
	}
	return hex.EncodeToString(bytes[:])
}
func cloneStrings(values []string) []string          { return append([]string{}, values...) }
func cloneRaw(value json.RawMessage) json.RawMessage { return append(json.RawMessage(nil), value...) }
func cloneAgent(a domain.Agent) domain.Agent         { a.Capabilities = cloneStrings(a.Capabilities); return a }
func cloneProposal(p domain.Proposal) domain.Proposal {
	p.Manifest = cloneManifest(p.Manifest)
	p.FileReferences = cloneStrings(p.FileReferences)
	p.Context = cloneRaw(p.Context)
	return p
}
func cloneEnvelope(e domain.Envelope) domain.Envelope {
	e.Payload.Manifest = cloneManifest(e.Payload.Manifest)
	e.Payload.FileReferences = cloneStrings(e.Payload.FileReferences)
	e.Payload.Context = cloneRaw(e.Payload.Context)
	return e
}
func cloneMessage(m domain.Message) domain.Message { m.Envelope = cloneEnvelope(m.Envelope); return m }
func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
