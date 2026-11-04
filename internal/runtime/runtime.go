// Package runtime composes the session core with private owner IPC, host IPC and TLS peers.
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"securetunnel/internal/adapters/localipc"
	"securetunnel/internal/adapters/peer"
	"securetunnel/internal/application"
	"securetunnel/internal/domain"
)

type Config struct{ OwnerLabel, ListenAddress string }
type Runtime struct {
	core      *application.Service
	peer      *peer.Node
	identity  *peer.Identity
	hosts     *localipc.Server
	hostToken string
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	files     *fileManager
}
type RuntimeInfo struct {
	Endpoint        string `json:"endpoint"`
	Fingerprint     string `json:"fingerprint"`
	HostEndpoint    string `json:"hostEndpoint"`
	HostToken       string `json:"hostToken"`
	ProtocolVersion string `json:"protocolVersion"`
}
type Snapshot struct {
	domain.Snapshot
	Runtime RuntimeInfo `json:"runtime"`
}
type wireMessage struct {
	TransferID string           `json:"transferId,omitempty"`
	Endpoint   string           `json:"endpoint,omitempty"`
	Type       string           `json:"type"`
	Agents     []domain.Agent   `json:"agents,omitempty"`
	Envelope   *domain.Envelope `json:"envelope,omitempty"`
	MessageID  string           `json:"messageId,omitempty"`
}

func New(parent context.Context, cfg Config) (*Runtime, error) {
	ctx, cancel := context.WithCancel(parent)
	r := &Runtime{ctx: ctx, cancel: cancel, core: application.New(application.Config{OwnerLabel: cfg.OwnerLabel})}
	identity, err := peer.NewIdentity()
	if err != nil {
		cancel()
		return nil, err
	}
	r.identity = identity
	r.files, err = newFileManager()
	if err != nil {
		cancel()
		return nil, err
	}
	r.core.ReserveFileMetadata(2 << 20)
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		r.files.store.Close()
		cancel()
		return nil, err
	}
	r.hostToken = hex.EncodeToString(secret)
	r.peer, err = peer.NewNode(peer.Config{Identity: identity, ListenAddress: cfg.ListenAddress, OnMessage: r.receive, OnConnect: r.connected, OnDisconnect: r.disconnected, OnFile: r.receiveFile})
	if err != nil {
		r.files.store.Close()
		cancel()
		return nil, err
	}
	r.core.SetSender(func(peerID string, envelope domain.Envelope) error {
		if err := r.offerSent(envelope); err != nil {
			return err
		}
		return r.send(peerID, wireMessage{Type: "message", Envelope: &envelope})
	})
	r.hosts, err = localipc.NewServer(localipc.Config{Token: r.hostToken, Handle: r.callHost, OnDisconnect: func(hostID string) { r.core.SetHostAvailability(hostID, "offline"); r.advertiseAll() }})
	if err != nil {
		r.Close()
		return nil, err
	}
	if err = r.peer.Start(ctx); err != nil {
		r.Close()
		return nil, err
	}
	if err = r.hosts.Start(ctx); err != nil {
		r.Close()
		return nil, err
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.fileSnapshot(r.core.Snapshot())
			}
		}
	}()
	return r, nil
}
func (r *Runtime) Snapshot() Snapshot {
	core := r.core.Snapshot()
	core.Selections, core.Transfers = r.fileSnapshot(core)
	return Snapshot{Snapshot: core, Runtime: RuntimeInfo{Endpoint: r.peer.Address(), Fingerprint: r.identity.Fingerprint, HostEndpoint: r.hosts.Address(), HostToken: r.hostToken, ProtocolVersion: domain.ProtocolVersion}}
}
func (r *Runtime) CallOwner(method string, params json.RawMessage) (any, error) {
	if method == "snapshot" {
		return r.Snapshot(), nil
	}
	if r.core.Snapshot().Ended {
		return nil, &domain.Error{Code: "SESSION_ENDED", Message: "This Secure session has ended. Restart to begin a new session."}
	}
	if value, err, handled := r.fileOwner(method, params); handled {
		return value, err
	}
	if method == "propose_question" || method == "propose_reply" {
		if value, err, handled := r.proposeFiles(method, params); handled {
			return value, err
		}
	}
	switch method {
	case "disconnect_peer":
		var p struct {
			PeerID string `json:"peerId"`
		}
		if json.Unmarshal(params, &p) != nil || p.PeerID == "" {
			return nil, &domain.Error{Code: "INVALID_PARAMS", Message: "Provide a peer ID."}
		}
		// Validate before revoking; core performs strict field validation.
		value, err := r.core.Call("owner", "", method, params)
		if err != nil {
			return nil, err
		}
		r.peer.Disconnect(p.PeerID)
		// Any OnConnect already in progress has finished when Disconnect returns.
		_, _ = r.core.Call("owner", "", method, params)
		r.fileSnapshot(r.core.Snapshot())
		return value, nil
	case "pair_peer", "trust_peer":
		var p struct {
			Endpoint    string `json:"endpoint"`
			Fingerprint string `json:"fingerprint"`
		}
		if json.Unmarshal(params, &p) != nil || p.Fingerprint == "" {
			return nil, &domain.Error{Code: "INVALID_REQUEST", Message: "Enter the full peer fingerprint and endpoint."}
		}
		if err := r.peer.Trust(p.Fingerprint); err != nil {
			return nil, &domain.Error{Code: "INVALID_FINGERPRINT", Message: "Use the complete SHA-256 public-key fingerprint."}
		}
		if method == "trust_peer" {
			return map[string]string{"state": "verification_pending", "fingerprint": p.Fingerprint}, nil
		}
		ctx, cancel := context.WithTimeout(r.ctx, 8*time.Second)
		defer cancel()
		info, err := r.peer.Connect(ctx, p.Endpoint, p.Fingerprint)
		if err != nil {
			return nil, &domain.Error{Code: "PEER_UNVERIFIED", Message: "Connection failed. Both owners must trust the other fingerprint and use a reachable endpoint."}
		}
		return domain.Peer{PeerID: info.PeerID, Endpoint: info.Endpoint, Fingerprint: info.Fingerprint, State: "verified"}, nil
	case "end_session":
		r.Close()
		return map[string]string{"state": "session_ended"}, nil
	default:
		value, err := r.core.Call("owner", "", method, params)
		if err == nil {
			r.fileSnapshot(r.core.Snapshot())
		}
		if err == nil && method == "delete_agent" {
			var p struct {
				AgentID string `json:"agentId"`
			}
			_ = json.Unmarshal(params, &p)
			r.hosts.CloseHost(p.AgentID)
		}
		if err == nil && (method == "register_agent" || method == "delete_agent") {
			r.advertiseAll()
		}
		return value, err
	}
}
func (r *Runtime) callHost(hostID, method string, params json.RawMessage) (any, error) {
	value, err := r.core.Call("host", hostID, method, params)
	if err == nil && (method == "register_agent" || method == "inbox_poll") {
		r.advertiseAll()
	}
	return value, err
}
func (r *Runtime) connected(info peer.Info) {
	r.core.AddPeer(domain.Peer{PeerID: info.PeerID, Endpoint: info.Endpoint, Fingerprint: info.Fingerprint, State: "verified"})
	r.advertise(info.PeerID)
}
func (r *Runtime) disconnected(peerID string) {
	for _, p := range r.core.Snapshot().Peers {
		if p.PeerID == peerID {
			p.State = "closed"
			r.core.AddPeer(p)
			break
		}
	}
	r.fileSnapshot(r.core.Snapshot())
}
func (r *Runtime) advertise(peerID string) {
	snapshot := r.core.Snapshot()
	agents := make([]domain.Agent, 0)
	for _, a := range snapshot.Agents {
		if a.PeerID == "" {
			agents = append(agents, a)
		}
	}
	_ = r.send(peerID, wireMessage{Type: "agents", Agents: agents, Endpoint: r.peer.Address()})
}
func (r *Runtime) advertiseAll() {
	for _, p := range r.core.Snapshot().Peers {
		if p.State == "verified" {
			r.advertise(p.PeerID)
		}
	}
}
func (r *Runtime) send(peerID string, message wireMessage) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return r.peer.Send(peerID, data)
}
func (r *Runtime) receive(peerID string, data json.RawMessage) error {
	var message wireMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return errors.New("invalid peer message")
	}
	switch message.Type {
	case "agents":
		if message.Endpoint != "" {
			if err := r.setPeerEndpoint(peerID, message.Endpoint); err != nil {
				return err
			}
		}
		if len(message.Agents) > 32 {
			return errors.New("too many advertised agents")
		}
		return r.core.SetPeerAgents(peerID, message.Agents)
	case "message":
		if message.Envelope == nil {
			return errors.New("missing envelope")
		}
		if err := r.core.Receive(peerID, *message.Envelope); err != nil {
			return err
		}
		if err := r.receiveOffer(peerID, *message.Envelope); err != nil {
			return err
		}
		return r.send(peerID, wireMessage{Type: "ack", MessageID: message.Envelope.MessageID})
	case "ack":
		if message.MessageID == "" {
			return errors.New("missing acknowledgement identity")
		}
		err := r.core.Acknowledge(peerID, message.MessageID)
		// Owner deletion can race a valid peer acknowledgement. Missing local
		// history must not terminate unrelated conversations on this connection.
		if domain.Code(err) == "NOT_FOUND" || domain.Code(err) == "OPERATION_FINAL" {
			return nil
		}
		return err
	case "transfer_accept", "transfer_decline", "transfer_cancel":
		return r.fileControl(peerID, message.Type, message.TransferID)
	default:
		return errors.New("unsupported peer message")
	}
}
func (r *Runtime) Close() {
	r.closeOnce.Do(func() {
		r.core.Close()
		r.closeFiles()
		r.cancel()
		if r.hosts != nil {
			r.hosts.Close()
		}
		if r.peer != nil {
			r.peer.Close()
		}
	})
}
