package peer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestNode(t *testing.T, receive func(string, json.RawMessage) error) (*Node, *Identity, <-chan Info, <-chan string) {
	t.Helper()
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	connected := make(chan Info, 16)
	disconnected := make(chan string, 16)
	n, err := NewNode(Config{Identity: id, OnMessage: receive, OnConnect: func(info Info) { connected <- info }, OnDisconnect: func(id string) { disconnected <- id }})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n, id, connected, disconnected
}

func trustBoth(t *testing.T, a *Node, aid *Identity, b *Node, bid *Identity) {
	t.Helper()
	if err := a.Trust(bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := b.Trust(aid.Fingerprint); err != nil {
		t.Fatal(err)
	}
}

func waitInfo(t *testing.T, ch <-chan Info) Info {
	t.Helper()
	select {
	case info := <-ch:
		return info
	case <-time.After(3 * time.Second):
		t.Fatal("authenticated connection callback missing")
		return Info{}
	}
}

// Removing either pin check would disclose a question before both owners consent.
func TestBothOwnersMustTrustBeforePayload(t *testing.T) {
	received := make(chan json.RawMessage, 2)
	a, aid, _, _ := newTestNode(t, nil)
	b, bid, bc, _ := newTestNode(t, func(_ string, p json.RawMessage) error { received <- p; return nil })
	if _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); err == nil {
		t.Fatal("dial without local owner trust succeeded")
	}
	if err := a.Trust(bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); err == nil {
		t.Fatal("dial without remote owner trust succeeded")
	}
	select {
	case <-received:
		t.Fatal("untrusted payload delivered")
	default:
	}
	if err := b.Trust(aid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	info, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if info.PeerID != bid.Fingerprint || info.Fingerprint != bid.Fingerprint {
		t.Fatalf("peer identity not bound to pin: %+v", info)
	}
	if got := waitInfo(t, bc); got.PeerID != aid.Fingerprint {
		t.Fatalf("inbound peer = %+v", got)
	}
	if err := a.Send(bid.Fingerprint, json.RawMessage(`{"kind":"question","body":"why?"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-received:
		if string(p) != `{"kind":"question","body":"why?"}` {
			t.Fatalf("payload = %s", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("message not delivered")
	}
}

// A mismatched endpoint identity must fail even if the supplied pin is approved.
func TestPinnedIdentityMismatch(t *testing.T) {
	a, _, _, _ := newTestNode(t, nil)
	b, _, _, _ := newTestNode(t, nil)
	other, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Trust(other.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Connect(context.Background(), b.Address(), other.Fingerprint); err == nil {
		t.Fatal("wrong endpoint identity accepted")
	}
}

// Concurrent calls must serialize full frames; closing a session must terminate links.
func TestConcurrentMessagesAndEndSession(t *testing.T) {
	received := make(chan int, 64)
	a, aid, _, _ := newTestNode(t, nil)
	b, bid, bc, bd := newTestNode(t, func(_ string, p json.RawMessage) error {
		var n int
		if err := json.Unmarshal(p, &n); err != nil {
			return err
		}
		received <- n
		return nil
	})
	trustBoth(t, a, aid, b, bid)
	if _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	waitInfo(t, bc)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := a.Send(bid.Fingerprint, json.RawMessage(fmt.Sprint(i))); err != nil {
				t.Errorf("Send: %v", err)
			}
		}(i)
	}
	wg.Wait()
	seen := map[int]bool{}
	for i := 0; i < 64; i++ {
		select {
		case n := <-received:
			if seen[n] {
				t.Fatalf("duplicate %d", n)
			}
			seen[n] = true
		case <-time.After(3 * time.Second):
			t.Fatal("framing lost a concurrent message")
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-bd:
		if id != aid.Fingerprint {
			t.Fatalf("disconnect id %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("remote did not observe end_session")
	}
	if err := a.Send(bid.Fingerprint, json.RawMessage(`{}`)); err == nil {
		t.Fatal("send after session end succeeded")
	}
	if err := a.Close(); err != nil {
		t.Fatal("Close must be idempotent:", err)
	}
}

func rawIdentity(t *testing.T, notBefore, notAfter time.Time) (tls.Certificate, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(19), Subject: pkix.Name{CommonName: "test"}, NotBefore: notBefore, NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}, hex.EncodeToString(sum[:])
}

func rawDial(t *testing.T, n *Node, cert tls.Certificate) *tls.Conn {
	t.Helper()
	// Only the fixture client skips server PKI: it sends no real application data.
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", n.Address(), &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Rejecting before allocation/dispatch contains malformed authenticated peers.
func TestMalformedFramesDisconnectWithoutDispatch(t *testing.T) {
	cases := []struct {
		name string
		wire []byte
	}{
		{"oversized", []byte{0, 32, 0, 1}},
		{"empty", []byte{0, 0, 0, 0}},
		{"bad-json", []byte{0, 0, 0, 1, '{'}},
		{"bad-utf8", []byte{0, 0, 0, 3, '"', 0xff, '"'}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			delivered := make(chan struct{}, 1)
			n, _, connected, disconnected := newTestNode(t, func(string, json.RawMessage) error { delivered <- struct{}{}; return nil })
			cert, fp := rawIdentity(t, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
			if err := n.Trust(fp); err != nil {
				t.Fatal(err)
			}
			conn := rawDial(t, n, cert)
			waitInfo(t, connected)
			if _, err := conn.Write(tc.wire); err != nil {
				t.Fatal(err)
			}
			select {
			case <-disconnected:
			case <-time.After(3 * time.Second):
				t.Fatal("malformed frame did not close link")
			}
			select {
			case <-delivered:
				t.Fatal("invalid frame dispatched")
			default:
			}
		})
	}
}

// Transport setup must obey the same bounded JSON framing as application data.
func TestHandshakeReadyIsBoundedJSONFrame(t *testing.T) {
	n, _, _, _ := newTestNode(t, nil)
	cert, fp := rawIdentity(t, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
	if err := n.Trust(fp); err != nil {
		t.Fatal(err)
	}
	conn := rawDial(t, n, cert)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal(err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 || length > 2*1024*1024 {
		t.Fatalf("unframed or unbounded ready record: %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(conn, payload); err != nil {
		t.Fatal(err)
	}
	var ready struct {
		Type            string `json:"type"`
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(payload, &ready); err != nil {
		t.Fatal(err)
	}
	if ready.Type != "ready" || ready.ProtocolVersion != "secure-lan/1" {
		t.Fatalf("ready record = %s", payload)
	}
}

func TestExpiredCertificateRejectedDespiteTrustedKey(t *testing.T) {
	n, _, connected, _ := newTestNode(t, nil)
	cert, fp := rawIdentity(t, time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour))
	if err := n.Trust(fp); err != nil {
		t.Fatal(err)
	}
	conn := rawDial(t, n, cert)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("expired certificate remained connected")
	}
	select {
	case <-connected:
		t.Fatal("expired certificate authenticated")
	default:
	}
}

func TestInvalidSelfSignatureRejectedDespiteTrustedKey(t *testing.T) {
	n, _, connected, _ := newTestNode(t, nil)
	cert, fp := rawIdentity(t, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
	// Corrupt the Ed25519 signature while preserving DER, the pinned public
	// key, and the private key used for TLS CertificateVerify proof.
	der := cert.Certificate[0]
	der[len(der)-1] ^= 1
	var err error
	cert.Leaf, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Trust(fp); err != nil {
		t.Fatal(err)
	}
	conn := rawDial(t, n, cert)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("invalid self-signature remained connected")
	}
	select {
	case <-connected:
		t.Fatal("invalid self-signature authenticated")
	default:
	}
}

// Silent unapproved sockets may consume only the bounded handshake workers.
func TestUntrustedHandshakeConcurrencyIsBounded(t *testing.T) {
	n, _, connected, _ := newTestNode(t, nil)
	for i := 0; i < 8; i++ {
		conn, err := net.DialTimeout("tcp", n.Address(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	deadline := time.Now().Add(time.Second)
	for {
		n.mu.Lock()
		pending := len(n.pending)
		n.mu.Unlock()
		if pending == 8 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected eight pending sockets, got %d", pending)
		}
		time.Sleep(time.Millisecond)
	}
	extra, err := net.DialTimeout("tcp", n.Address(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(time.Second))
	_, err = extra.Read(make([]byte, 1))
	if err == nil {
		t.Fatal("unapproved socket supplied application bytes")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("ninth untrusted handshake was retained")
	}
	select {
	case <-connected:
		t.Fatal("silent socket became authenticated")
	default:
	}
}

func TestReceiveErrorDisconnectsPeer(t *testing.T) {
	a, aid, _, _ := newTestNode(t, nil)
	b, bid, bc, bd := newTestNode(t, func(string, json.RawMessage) error { return errors.New("rejected") })
	trustBoth(t, a, aid, b, bid)
	if _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	waitInfo(t, bc)
	if err := a.Send(bid.Fingerprint, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-bd:
	case <-time.After(3 * time.Second):
		t.Fatal("handler rejection did not close link")
	}
}

func TestListenerAndFingerprintValidation(t *testing.T) {
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if len(id.Fingerprint) != 64 || strings.ToLower(id.Fingerprint) != id.Fingerprint {
		t.Fatalf("fingerprint %q", id.Fingerprint)
	}
	for _, address := range []string{"0.0.0.0:0", "[::]:0", "8.8.8.8:0", ":0", "localhost:0"} {
		if _, err := NewNode(Config{Identity: id, ListenAddress: address}); err == nil {
			t.Errorf("unsafe listener %q accepted", address)
		}
	}
	n, _, _, _ := newTestNode(t, nil)
	host, _, err := net.SplitHostPort(n.Address())
	if err != nil {
		t.Fatal(err)
	}
	if !net.ParseIP(host).IsLoopback() {
		t.Fatalf("default listener not loopback: %s", n.Address())
	}
	for _, fp := range []string{"", "abc", strings.Repeat("x", 64)} {
		if err := n.Trust(fp); err == nil {
			t.Errorf("invalid fingerprint %q accepted", fp)
		}
	}
	if err := n.Trust(strings.ToUpper(id.Fingerprint)); err != nil {
		t.Fatal("hex normalization:", err)
	}
}

// Every byte of both header and payload must survive short writes.
func TestFrameWriterHandlesShortWrites(t *testing.T) {
	w := &oneByteWriter{}
	if err := writeFrame(w, json.RawMessage(`{"n":7}`)); err != nil {
		t.Fatal(err)
	}
	if len(w.bytes) != 11 || binary.BigEndian.Uint32(w.bytes[:4]) != 7 || string(w.bytes[4:]) != `{"n":7}` {
		t.Fatalf("frame %v", w.bytes)
	}
	if err := writeFrame(zeroWriter{}, json.RawMessage(`{}`)); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero write = %v", err)
	}
}

// A connection callback must be able to advertise without waiting for Connect.
func TestOnConnectCanSendImmediately(t *testing.T) {
	got := make(chan json.RawMessage, 1)
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var a *Node
	a, err = NewNode(Config{Identity: id, OnConnect: func(info Info) {
		if err := a.Send(info.PeerID, json.RawMessage(`{"hello":true}`)); err != nil {
			t.Errorf("callback send: %v", err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, bid, _, _ := newTestNode(t, func(_ string, p json.RawMessage) error { got <- p; return nil })
	trustBoth(t, a, id, b, bid)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := a.Connect(ctx, b.Address(), bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if string(p) != `{"hello":true}` {
			t.Fatalf("advertisement %s", p)
		}
	case <-time.After(time.Second):
		t.Fatal("callback send deadlocked")
	}
}

// Opposite simultaneous dials must converge rather than closing both links.
func TestSimultaneousDialsKeepUsableConnection(t *testing.T) {
	for attempt := 0; attempt < 8; attempt++ {
		t.Run(fmt.Sprint(attempt), func(t *testing.T) {
			gotA := make(chan struct{}, 1)
			gotB := make(chan struct{}, 1)
			a, aid, _, _ := newTestNode(t, func(string, json.RawMessage) error { gotA <- struct{}{}; return nil })
			b, bid, _, _ := newTestNode(t, func(string, json.RawMessage) error { gotB <- struct{}{}; return nil })
			trustBoth(t, a, aid, b, bid)
			ready := make(chan struct{})
			errs := make(chan error, 2)
			go func() { <-ready; _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); errs <- err }()
			go func() { <-ready; _, err := b.Connect(context.Background(), a.Address(), aid.Fingerprint); errs <- err }()
			close(ready)
			for i := 0; i < 2; i++ {
				if err := <-errs; err != nil {
					t.Fatal(err)
				}
			}
			// Wait for both handshakes to settle; check retained lanes on each end.
			deadline := time.Now().Add(time.Second)
			for {
				a.mu.Lock()
				al := a.links[bid.Fingerprint]
				a.mu.Unlock()
				b.mu.Lock()
				bl := b.links[aid.Fingerprint]
				b.mu.Unlock()
				if al != nil && bl != nil && al.initiator == bl.initiator {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("simultaneous links did not converge")
				}
				time.Sleep(time.Millisecond)
			}
			if err := a.Send(bid.Fingerprint, json.RawMessage(`{}`)); err != nil {
				t.Fatal(err)
			}
			if err := b.Send(aid.Fingerprint, json.RawMessage(`{}`)); err != nil {
				t.Fatal(err)
			}
			for _, ch := range []<-chan struct{}{gotA, gotB} {
				select {
				case <-ch:
				case <-time.After(time.Second):
					t.Fatal("retained link did not deliver")
				}
			}
		})
	}
}

func TestStartCancellationClosesAuthenticatedAndPendingConnections(t *testing.T) {
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a, err := NewNode(Config{Identity: id})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	b, bid, bc, bd := newTestNode(t, nil)
	trustBoth(t, a, id, b, bid)
	if _, err := a.Connect(context.Background(), b.Address(), bid.Fingerprint); err != nil {
		t.Fatal(err)
	}
	waitInfo(t, bc)
	pending, err := net.Dial("tcp", a.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Close()
	cancel()
	select {
	case <-bd:
	case <-time.After(time.Second):
		t.Fatal("context cancellation left authenticated link open")
	}
	pending.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := pending.Read(make([]byte, 1)); err == nil {
		t.Fatal("context cancellation left handshake open")
	}
}

func TestConnectCancellationInterruptsSilentHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	a, _, _, _ := newTestNode(t, nil)
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Trust(id.Fingerprint); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	before := time.Now()
	if _, err := a.Connect(ctx, listener.Addr().String(), id.Fingerprint); err == nil {
		t.Fatal("silent handshake succeeded")
	}
	if time.Since(before) > 500*time.Millisecond {
		t.Fatal("caller cancellation did not interrupt handshake")
	}
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(time.Second):
		t.Fatal("fixture did not accept")
	}
}

type oneByteWriter struct{ bytes []byte }

func (w *oneByteWriter) Write(p []byte) (int, error) { w.bytes = append(w.bytes, p[0]); return 1, nil }

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }
