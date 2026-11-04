package localipc

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

type Config struct {
	Token        string
	Handle       func(hostID, method string, params json.RawMessage) (any, error)
	OnDisconnect func(hostID string)
}
type Server struct {
	cfg         Config
	mu          sync.Mutex
	listener    net.Listener
	connections map[net.Conn]struct{}
	bindings    map[net.Conn]string
	closed      bool
	slots       chan struct{}
	wg          sync.WaitGroup
	doneCh      chan struct{}
}
type request struct {
	Token  string          `json:"token"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}
type response struct {
	Result any       `json:"result,omitempty"`
	Error  *RPCError `json:"error,omitempty"`
}

func NewServer(cfg Config) (*Server, error) {
	if cfg.Token == "" || cfg.Handle == nil {
		return nil, errors.New("host IPC requires a token and handler")
	}
	return &Server{cfg: cfg, connections: make(map[net.Conn]struct{}), bindings: make(map[net.Conn]string), slots: make(chan struct{}, 16)}, nil
}
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.listener != nil || s.closed {
		s.mu.Unlock()
		return errors.New("host IPC already started or closed")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.listener = listener
	s.wg.Add(1)
	s.mu.Unlock()
	done := s.done()
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-done:
		}
	}()
	go s.accept()
	return nil
}
func (s *Server) done() <-chan struct{} {
	// Context cancellation owns shutdown; this channel is closed by Close.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doneCh == nil {
		s.doneCh = make(chan struct{})
	}
	return s.doneCh
}
func (s *Server) Address() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}
func (s *Server) accept() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		select {
		case s.slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			conn.Close()
			<-s.slots
			return
		}
		s.connections[conn] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(conn)
	}
}
func (s *Server) serve(conn net.Conn) {
	hostID := ""
	defer func() {
		conn.Close()
		s.mu.Lock()
		delete(s.connections, conn)
		delete(s.bindings, conn)
		s.mu.Unlock()
		<-s.slots
		if hostID != "" && s.cfg.OnDisconnect != nil {
			s.cfg.OnDisconnect(hostID)
		}
		s.wg.Done()
	}()
	for {
		frameTimeout := 10 * time.Second
		if hostID == "" {
			frameTimeout = 5 * time.Second
		}
		raw, err := readHostFrame(conn, hostID != "", frameTimeout)
		if err != nil {
			return
		}
		var req request
		if json.Unmarshal(raw, &req) != nil {
			return
		}
		if subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.cfg.Token)) != 1 {
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			WriteFrame(conn, response{Error: &RPCError{Code: "UNAUTHORIZED", Message: "Host session authentication failed."}})
			return
		}
		// Serialize registration binding with CloseHost so deletion cannot miss a
		// host whose core registration exists but whose reply is still pending.
		if req.Method == "register_agent" {
			s.mu.Lock()
		}
		result, callErr := s.dispatch(hostID, req)
		if callErr == nil && req.Method == "register_agent" {
			data, _ := json.Marshal(result)
			var agent struct {
				AgentID string `json:"agentId"`
			}
			json.Unmarshal(data, &agent)
			if agent.AgentID == "" {
				callErr = errors.New("registration returned no host identity")
			} else {
				hostID = agent.AgentID
				s.bindings[conn] = hostID
			}
		}
		if req.Method == "register_agent" {
			s.mu.Unlock()
		}
		reply := response{Result: result}
		if callErr != nil {
			reply = response{Error: SafeError(callErr)}
		}
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if writeErr := WriteFrame(conn, reply); writeErr != nil {
			if !errors.Is(writeErr, ErrFrameSize) {
				return
			}
			if WriteFrame(conn, response{Error: &RPCError{Code: "SIZE_LIMIT", Message: "This result exceeds the host response limit. Request a smaller batch."}}) != nil {
				return
			}
		}
	}
}

// CloseHost closes only the authenticated connection bound to this registration.
func (s *Server) CloseHost(hostID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn, id := range s.bindings {
		if id == hostID {
			conn.Close()
		}
	}
}

// Authenticated helpers may remain idle while their host is paused. Once a
// frame begins, its header and body still have a bounded completion deadline.
func readHostFrame(conn net.Conn, authenticated bool, frameTimeout time.Duration) (json.RawMessage, error) {
	if authenticated {
		conn.SetReadDeadline(time.Time{})
	} else {
		conn.SetReadDeadline(time.Now().Add(frameTimeout))
	}
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		return nil, err
	}
	conn.SetReadDeadline(time.Now().Add(frameTimeout))
	defer conn.SetReadDeadline(time.Time{})
	return ReadFrame(io.MultiReader(bytes.NewReader(first[:]), conn))
}
func (s *Server) dispatch(hostID string, req request) (any, error) {
	switch req.Method {
	case "register_agent":
		if hostID != "" {
			return nil, &RPCError{Code: "FORBIDDEN", Message: "A host connection has already registered."}
		}
	case "list_agents", "propose_question", "propose_reply", "inbox_poll", "offer_attachments", "operation_status", "cancel_operation":
		if hostID == "" {
			return nil, &RPCError{Code: "UNAUTHORIZED", Message: "Register this host connection first."}
		}
	default:
		return nil, &RPCError{Code: "FORBIDDEN", Message: "This operation is not available to agent hosts."}
	}
	return s.cfg.Handle(hostID, req.Method, req.Params)
}
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.doneCh == nil {
		s.doneCh = make(chan struct{})
	}
	close(s.doneCh)
	var err error
	if s.listener != nil {
		err = s.listener.Close()
	}
	for conn := range s.connections {
		conn.Close()
	}
	s.mu.Unlock()
	return err
}
