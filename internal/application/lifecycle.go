package application

import (
	"encoding/json"
)

// Deletion only removes this owner's live records; it cannot retract a disclosure.
func (s *Service) deleteLocked(method string, raw json.RawMessage) (any, error) {
	var id string
	switch method {
	case "delete_message":
		var p struct {
			MessageID string `json:"messageId"`
		}
		if err := decode(raw, &p); err != nil {
			return nil, err
		}
		id = p.MessageID
		m, ok := s.messages[id]
		if !ok {
			return nil, failure("NOT_FOUND", "Message not found.")
		}
		if m.State == "sending" {
			return nil, failure("OPERATION_PENDING", "The disclosure is already sending.")
		}
		for pid, p0 := range s.proposals {
			if p0.ReplyTo == id && p0.State == "awaiting_owner" {
				s.removeProposalLocked(pid)
			}
		}
		for aid, ids := range s.inboxes {
			kept := ids[:0]
			for _, mid := range ids {
				if mid != id {
					kept = append(kept, mid)
				} else {
					s.peerInboxCount[s.messagePeers[mid]]--
				}
			}
			s.inboxes[aid] = kept
		}
		delete(s.messages, id)
		delete(s.messageProposals, id)
		delete(s.messagePeers, id)
		s.reserveRecordsLocked(recordCharge{"message/" + id, nil})
	case "delete_agent":
		var p struct {
			AgentID string `json:"agentId"`
		}
		if err := decode(raw, &p); err != nil {
			return nil, err
		}
		id = p.AgentID
		a, ok := s.agents[id]
		if !ok {
			return nil, failure("NOT_FOUND", "Agent not found.")
		}
		if a.PeerID != "" {
			return nil, failure("FORBIDDEN", "Disconnect the remote peer instead.")
		}
		for cid, c := range s.conversations {
			if contains(c.ParticipantIDs, id) {
				s.removeConversationLocked(cid)
			}
		}
		delete(s.agents, id)
		delete(s.inboxes, id)
		s.reserveRecordsLocked(recordCharge{"agent/" + id, nil})
	case "delete_conversation":
		var p struct {
			ConversationID string `json:"conversationId"`
		}
		if err := decode(raw, &p); err != nil {
			return nil, err
		}
		id = p.ConversationID
		if _, ok := s.conversations[id]; !ok {
			return nil, failure("NOT_FOUND", "Conversation not found.")
		}
		s.removeConversationLocked(id)
	case "delete_proposal":
		var p struct {
			ProposalID string `json:"proposalId"`
		}
		if err := decode(raw, &p); err != nil {
			return nil, err
		}
		id = p.ProposalID
		p0, ok := s.proposals[id]
		if !ok {
			return nil, failure("NOT_FOUND", "Proposal not found.")
		}
		if p0.State == "sending" {
			return nil, failure("OPERATION_PENDING", "The disclosure is already sending.")
		}
		s.removeProposalLocked(id)
	case "disconnect_peer":
		var p struct {
			PeerID string `json:"peerId"`
		}
		if err := decode(raw, &p); err != nil {
			return nil, err
		}
		id = p.PeerID
		if _, ok := s.peers[id]; !ok {
			return nil, failure("NOT_FOUND", "Peer not found.")
		}
		for pid, p := range s.proposals {
			if s.proposalPeers[pid] == id && p.State == "awaiting_owner" {
				p.State = "cancelled"
				s.proposals[pid] = p
			}
		}
		for aid, a := range s.agents {
			if a.PeerID == id {
				delete(s.agents, aid)
				s.reserveRecordsLocked(recordCharge{"agent/" + aid, nil})
			}
		}
		delete(s.peers, id)
		s.reserveRecordsLocked(recordCharge{"peer/" + id, nil})
	}
	s.compactOrdersLocked()
	state := "deleted"
	if method == "disconnect_peer" {
		state = "disconnected"
	}
	return map[string]string{"state": state}, nil
}
func (s *Service) removeProposalLocked(id string) {
	delete(s.proposals, id)
	delete(s.proposalPeers, id)
	s.reserveRecordsLocked(recordCharge{"proposal/" + id, nil})
}
func (s *Service) removeConversationLocked(id string) {
	// Tombstones share the same bounded capacity as live conversations.
	s.deletedConversations[id] = true
	delete(s.conversations, id)
	s.reserveRecordsLocked(recordCharge{"conversation/" + id, nil})
	for pid, p := range s.proposals {
		if p.ConversationID == id {
			s.removeProposalLocked(pid)
		}
	}
	for mid, m := range s.messages {
		if m.ConversationID == id {
			delete(s.messages, mid)
			delete(s.messageProposals, mid)
			s.reserveRecordsLocked(recordCharge{"message/" + mid, nil})
		}
	}
	for aid, ids := range s.inboxes {
		kept := ids[:0]
		for _, mid := range ids {
			if _, ok := s.messages[mid]; ok {
				kept = append(kept, mid)
			} else {
				s.peerInboxCount[s.messagePeers[mid]]--
			}
		}
		s.inboxes[aid] = kept
	}
	for mid := range s.messagePeers {
		if _, ok := s.messages[mid]; !ok {
			delete(s.messagePeers, mid)
		}
	}
}
func filterOrder[T any](ids []string, records map[string]T) []string {
	out := ids[:0]
	for _, id := range ids {
		if _, ok := records[id]; ok {
			out = append(out, id)
		}
	}
	return out
}
func (s *Service) compactOrdersLocked() {
	s.agentOrder = filterOrder(s.agentOrder, s.agents)
	s.peerOrder = filterOrder(s.peerOrder, s.peers)
	s.proposalOrder = filterOrder(s.proposalOrder, s.proposals)
	s.messageOrder = filterOrder(s.messageOrder, s.messages)
	s.conversationOrder = filterOrder(s.conversationOrder, s.conversations)
}
