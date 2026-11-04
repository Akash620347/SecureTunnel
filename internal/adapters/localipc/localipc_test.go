package localipc

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHostChannelRejectsOwnerCommandsAndBindsRegistration(t *testing.T) {
	var approvals atomic.Int32
	server, err := NewServer(Config{Token: "test-secret-session-token", Handle: func(hostID, method string, params json.RawMessage) (any, error) {
		if method == "register_agent" {
			return map[string]string{"agentId": "host-one"}, nil
		}
		if method == "approve_proposal" {
			approvals.Add(1)
		}
		return map[string]string{"hostId": hostID}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	c, err := Dial(ctx, server.Address(), "test-secret-session-token", map[string]string{"hostKind": "test", "ownerLabel": "owner"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var result map[string]string
	if err = c.Call("inbox_poll", map[string]int{"limit": 1}, &result); err != nil {
		t.Fatal(err)
	}
	if result["hostId"] != "host-one" {
		t.Fatalf("host identity not bound: %#v", result)
	}
	if err = c.Call("approve_proposal", map[string]string{}, &result); err == nil {
		t.Fatal("owner command accepted")
	}
	if approvals.Load() != 0 {
		t.Fatal("owner handler was dispatched")
	}
}

func TestHostChannelRejectsBadToken(t *testing.T) {
	var calls atomic.Int32
	s, err := NewServer(Config{Token: "correct-token", Handle: func(string, string, json.RawMessage) (any, error) { calls.Add(1); return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := Dial(ctx, s.Address(), "wrong-token", map[string]string{})
	if c != nil {
		c.Close()
	}
	if err == nil {
		t.Fatal("bad token accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("unauthorized handler executed")
	}
}

func TestOversizedFrameRejectedBeforePayload(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { var header [4]byte; binary.BigEndian.PutUint32(header[:], MaxFrameBytes+1); a.Write(header[:]) }()
	b.SetReadDeadline(time.Now().Add(time.Second))
	_, err := ReadFrame(b)
	if !errors.Is(err, ErrFrameSize) {
		t.Fatalf("expected size rejection, got %v", err)
	}
}

func TestHostClientUsesAuthenticatedRegistrationForProposalSource(t *testing.T) {
	s, err := NewServer(Config{Token: "test-session-token", Handle: func(hostID, method string, params json.RawMessage) (any, error) {
		if method == "register_agent" {
			return map[string]string{"agentId": "bound-agent"}, nil
		}
		var proposal map[string]any
		json.Unmarshal(params, &proposal)
		return proposal, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := Dial(ctx, s.Address(), "test-session-token", map[string]string{"hostKind": "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	input := map[string]string{"body": "Why?", "recipientAgentId": "remote"}
	var proposal map[string]any
	if err = c.Call("propose_question", input, &proposal); err != nil {
		t.Fatal(err)
	}
	if proposal["sourceAgentId"] != "bound-agent" {
		t.Fatalf("registered source missing: %#v", proposal)
	}
	if _, ok := input["sourceAgentId"]; ok {
		t.Fatal("caller draft was mutated")
	}
}

func TestAuthenticatedHostCanResumeAfterIdleButPartialFramesExpire(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	done := make(chan error, 1)
	go func() { _, err := readHostFrame(b, true, 20*time.Millisecond); done <- err }()
	time.Sleep(40 * time.Millisecond)
	if err := WriteFrame(a, map[string]string{"method": "inbox_poll"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("idle authenticated host disconnected: %v", err)
	}
	c, d := net.Pipe()
	defer c.Close()
	defer d.Close()
	go func() { _, err := readHostFrame(d, true, 20*time.Millisecond); done <- err }()
	c.Write([]byte{0})
	if err := <-done; err == nil {
		t.Fatal("partial frame held connection indefinitely")
	}
}

func TestOversizedHostReplyDoesNotDisconnectRegisteredHost(t *testing.T) {
	s, err := NewServer(Config{Token: "test-session-token", Handle: func(hostID, method string, params json.RawMessage) (any, error) {
		if method == "register_agent" {
			return map[string]string{"agentId": "agent"}, nil
		}
		if method == "list_agents" {
			return strings.Repeat("a", MaxFrameBytes), nil
		}
		return map[string]string{"hostId": hostID}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := Dial(ctx, s.Address(), "test-session-token", map[string]string{"hostKind": "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var result any
	err = c.Call("list_agents", map[string]any{}, &result)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "SIZE_LIMIT" {
		t.Fatalf("expected explicit limit, got %v", err)
	}
	if err = c.Call("operation_status", map[string]string{"operationId": "test"}, &result); err != nil {
		t.Fatalf("host disconnected after bounded error: %v", err)
	}
}
