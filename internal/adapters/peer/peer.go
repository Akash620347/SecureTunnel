// Package peer provides session-only, mutually pinned TLS links. Fingerprints
// must be compared through a trusted channel and approved by both owners before
// connecting; the transport never discovers or automatically trusts a key.
package peer

import (
	"bytes"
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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxFrameSize     = 2 * 1024 * 1024
	maxPeers         = 64
	handshakeTimeout = 5 * time.Second
	writeTimeout     = 10 * time.Second
	serverReady      = `{"type":"ready","protocolVersion":"secure-lan/1"}`
)

// Identity is an ephemeral Ed25519 certificate. Its fingerprint is SHA-256 over
// DER SubjectPublicKeyInfo, represented by all 64 lowercase hex characters.
type Identity struct {
	Fingerprint string
	certificate tls.Certificate
}

func NewIdentity() (*Identity, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, err
	}
	serial.Add(serial, big.NewInt(1))
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Secure ephemeral session"},
		NotBefore:    now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Identity{Fingerprint: fingerprint(leaf), certificate: tls.Certificate{
		Certificate: [][]byte{der}, PrivateKey: privateKey, Leaf: leaf,
	}}, nil
}

type Info struct{ PeerID, Endpoint, Fingerprint string }

type Config struct {
	Identity      *Identity
	ListenAddress string
	OnMessage     func(peerID string, payload json.RawMessage) error
	OnConnect     func(Info)
	OnDisconnect  func(peerID string)
	OnFile        func(peerID string, header json.RawMessage) (FileSink, error)
}

type Node struct {
	callbackMu       sync.Mutex
	mu               sync.Mutex
	config           Config
	identity         *Identity
	listenAddress    string
	listener         net.Listener
	ctx              context.Context
	cancel           context.CancelFunc
	started          bool
	closed           bool
	trusted          map[string]struct{}
	links            map[string]*link
	pending          map[net.Conn]struct{}
	handshakes       chan struct{}
	admissionRefunds chan struct{}
	fileSlots        chan struct{}
	fileConnections  map[net.Conn]fileConnection
	// Accessed by the single listener goroutine only: burst 16, refill 2/s.
	tokens     float64
	lastRefill time.Time
}

type link struct {
	conn      *tls.Conn
	info      Info
	initiator string
	writeMu   sync.Mutex
}

func NewNode(config Config) (*Node, error) {
	if config.Identity == nil || len(config.Identity.certificate.Certificate) != 1 {
		return nil, errors.New("peer identity is required")
	}
	leaf, err := x509.ParseCertificate(config.Identity.certificate.Certificate[0])
	if err != nil {
		return nil, errors.New("invalid local identity")
	}
	if fingerprint(leaf) != config.Identity.Fingerprint {
		return nil, errors.New("local identity fingerprint mismatch")
	}
	if err := validateCertificate(leaf); err != nil {
		return nil, fmt.Errorf("invalid local identity: %w", err)
	}
	address := config.ListenAddress
	if address == "" {
		address = "127.0.0.1:0"
	}
	if err := validateAddress(address, true); err != nil {
		return nil, err
	}
	// Preserve the generated identity independently of the public Fingerprint field.
	identity := *config.Identity
	return &Node{
		config: config, identity: &identity, listenAddress: address,
		trusted: make(map[string]struct{}), links: make(map[string]*link),
		pending: make(map[net.Conn]struct{}), handshakes: make(chan struct{}, 8), admissionRefunds: make(chan struct{}, 16),
		tokens: 16, lastRefill: time.Now(), fileSlots: make(chan struct{}, 2), fileConnections: make(map[net.Conn]fileConnection),
	}, nil
}

// Start starts the listener and returns once it is bound. Cancellation closes
// the listener, all handshakes and authenticated links. Nodes cannot restart.
func (n *Node) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return errors.New("peer session ended")
	}
	if n.started {
		return errors.New("peer node already started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", n.listenAddress)
	if err != nil {
		return err
	}
	n.listener = listener
	n.ctx, n.cancel = context.WithCancel(ctx)
	n.started = true
	go n.acceptLoop(listener)
	go func() { <-n.ctx.Done(); n.Close() }()
	return nil
}

func (n *Node) Address() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener == nil {
		return ""
	}
	return n.listener.Addr().String()
}

func normalizeFingerprint(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, ":", "")
	value = strings.ReplaceAll(value, "-", "")
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return "", errors.New("fingerprint must be a complete SHA-256 SPKI fingerprint")
	}
	return value, nil
}

// Trust records an owner-approved pin for this session. It never dials or
// accepts application content by itself.
func (n *Node) Trust(value string) error {
	fp, err := normalizeFingerprint(value)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return errors.New("peer session ended")
	}
	if fp == n.identity.Fingerprint {
		return errors.New("cannot trust this node as a peer")
	}
	if _, exists := n.trusted[fp]; !exists && len(n.trusted) >= maxPeers {
		return errors.New("peer trust limit reached")
	}
	n.trusted[fp] = struct{}{}
	return nil
}

func (n *Node) isTrusted(fp string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, ok := n.trusted[fp]
	return ok && !n.closed
}

func (n *Node) Connect(ctx context.Context, endpoint, value string) (Info, error) {
	if ctx == nil {
		return Info{}, errors.New("context is required")
	}
	fp, err := normalizeFingerprint(value)
	if err != nil {
		return Info{}, err
	}
	if err := validateAddress(endpoint, false); err != nil {
		return Info{}, err
	}
	n.mu.Lock()
	if !n.started || n.closed {
		n.mu.Unlock()
		return Info{}, errors.New("peer node is not active")
	}
	if _, ok := n.trusted[fp]; !ok {
		n.mu.Unlock()
		return Info{}, errors.New("peer fingerprint has not been approved by the owner")
	}
	if existing := n.links[fp]; existing != nil {
		info := existing.info
		n.mu.Unlock()
		return info, nil
	}
	nodeCtx := n.ctx
	n.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	stop := context.AfterFunc(nodeCtx, cancel)
	defer stop()
	select {
	case n.handshakes <- struct{}{}:
	case <-ctx.Done():
		return Info{}, ctx.Err()
	}
	defer func() { <-n.handshakes }()
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return Info{}, err
	}
	if !n.track(raw) {
		raw.Close()
		return Info{}, errors.New("peer session ended")
	}
	defer n.untrack(raw)
	deadline, _ := ctx.Deadline()
	raw.SetDeadline(deadline)
	conn := tls.Client(raw, n.tlsConfig(fp))
	stopConnection := context.AfterFunc(ctx, func() { raw.Close() })
	defer stopConnection()
	if err := conn.HandshakeContext(ctx); err != nil {
		conn.Close()
		return Info{}, errors.New("peer TLS identity verification failed")
	}
	// In TLS 1.3 a client's handshake can finish before the server has verified
	// the client's certificate. This authenticated marker proves the other
	// owner approved our pin; no payload is sent before it arrives.
	var readyHeader [4]byte
	if _, err := io.ReadFull(conn, readyHeader[:]); err != nil || binary.BigEndian.Uint32(readyHeader[:]) != uint32(len(serverReady)) {
		conn.Close()
		return Info{}, errors.New("peer did not approve this identity")
	}
	ready := make([]byte, len(serverReady))
	if _, err := io.ReadFull(conn, ready); err != nil || string(ready) != serverReady {
		conn.Close()
		return Info{}, errors.New("peer did not approve this identity")
	}
	if err := ctx.Err(); err != nil {
		conn.Close()
		return Info{}, err
	}
	if !stopConnection() {
		conn.Close()
		return Info{}, ctx.Err()
	}
	conn.SetDeadline(time.Time{})
	info := Info{PeerID: fp, Fingerprint: fp, Endpoint: endpoint}
	ln := &link{conn: conn, info: info, initiator: n.identity.Fingerprint}
	accepted, err := n.install(ln)
	if err != nil {
		conn.Close()
		return Info{}, err
	}
	if accepted {
		n.activate(ln)
	} else {
		conn.Close()
	}
	return info, nil
}

func (n *Node) tlsConfig(expected string) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{n.identity.certificate},
		MinVersion:   tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAnyClientCert,
		NextProtos: []string{"secure-lan/1", fileProtocol},
		// Session identities are self-signed and have no DNS identity. This
		// connection-local setting replaces PKI/DNS validation with the complete
		// certificate, Ed25519 and approved-SPKI checks below, on every handshake.
		InsecureSkipVerify:     true,
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.Version != tls.VersionTLS13 || len(state.PeerCertificates) != 1 {
				return errors.New("one TLS 1.3 session certificate is required")
			}
			cert := state.PeerCertificates[0]
			if err := validateCertificate(cert); err != nil {
				return err
			}
			fp := fingerprint(cert)
			if expected != "" && fp != expected {
				return errors.New("peer identity differs from approved fingerprint")
			}
			if !n.isTrusted(fp) {
				return errors.New("peer identity has not been approved by the owner")
			}
			return nil
		},
	}
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

func validateCertificate(cert *x509.Certificate) error {
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return errors.New("peer certificate is outside its validity period")
	}
	if _, ok := cert.PublicKey.(ed25519.PublicKey); !ok || cert.SignatureAlgorithm != x509.PureEd25519 {
		return errors.New("peer must use an Ed25519 session identity")
	}
	if cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 || len(cert.UnhandledCriticalExtensions) != 0 {
		return errors.New("invalid session certificate constraints")
	}
	client, server := false, false
	for _, usage := range cert.ExtKeyUsage {
		client = client || usage == x509.ExtKeyUsageClientAuth
		server = server || usage == x509.ExtKeyUsageServerAuth
	}
	if !client || !server {
		return errors.New("session certificate must support mutual authentication")
	}
	if !bytes.Equal(cert.RawSubject, cert.RawIssuer) {
		return errors.New("session certificate must be self-issued")
	}
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		return errors.New("invalid session certificate self-signature")
	}
	return nil
}

func validateAddress(address string, listener bool) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("endpoint must be an explicit private IP address and port")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 || (!listener && port == 0) {
		return errors.New("invalid endpoint port")
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() || !(ip.IsLoopback() || ip.IsPrivate()) {
		return errors.New("endpoint must use loopback or an explicitly selected private LAN IP")
	}
	return nil
}

func (n *Node) track(conn net.Conn) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return false
	}
	n.pending[conn] = struct{}{}
	return true
}

func (n *Node) untrack(conn net.Conn) { n.mu.Lock(); delete(n.pending, conn); n.mu.Unlock() }

func (n *Node) acceptLoop(listener net.Listener) {
	for {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		now := time.Now()
		// Only untrusted handshakes consume the admission budget permanently.
	refunds:
		for {
			select {
			case <-n.admissionRefunds:
				n.tokens++
			default:
				break refunds
			}
		}
		n.tokens += now.Sub(n.lastRefill).Seconds() * 2
		if n.tokens > 16 {
			n.tokens = 16
		}
		n.lastRefill = now
		if n.tokens < 1 {
			raw.Close()
			continue
		}
		n.tokens--
		select {
		case n.handshakes <- struct{}{}:
		default:
			raw.Close()
			continue
		}
		if !n.track(raw) {
			<-n.handshakes
			raw.Close()
			continue
		}
		go n.acceptOne(raw)
	}
}

func (n *Node) acceptOne(raw net.Conn) {
	defer n.untrack(raw)
	var ln *link
	func() {
		defer func() { <-n.handshakes }()
		raw.SetDeadline(time.Now().Add(handshakeTimeout))
		conn := tls.Server(raw, n.tlsConfig(""))
		if err := conn.HandshakeContext(n.ctx); err != nil {
			conn.Close()
			return
		}
		select {
		case n.admissionRefunds <- struct{}{}:
		default:
		}
		if conn.ConnectionState().NegotiatedProtocol == fileProtocol {
			n.receiveFile(conn)
			return
		}
		if err := writeFrame(conn, json.RawMessage(serverReady)); err != nil {
			conn.Close()
			return
		}
		conn.SetDeadline(time.Time{})
		fp := fingerprint(conn.ConnectionState().PeerCertificates[0])
		candidate := &link{conn: conn, info: Info{PeerID: fp, Fingerprint: fp, Endpoint: raw.RemoteAddr().String()}, initiator: fp}
		accepted, err := n.install(candidate)
		if err != nil || !accepted {
			conn.Close()
			return
		}
		ln = candidate
	}()
	if ln != nil {
		n.activate(ln)
	}
}

// Simultaneous dials converge on the link initiated by the lexicographically
// lower fingerprint. Repeated links in the same direction keep the first.
// Replacement never emits a false disconnect for the retained peer identity.
func (n *Node) install(ln *link) (bool, error) {
	n.mu.Lock()
	_, trusted := n.trusted[ln.info.PeerID]
	if n.closed || !trusted {
		n.mu.Unlock()
		return false, errors.New("peer session ended")
	}
	old := n.links[ln.info.PeerID]
	if old != nil && old.initiator <= ln.initiator {
		n.mu.Unlock()
		return false, nil
	}
	if old == nil && len(n.links) >= maxPeers {
		n.mu.Unlock()
		return false, errors.New("peer connection limit reached")
	}
	n.links[ln.info.PeerID] = ln
	n.mu.Unlock()
	if old != nil {
		old.conn.Close()
	}
	return true, nil
}

func (n *Node) activate(ln *link) {
	n.callbackMu.Lock()
	defer n.callbackMu.Unlock()
	n.mu.Lock()
	_, trusted := n.trusted[ln.info.PeerID]
	active := n.links[ln.info.PeerID] == ln && trusted && !n.closed
	n.mu.Unlock()
	if !active {
		ln.conn.Close()
		return
	}
	// The link is visible before the callback, so advertisement can use Send.
	// Read only after OnConnect so the application can register the peer first.
	if n.config.OnConnect != nil {
		if err := safeConnect(n.config.OnConnect, ln.info); err != nil {
			n.remove(ln)
			return
		}
	}
	go n.readLoop(ln)
}

// Disconnect revokes the pin before closing the authenticated socket. An
// already-running TLS handshake must pass the pin check again at installation.
func (n *Node) Disconnect(peerID string) {
	n.callbackMu.Lock()
	defer n.callbackMu.Unlock()
	n.mu.Lock()
	delete(n.trusted, peerID)
	ln := n.links[peerID]
	delete(n.links, peerID)
	for conn, file := range n.fileConnections {
		if file.id == peerID {
			conn.Close()
			if file.abort != nil {
				go file.abort()
			}
		}
	}
	// Unidentified handshakes must not survive revocation and reapproval.
	for conn := range n.pending {
		conn.Close()
	}
	n.mu.Unlock()
	if ln != nil {
		ln.conn.Close()
	}
}

func safeConnect(callback func(Info), info Info) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("peer connect callback failed")
		}
	}()
	callback(info)
	return nil
}

func (n *Node) Send(peerID string, payload json.RawMessage) error {
	if err := validatePayload(payload); err != nil {
		return err
	}
	n.mu.Lock()
	ln := n.links[peerID]
	closed := n.closed
	n.mu.Unlock()
	if closed || ln == nil {
		return errors.New("peer is not connected")
	}
	ln.writeMu.Lock()
	ln.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	err := writeFrame(ln.conn, payload)
	ln.conn.SetWriteDeadline(time.Time{})
	ln.writeMu.Unlock()
	if err != nil {
		n.remove(ln)
		return errors.New("peer send failed")
	}
	return nil
}

func validatePayload(payload []byte) error {
	if len(payload) == 0 || len(payload) > maxFrameSize {
		return errors.New("peer frame length must be 1 through 2 MiB")
	}
	if !utf8.Valid(payload) || !json.Valid(payload) {
		return errors.New("peer frame must contain valid UTF-8 JSON")
	}
	return nil
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func writeFrame(writer io.Writer, payload json.RawMessage) error {
	if err := validatePayload(payload); err != nil {
		return err
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if err := writeAll(writer, header[:]); err != nil {
		return err
	}
	return writeAll(writer, payload)
}

func (n *Node) readLoop(ln *link) {
	defer n.remove(ln)
	var header [4]byte
	for {
		if _, err := io.ReadFull(ln.conn, header[:]); err != nil {
			return
		}
		size := binary.BigEndian.Uint32(header[:])
		if size == 0 || size > maxFrameSize {
			return
		}
		payload := make(json.RawMessage, int(size))
		if _, err := io.ReadFull(ln.conn, payload); err != nil {
			return
		}
		if err := validatePayload(payload); err != nil {
			return
		}
		if n.config.OnMessage != nil {
			if err := safeMessage(n.config.OnMessage, ln.info.PeerID, payload); err != nil {
				return
			}
		}
	}
}

func safeMessage(callback func(string, json.RawMessage) error, id string, payload json.RawMessage) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("peer message callback failed")
		}
	}()
	return callback(id, payload)
}

func (n *Node) remove(ln *link) {
	ln.conn.Close()
	n.mu.Lock()
	current := n.links[ln.info.PeerID] == ln
	if current {
		delete(n.links, ln.info.PeerID)
		for conn, file := range n.fileConnections {
			if file.id == ln.info.PeerID {
				conn.Close()
				if file.abort != nil {
					go file.abort()
				}
			}
		}
	}
	n.mu.Unlock()
	if current {
		n.disconnected(ln.info.PeerID)
	}
}

func (n *Node) disconnected(id string) {
	if n.config.OnDisconnect == nil {
		return
	}
	defer func() { recover() }()
	n.config.OnDisconnect(id)
}

func (n *Node) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	if n.cancel != nil {
		n.cancel()
	}
	listener := n.listener
	for _, file := range n.fileConnections {
		if file.abort != nil {
			go file.abort()
		}
	}
	pending := make([]net.Conn, 0, len(n.pending))
	for conn := range n.pending {
		pending = append(pending, conn)
	}
	links := make([]*link, 0, len(n.links))
	for _, ln := range n.links {
		links = append(links, ln)
	}
	n.links = make(map[string]*link)
	n.trusted = make(map[string]struct{})
	n.mu.Unlock()
	if listener != nil {
		listener.Close()
	}
	for _, conn := range pending {
		conn.Close()
	}
	for _, ln := range links {
		ln.conn.Close()
		n.disconnected(ln.info.PeerID)
	}
	return nil
}
