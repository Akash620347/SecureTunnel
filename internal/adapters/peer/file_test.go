package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type testFileSink struct {
	bytes.Buffer
	expected  int64
	finishErr error
	finished  bool
	aborted   bool
	gate      chan struct{}
	once      sync.Once
}

func (s *testFileSink) ExpectedBytes() int64 { return s.expected }
func (s *testFileSink) Write(p []byte) (int, error) {
	if s.gate != nil {
		<-s.gate
	}
	return s.Buffer.Write(p)
}
func (s *testFileSink) Finish() error { s.finished = true; return s.finishErr }
func (s *testFileSink) Abort() error {
	s.aborted = true
	s.once.Do(func() {
		if s.gate != nil {
			close(s.gate)
		}
	})
	return nil
}
func filePair(t *testing.T, sink FileSink) (*Node, *Node, string) {
	t.Helper()
	a, aid, _, _ := newTestNode(t, nil)
	id, _ := NewIdentity()
	b, err := NewNode(Config{Identity: id, OnFile: func(string, json.RawMessage) (FileSink, error) {
		if sink == nil {
			return nil, errors.New("declined")
		}
		return sink, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	trustBoth(t, a, aid, b, id)
	return a, b, id.Fingerprint
}
func fh(size int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"transferId":"t","attachmentId":"a","bytes":%d}`, size))
}
func TestFileBinaryRoundTripAndEmpty(t *testing.T) {
	for _, size := range []int{0, 700000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := &testFileSink{expected: int64(size)}
			a, b, id := filePair(t, s)
			data := bytes.Repeat([]byte{0, 255, 128, 1}, (size+3)/4)[:size]
			var ack int64
			err := a.SendFile(context.Background(), id, b.Address(), fh(size), bytes.NewReader(data), int64(size), func(v int64) {
				if v <= ack {
					t.Error("nonmonotonic ack")
				}
				ack = v
			})
			if err != nil {
				t.Fatal(err)
			}
			if !s.finished || s.aborted || !bytes.Equal(data, s.Bytes()) || ack != int64(size) {
				t.Fatal("unverified or corrupt transfer")
			}
		})
	}
}

type spyReader struct{ reads int }

func (s *spyReader) Read(p []byte) (int, error) { s.reads++; return 0, io.EOF }
func TestFileRefusalSendsNoPayload(t *testing.T) {
	a, b, id := filePair(t, nil)
	r := &spyReader{}
	if a.SendFile(context.Background(), id, b.Address(), fh(1), r, 1, nil) == nil {
		t.Fatal("refusal accepted")
	}
	if r.reads != 0 {
		t.Fatal("source read before acceptance")
	}
}
func TestFileSourceAndVerificationFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   string
		size   int
		finish error
	}{{"short", "a", 2, nil}, {"extra", "abc", 2, nil}, {"hash", "ab", 2, errors.New("bad hash")}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &testFileSink{expected: int64(tc.size), finishErr: tc.finish}
			a, b, id := filePair(t, s)
			if a.SendFile(context.Background(), id, b.Address(), fh(tc.size), bytes.NewBufferString(tc.data), int64(tc.size), nil) == nil {
				t.Fatal("invalid source succeeded")
			}
		})
	}
}
func TestFileWrongPinAndCancellation(t *testing.T) {
	s := &testFileSink{expected: 1}
	a, b, id := filePair(t, s)
	other, _ := NewIdentity()
	a.Trust(other.Fingerprint)
	if a.SendFile(context.Background(), other.Fingerprint, b.Address(), fh(1), bytes.NewReader([]byte{1}), 1, nil) == nil {
		t.Fatal("wrong pin accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if a.SendFile(ctx, id, b.Address(), fh(1), bytes.NewReader([]byte{1}), 1, nil) == nil {
		t.Fatal("cancel succeeded")
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancel delayed")
	}
}

type blockedFileSink struct {
	entered   chan struct{}
	cancelled chan struct{}
	once      sync.Once
}

func (s *blockedFileSink) ExpectedBytes() int64 { return 1 }
func (s *blockedFileSink) Write([]byte) (int, error) {
	close(s.entered)
	<-s.cancelled
	return 0, errors.New("aborted")
}
func (s *blockedFileSink) Finish() error { return errors.New("unexpected finish") }
func (s *blockedFileSink) Abort() error  { s.once.Do(func() { close(s.cancelled) }); return nil }
func TestFileBlockedWriteKeepsControlResponsiveAndDisconnectAborts(t *testing.T) {
	s := &blockedFileSink{entered: make(chan struct{}), cancelled: make(chan struct{})}
	a, b, id := filePair(t, s)
	messages := make(chan struct{}, 1)
	b.config.OnMessage = func(string, json.RawMessage) error { messages <- struct{}{}; return nil }
	if _, err := a.Connect(context.Background(), b.Address(), id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- a.SendFile(context.Background(), id, b.Address(), fh(1), bytes.NewReader([]byte{1}), 1, nil)
	}()
	select {
	case <-s.entered:
	case <-time.After(time.Second * 3):
		t.Fatal("write did not start")
	}
	if err := a.Send(id, json.RawMessage(`{"type":"test"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-messages:
	case <-time.After(time.Second):
		t.Fatal("control blocked by file stream")
	}
	b.Disconnect(a.identity.Fingerprint)
	select {
	case <-s.cancelled:
	case <-time.After(time.Second):
		t.Fatal("disconnect failed to abort blocked sink")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disconnected transfer succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("sender survived disconnect")
	}
}
func TestFileContextCancellationAbortsBlockedReceiver(t *testing.T) {
	s := &blockedFileSink{entered: make(chan struct{}), cancelled: make(chan struct{})}
	a, b, id := filePair(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.SendFile(ctx, id, b.Address(), fh(1), bytes.NewReader([]byte{1}), 1, nil) }()
	select {
	case <-s.entered:
	case <-time.After(time.Second * 3):
		t.Fatal("write did not start")
	}
	cancel()
	select {
	case <-s.cancelled:
	case <-time.After(time.Second):
		t.Fatal("remote cancellation failed to abort sink")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled transfer succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("sender cancellation delayed")
	}
}

func TestFileLocalFileSource(t *testing.T) {
	data := bytes.Repeat([]byte("binary\x00\xff"), 50000)
	path := filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	sink := &testFileSink{expected: int64(len(data))}
	a, b, id := filePair(t, sink)
	if err := a.SendFile(context.Background(), id, b.Address(), fh(len(data)), source, int64(len(data)), nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sink.Bytes(), data) || !sink.finished {
		t.Fatal("local file not verified")
	}
}

type blockedFinishSink struct {
	entered, release, aborted chan struct{}
	once                      sync.Once
}

func (s *blockedFinishSink) ExpectedBytes() int64        { return 0 }
func (s *blockedFinishSink) Write(p []byte) (int, error) { return len(p), nil }
func (s *blockedFinishSink) Finish() error {
	close(s.entered)
	select {
	case <-s.release:
		return nil
	case <-s.aborted:
		return errors.New("verification cancelled")
	}
}
func (s *blockedFinishSink) Abort() error { s.once.Do(func() { close(s.aborted) }); return nil }
func TestFileVerificationHeartbeatsSurviveFrameDeadline(t *testing.T) {
	sink := &blockedFinishSink{entered: make(chan struct{}), release: make(chan struct{}), aborted: make(chan struct{})}
	a, b, id := filePair(t, sink)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- a.SendFile(ctx, id, b.Address(), fh(0), bytes.NewReader(nil), 0, nil) }()
	select {
	case <-sink.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("verification did not start")
	}
	// The sender must process multiple verifying frames and outlive its ordinary
	// per-frame deadline while Finish is still working.
	select {
	case err := <-done:
		t.Fatalf("finished before verified: %v", err)
	case <-time.After(writeTimeout + 250*time.Millisecond):
	}
	close(sink.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("verified completion missing")
	}
}
func TestFileCancellationDuringVerificationAbortsSink(t *testing.T) {
	sink := &blockedFinishSink{entered: make(chan struct{}), release: make(chan struct{}), aborted: make(chan struct{})}
	a, b, id := filePair(t, sink)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- a.SendFile(ctx, id, b.Address(), fh(0), bytes.NewReader(nil), 0, nil) }()
	select {
	case <-sink.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("verification did not start")
	}
	cancel()
	select {
	case <-sink.aborted:
	case <-time.After(time.Second):
		t.Fatal("verification cancellation did not abort sink")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled verification succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled sender blocked")
	}
}
