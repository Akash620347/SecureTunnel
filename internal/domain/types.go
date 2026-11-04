// Package domain defines the ephemeral Secure session's bounded data contracts.
package domain

import (
	"encoding/json"
	"errors"
	"time"
)

const ProtocolVersion = "secure-lan/1"

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func Code(err error) string {
	var target *Error
	if errors.As(err, &target) {
		return target.Code
	}
	if err != nil {
		return "INTERNAL_ERROR"
	}
	return ""
}

type Peer struct {
	PeerID      string `json:"peerId"`
	Endpoint    string `json:"endpoint"`
	Fingerprint string `json:"fingerprint"`
	State       string `json:"state"`
}

type Agent struct {
	AgentID      string   `json:"agentId"`
	HostKind     string   `json:"hostKind"`
	OwnerLabel   string   `json:"ownerLabel"`
	Availability string   `json:"availability"`
	PeerID       string   `json:"peerId"`
	Capabilities []string `json:"capabilities"`
}

type Payload struct {
	Manifest       *Manifest       `json:"manifest,omitempty"`
	Topic          string          `json:"topic"`
	Body           string          `json:"body"`
	FileReferences []string        `json:"fileReferences"`
	Context        json.RawMessage `json:"context,omitempty"`
}

type Envelope struct {
	ProtocolVersion  string  `json:"protocolVersion"`
	SessionID        string  `json:"sessionId"`
	MessageID        string  `json:"messageId"`
	ConversationID   string  `json:"conversationId"`
	ReplyTo          string  `json:"replyTo,omitempty"`
	SourceAgentID    string  `json:"sourceAgentId"`
	RecipientAgentID string  `json:"recipientAgentId"`
	Kind             string  `json:"kind"`
	Payload          Payload `json:"payload"`
}

type Proposal struct {
	Manifest         *Manifest       `json:"manifest,omitempty"`
	ProposalID       string          `json:"proposalId"`
	Requester        string          `json:"requester"`
	RecipientAgentID string          `json:"recipientAgentId"`
	Topic            string          `json:"topic"`
	Body             string          `json:"body"`
	Kind             string          `json:"kind"`
	ConversationID   string          `json:"conversationId"`
	ReplyTo          string          `json:"replyTo,omitempty"`
	FileReferences   []string        `json:"fileReferences"`
	Context          json.RawMessage `json:"context,omitempty"`
	Digest           string          `json:"digest"`
	State            string          `json:"state"`
	ExpiresAt        time.Time       `json:"expiresAt"`
	MessageID        string          `json:"messageId,omitempty"`
}

type Message struct {
	Envelope
	State      string    `json:"state"`
	ReceivedAt time.Time `json:"receivedAt"`
}

type Conversation struct {
	ConversationID string   `json:"conversationId"`
	ParticipantIDs []string `json:"participantIds"`
	Topic          string   `json:"topic"`
	FileReferences []string `json:"fileReferences"`
	State          string   `json:"state"`
}

type Transfer struct {
	TransferID         string       `json:"transferId"`
	State              string       `json:"state"`
	MessageID          string       `json:"messageId"`
	PeerID             string       `json:"peerId"`
	Direction          string       `json:"direction"`
	Items              []Attachment `json:"items"`
	TotalBytes         int64        `json:"totalBytes"`
	BytesAcknowledged  int64        `json:"bytesAcknowledged"`
	RateBytesPerSecond float64      `json:"rateBytesPerSecond"`
	ETASeconds         *float64     `json:"etaSeconds,omitempty"`
	ErrorCode          string       `json:"errorCode,omitempty"`
	ErrorMessage       string       `json:"errorMessage,omitempty"`
}

type Attachment struct {
	AttachmentID string `json:"attachmentId"`
	Basename     string `json:"basename"`
	SHA256       string `json:"sha256"`
	Bytes        int64  `json:"bytes"`
}
type Manifest struct {
	TransferID string       `json:"transferId"`
	MessageID  string       `json:"messageId"`
	Items      []Attachment `json:"items"`
	TotalBytes int64        `json:"totalBytes"`
}
type Selection struct {
	SelectionID  string       `json:"selectionId"`
	State        string       `json:"state"`
	Items        []Attachment `json:"items"`
	ErrorCode    string       `json:"errorCode,omitempty"`
	ErrorMessage string       `json:"errorMessage,omitempty"`
}

type Snapshot struct {
	SessionID     string         `json:"sessionId"`
	OwnerLabel    string         `json:"ownerLabel"`
	Ended         bool           `json:"ended"`
	Agents        []Agent        `json:"agents"`
	Peers         []Peer         `json:"peers"`
	Proposals     []Proposal     `json:"proposals"`
	Messages      []Message      `json:"messages"`
	Conversations []Conversation `json:"conversations"`
	Transfers     []Transfer     `json:"transfers"`
	Selections    []Selection    `json:"selections"`
}
