package runtime

import (
	"context"
	"errors"
	"securetunnel/internal/adapters/localipc"
	"testing"
	"time"
)

func TestOwnerDeleteClosesHostAndAdvertisesRemoval(t *testing.T) {
	r, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	client, err := localipc.Dial(context.Background(), r.hosts.Address(), r.hostToken, map[string]string{"hostKind": "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	remote, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	_, err = remote.CallOwner("trust_peer", raw(map[string]string{"fingerprint": r.identity.Fingerprint}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.CallOwner("pair_peer", raw(map[string]string{"endpoint": remote.peer.Address(), "fingerprint": remote.identity.Fingerprint}))
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool { return len(remote.core.Snapshot().Agents) == 1 })

	if _, err = r.CallOwner("delete_agent", raw(map[string]string{"agentId": client.AgentID})); err != nil {
		t.Fatal(err)
	}
	if err = client.Call("inbox_poll", map[string]string{}, nil); err == nil {
		t.Fatal("deleted host socket still usable")
	}
	var rpcErr *localipc.RPCError
	if errors.As(err, &rpcErr) {
		t.Fatalf("socket remained open: %v", err)
	}
	waitUntil(t, func() bool { return len(remote.core.Snapshot().Agents) == 0 })
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("lifecycle did not propagate")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestOwnerDisconnectRevokesPinAndRemovesCards(t *testing.T) {
	a, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	_, err = b.CallOwner("trust_peer", raw(map[string]string{"fingerprint": a.identity.Fingerprint}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.CallOwner("pair_peer", raw(map[string]string{"endpoint": b.peer.Address(), "fingerprint": b.identity.Fingerprint}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.CallOwner("disconnect_peer", raw(map[string]string{"peerId": b.identity.Fingerprint})); err != nil {
		t.Fatal(err)
	}
	if len(a.core.Snapshot().Peers) != 0 {
		t.Fatal("peer retained")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err = a.peer.Connect(ctx, b.peer.Address(), b.identity.Fingerprint); err == nil {
		t.Fatal("pin still trusted")
	}
	if err = a.peer.Send(b.identity.Fingerprint, raw(map[string]string{"type": "agents"})); err == nil {
		t.Fatal("link still open")
	}
}
