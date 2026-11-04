package peer

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const fileProtocol = "secure-lan/file/1"
const maxFileChunk = 256 * 1024
const maxFileBytes int64 = 2 * 1024 * 1024 * 1024
const maxFileHeader = 4096

type fileConnection struct {
	id    string
	abort func()
}

// FileSink must allow Abort concurrently with Write so cancellation can unblock it.
type FileSink interface {
	Write([]byte) (int, error)
	ExpectedBytes() int64
	Finish() error
	Abort() error
}

type fileHeader struct {
	TransferID   string `json:"transferId"`
	AttachmentID string `json:"attachmentId"`
	Bytes        int64  `json:"bytes"`
}
type fileResult struct {
	Ready     bool   `json:"ready,omitempty"`
	Complete  bool   `json:"complete,omitempty"`
	Verifying bool   `json:"verifying,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}

func parseFileHeader(raw json.RawMessage) (fileHeader, error) {
	var h fileHeader
	var presence struct {
		Bytes *int64 `json:"bytes"`
	}
	if json.Unmarshal(raw, &presence) != nil || presence.Bytes == nil {
		return h, errors.New("file byte length is required")
	}
	if len(raw) > maxFileHeader || json.Unmarshal(raw, &h) != nil || h.TransferID == "" || h.AttachmentID == "" || h.Bytes < 0 || h.Bytes > maxFileBytes {
		return h, errors.New("invalid file header")
	}
	return h, nil
}
func fileDeadline(c net.Conn) { c.SetDeadline(time.Now().Add(writeTimeout)) }
func readFileJSON(c net.Conn, target any) error {
	fileDeadline(c)
	var b [4]byte
	if _, err := io.ReadFull(c, b[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(b[:])
	if size == 0 || size > maxFileHeader {
		return errors.New("invalid file response length")
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(c, raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
func sendFileJSON(c net.Conn, v any) error {
	fileDeadline(c)
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(c, b)
}
func (n *Node) registerFile(c net.Conn, id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, trusted := n.trusted[id]
	if n.closed || !trusted {
		return false
	}
	n.fileConnections[c] = fileConnection{id: id}
	return true
}
func (n *Node) unregisterFile(c net.Conn) { n.mu.Lock(); delete(n.fileConnections, c); n.mu.Unlock() }
func (n *Node) receiveFile(c *tls.Conn) {
	defer c.Close()
	select {
	case n.fileSlots <- struct{}{}:
		defer func() { <-n.fileSlots }()
	default:
		sendFileJSON(c, fileResult{Code: "file_busy", Message: "file stream limit reached"})
		return
	}
	id := fingerprint(c.ConnectionState().PeerCertificates[0])
	if !n.registerFile(c, id) {
		return
	}
	defer n.unregisterFile(c)
	var raw json.RawMessage
	if err := readFileJSON(c, &raw); err != nil {
		return
	}
	h, err := parseFileHeader(raw)
	if err != nil {
		sendFileJSON(c, fileResult{Code: "file_header", Message: err.Error()})
		return
	}
	var sink FileSink
	if n.config.OnFile == nil {
		err = errors.New("file transfer is not accepted")
	} else {
		sink, err = safeFile(n.config.OnFile, id, raw)
	}
	if err != nil || sink == nil {
		if sink != nil {
			sink.Abort()
		}
		sendFileJSON(c, fileResult{Code: "file_rejected", Message: "file transfer is not accepted"})
		return
	}
	var abortOnce sync.Once
	abort := func() { abortOnce.Do(func() { sink.Abort() }) }
	n.mu.Lock()
	file, active := n.fileConnections[c]
	_, trusted := n.trusted[id]
	if active && trusted && !n.closed {
		file.abort = abort
		n.fileConnections[c] = file
	}
	n.mu.Unlock()
	if !active || !trusted {
		abort()
		return
	}
	finished := false
	defer func() {
		if !finished {
			abort()
		}
	}()
	if sink.ExpectedBytes() != h.Bytes || !n.isTrusted(id) {
		sendFileJSON(c, fileResult{Code: "file_size", Message: "manifest size mismatch"})
		return
	}
	if sendFileJSON(c, fileResult{Ready: true}) != nil {
		return
	}
	// Read framing independently of disk writes: a remote cancellation must
	// abort a sink even while its Write is waiting for storage.
	chunks := make(chan []byte)
	readerDone := make(chan struct{})
	defer close(readerDone)
	go func() {
		defer close(chunks)
		var received int64
		for {
			fileDeadline(c)
			var length [4]byte
			if _, e := io.ReadFull(c, length[:]); e != nil {
				abort()
				return
			}
			size := binary.BigEndian.Uint32(length[:])
			if size > maxFileChunk || int64(size) > h.Bytes-received {
				abort()
				c.Close()
				return
			}
			var data []byte
			if size > 0 {
				data = make([]byte, size)
				if _, e := io.ReadFull(c, data); e != nil {
					abort()
					return
				}
				received += int64(size)
			}
			select {
			case chunks <- data:
			case <-readerDone:
				return
			}
			if size == 0 {
				return
			}
		}
	}()
	var count int64
	for {
		data, ok := <-chunks
		if !ok {
			return
		}
		if data == nil {
			break
		}
		size := len(data)
		written, e := sink.Write(data)
		if e != nil || written != int(size) {
			return
		}
		count += int64(size)
		var ack [8]byte
		binary.BigEndian.PutUint64(ack[:], uint64(count))
		fileDeadline(c)
		if writeAll(c, ack[:]) != nil {
			return
		}
	}
	if count != h.Bytes {
		sendFileJSON(c, fileResult{Code: "file_size", Message: "file length mismatch"})
		return
	}
	if !n.isTrusted(id) {
		return
	}
	// Verification can reread a large file on slow storage. Keep the framed
	// response alive without reporting completion until the sink verifies it.
	verificationDone := make(chan struct{})
	var verificationOnce sync.Once
	stopVerificationWatch := func() { verificationOnce.Do(func() { close(verificationDone) }) }
	defer stopVerificationWatch()
	peerGone := make(chan struct{})
	go func() {
		var extra [1]byte
		_, _ = c.Read(extra[:]) // no further sender payload is valid after zero
		select {
		case <-verificationDone:
			return
		default:
		}
		abort()
		close(peerGone)
	}()
	finishResult := make(chan error, 1)
	go func() { finishResult <- sink.Finish() }()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-peerGone:
			return
		case err = <-finishResult:
			if err != nil {
				sendFileJSON(c, fileResult{Code: "file_integrity", Message: "file verification failed"})
				return
			}
			if !n.isTrusted(id) {
				return
			}
			finished = true
			stopVerificationWatch()
			sendFileJSON(c, fileResult{Complete: true})
			return
		case <-ticker.C:
			if sendFileJSON(c, fileResult{Verifying: true}) != nil {
				return
			}
		}
	}
}
func safeFile(cb func(string, json.RawMessage) (FileSink, error), id string, h json.RawMessage) (sink FileSink, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("file callback failed")
		}
	}()
	return cb(id, h)
}

func (n *Node) SendFile(ctx context.Context, peerID, endpoint string, header json.RawMessage, source io.Reader, total int64, onAck func(int64)) error {
	if ctx == nil || source == nil {
		return errors.New("file context and source are required")
	}
	h, err := parseFileHeader(header)
	if err != nil {
		return err
	}
	if total != h.Bytes {
		return errors.New("file size mismatch")
	}
	if err = validateAddress(endpoint, false); err != nil {
		return err
	}
	fp, err := normalizeFingerprint(peerID)
	if err != nil {
		return err
	}
	n.mu.Lock()
	active := n.started && !n.closed
	nodeCtx := n.ctx
	n.mu.Unlock()
	if !active || !n.isTrusted(fp) {
		return errors.New("peer session is not approved")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopNode := context.AfterFunc(nodeCtx, cancel)
	defer stopNode()
	select {
	case n.fileSlots <- struct{}{}:
		defer func() { <-n.fileSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, handshakeTimeout)
	defer dialCancel()
	raw, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", endpoint)
	if err != nil {
		return err
	}
	defer raw.Close()
	if !n.track(raw) {
		return errors.New("peer session ended")
	}
	defer n.untrack(raw)
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	cfg := n.tlsConfig(fp)
	cfg.NextProtos = []string{fileProtocol}
	c := tls.Client(raw, cfg)
	raw.SetDeadline(time.Now().Add(handshakeTimeout))
	if err = c.HandshakeContext(dialCtx); err != nil {
		return err
	}
	if c.ConnectionState().NegotiatedProtocol != fileProtocol {
		return errors.New("file protocol unavailable")
	}
	if !n.registerFile(raw, fp) {
		return errors.New("peer pin revoked")
	}
	defer n.unregisterFile(raw)
	if err = sendFileJSON(c, header); err != nil {
		return err
	}
	var result fileResult
	if err = readFileJSON(c, &result); err != nil {
		return err
	}
	if !result.Ready {
		return fmt.Errorf("%s: %s", result.Code, result.Message)
	}
	buf := make([]byte, maxFileChunk)
	var count int64
	for count < total {
		if err = ctx.Err(); err != nil {
			return err
		}
		size := int64(len(buf))
		if size > total-count {
			size = total - count
		}
		if _, err = io.ReadFull(source, buf[:size]); err != nil {
			return err
		}
		var length [4]byte
		binary.BigEndian.PutUint32(length[:], uint32(size))
		fileDeadline(c)
		if err = writeAll(c, length[:]); err != nil {
			return err
		}
		if err = writeAll(c, buf[:size]); err != nil {
			return err
		}
		var ack [8]byte
		fileDeadline(c)
		if _, err = io.ReadFull(c, ack[:]); err != nil {
			return err
		}
		count += size
		if binary.BigEndian.Uint64(ack[:]) != uint64(count) {
			return errors.New("invalid file acknowledgement")
		}
		if onAck != nil {
			onAck(count)
		}
	}
	var extra [1]byte
	nr, e := source.Read(extra[:])
	if nr != 0 || e != io.EOF {
		return errors.New("file source changed or has extra bytes")
	}
	fileDeadline(c)
	if err = writeAll(c, []byte{0, 0, 0, 0}); err != nil {
		return err
	}
	for {
		result = fileResult{}
		if err = readFileJSON(c, &result); err != nil {
			return err
		}
		if result.Complete {
			return ctx.Err()
		}
		if result.Verifying && result.Code == "" {
			continue
		}
		return fmt.Errorf("%s: %s", result.Code, result.Message)
	}
}
