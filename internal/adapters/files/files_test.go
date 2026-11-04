package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"securetunnel/internal/domain"
	"sync"
	"testing"
	"time"
)

func manifest(name string, b []byte) Item {
	h := sha256.Sum256(b)
	return Item{Basename: name, Bytes: int64(len(b)), SHA256: hex.EncodeToString(h[:])}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var d *domain.Error
	if !errors.As(e, &d) || d.Code != want {
		t.Fatalf("want %s, got %v", want, e)
	}
}
func TestStoreFrozenAndTamper(t *testing.T) {
	p := filepath.Join(t.TempDir(), "original.txt")
	os.WriteFile(p, []byte("original"), 0600)
	s, e := NewStore()
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	item, e := s.Stage(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(p, []byte("changed"), 0600)
	f, got, e := s.Open(item.AttachmentID)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "original" || got != item {
		t.Fatal("snapshot changed")
	}
	os.Chmod(filepath.Join(s.dir, item.AttachmentID), 0600)
	os.WriteFile(filepath.Join(s.dir, item.AttachmentID), []byte("tampered"), 0600)
	_, _, e = s.Open(item.AttachmentID)
	code(t, e, "CONTENT_CHANGED")
	_, _, e = s.Open(p)
	code(t, e, "ATTACHMENT_NOT_FOUND")
}
func TestStoreCancelClosedAndSymlink(t *testing.T) {
	p := filepath.Join(t.TempDir(), "source")
	os.WriteFile(p, []byte("a"), 0600)
	s, _ := NewStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, e := s.Stage(ctx, p)
	code(t, e, "TRANSFER_CANCELLED")
	link := p + "link"
	if os.Symlink(p, link) == nil {
		_, e = s.Stage(context.Background(), link)
		code(t, e, "UNSAFE_SOURCE")
	}
	s.Close()
	_, e = s.Stage(context.Background(), p)
	code(t, e, "SESSION_ENDED")
	if _, e = os.Stat(s.dir); !os.IsNotExist(e) {
		t.Fatal("stage directory survived close")
	}
}
func TestReceiverVerifiedConflictAndCleanup(t *testing.T) {
	for _, mode := range []string{"ok", "hash", "short", "long", "conflict", "abort"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			item := manifest("out.txt", []byte("abc"))
			r, e := NewReceiver(dir, item)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "hash":
				r.Write([]byte("abd"))
			case "short":
				r.Write([]byte("ab"))
			case "long":
				_, e = r.Write([]byte("abcd"))
				code(t, e, "INTEGRITY_FAILED")
			case "conflict":
				r.Write([]byte("abc"))
				os.WriteFile(filepath.Join(dir, "out.txt"), []byte("keep"), 0600)
			case "abort":
				r.Abort()
			default:
				r.Write([]byte("abc"))
			}
			if mode != "long" && mode != "abort" {
				e = r.Finish()
				switch mode {
				case "ok":
					if e != nil {
						t.Fatal(e)
					}
				case "conflict":
					code(t, e, "DESTINATION_CONFLICT")
				default:
					code(t, e, "INTEGRITY_FAILED")
				}
			}
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if entry.Name() != "out.txt" {
					t.Fatalf("partial survived: %s", entry.Name())
				}
			}
			if mode == "ok" {
				b, _ := os.ReadFile(r.Path())
				if string(b) != "abc" {
					t.Fatal("bad output")
				}
			}
		})
	}
}
func TestUnsafeNames(t *testing.T) {
	for _, name := range []string{"../x", "/x", `C:\x`, `a\b`, "a/b", "x:y", "CON", "nul.txt", "COM1.log", "LPT9", "a.", "a ", ".", "..", "", "x\x00y"} {
		t.Run(name, func(t *testing.T) {
			_, e := NewReceiver(t.TempDir(), manifest(name, nil))
			code(t, e, "UNSAFE_FILENAME")
		})
	}
}
func TestCopyVerified(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.WriteFile(src, []byte("abc"), 0600)
	dest := filepath.Join(dir, "renamed")
	item := manifest("src", []byte("abc"))
	if e := CopyVerified(context.Background(), src, dest, item); e != nil {
		t.Fatal(e)
	}
	code(t, CopyVerified(context.Background(), src, dest, item), "DESTINATION_CONFLICT")
	os.WriteFile(src, []byte("bad"), 0600)
	code(t, CopyVerified(context.Background(), src, dest+"2", item), "INTEGRITY_FAILED")
}

type actionContext struct {
	context.Context
	calls  int
	action func()
}

func (c *actionContext) Err() error {
	c.calls++
	if c.calls == 3 {
		c.action()
	}
	return nil
}
func TestStageRejectsSourceChangedDuringCopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "source")
	os.WriteFile(p, make([]byte, chunkSize*2), 0600)
	s, _ := NewStore()
	defer s.Close()
	ctx := &actionContext{Context: context.Background(), action: func() {
		os.WriteFile(p, []byte("changed"), 0600)
		os.Chtimes(p, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	}}
	_, e := s.Stage(ctx, p)
	code(t, e, "CONTENT_CHANGED")
	entries, _ := os.ReadDir(s.dir)
	if len(entries) != 0 {
		t.Fatal("failed stage survived")
	}
}
func TestCloseDuringStageCannotPublish(t *testing.T) {
	p := filepath.Join(t.TempDir(), "source")
	os.WriteFile(p, make([]byte, chunkSize*2), 0600)
	s, _ := NewStore()
	ctx := &actionContext{Context: context.Background(), action: func() { s.Close() }}
	_, e := s.Stage(ctx, p)
	if e == nil {
		t.Fatal("published stage after close")
	}
	if _, e = os.Stat(s.dir); !os.IsNotExist(e) {
		t.Fatal("closed staging survived")
	}
}
func TestReceiverRejectsSymlinkDestination(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	os.WriteFile(outside, []byte("keep"), 0600)
	if e := os.Symlink(outside, filepath.Join(dir, "out")); e != nil {
		t.Skip("symlink permission unavailable")
	}
	_, e := NewReceiver(dir, manifest("out", []byte("bad")))
	code(t, e, "DESTINATION_CONFLICT")
	b, _ := os.ReadFile(outside)
	if string(b) != "keep" {
		t.Fatal("symlink escape")
	}
}
func TestReceiverRechecksPartialBeforeCommit(t *testing.T) {
	dir := t.TempDir()
	r, e := NewReceiver(dir, manifest("out", []byte("abc")))
	if e != nil {
		t.Fatal(e)
	}
	r.Write([]byte("abc"))
	if _, e = r.file.WriteAt([]byte("bad"), 0); e != nil {
		t.Fatal(e)
	}
	code(t, r.Finish(), "INTEGRITY_FAILED")
	if _, e = os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(e) {
		t.Fatal("corrupt output finalized")
	}
}
func TestSizeBoundsAndEmpty(t *testing.T) {
	dir := t.TempDir()
	item := manifest("empty", nil)
	r, e := NewReceiver(dir, item)
	if e != nil {
		t.Fatal(e)
	}
	if e = r.Finish(); e != nil {
		t.Fatal(e)
	}
	item.Bytes = MaxFileBytes + 1
	_, e = NewReceiver(dir, item)
	code(t, e, "SIZE_LIMIT")
	p := filepath.Join(dir, "huge")
	f, e := os.Create(p)
	if e != nil {
		t.Fatal(e)
	}
	e = f.Truncate(MaxFileBytes + 1)
	f.Close()
	if e != nil {
		t.Skip("sparse file not supported")
	}
	s, _ := NewStore()
	defer s.Close()
	_, e = s.Stage(context.Background(), p)
	code(t, e, "SIZE_LIMIT")
}
func TestPortableFilenameRules(t *testing.T) {
	for _, name := range []string{"COM¹.txt", "LPT²", "COM³", "bad\xffname"} {
		_, e := NewReceiver(t.TempDir(), manifest(name, nil))
		code(t, e, "UNSAFE_FILENAME")
	}
	r, e := NewReceiver(t.TempDir(), manifest("report 2026.txt", nil))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Abort()
}
func TestRemoveAndCloseDeleteSnapshotsOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "original")
	os.WriteFile(p, []byte("keep"), 0600)
	s, _ := NewStore()
	item, e := s.Stage(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Remove(item.AttachmentID); e != nil {
		t.Fatal(e)
	}
	_, _, e = s.Open(item.AttachmentID)
	code(t, e, "ATTACHMENT_NOT_FOUND")
	if _, e = s.Stage(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "keep" {
		t.Fatal("original changed")
	}
}

type verificationContext struct {
	context.Context
	entered chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (c *verificationContext) Err() error {
	c.once.Do(func() { close(c.entered); <-c.resume })
	return c.Context.Err()
}
func TestVerificationDoesNotBlockRemovalOrClose(t *testing.T) {
	for _, operation := range []string{"remove", "close"} {
		t.Run(operation, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "original")
			os.WriteFile(p, []byte("data"), 0600)
			s, _ := NewStore()
			defer s.Close()
			item, e := s.Stage(context.Background(), p)
			if e != nil {
				t.Fatal(e)
			}
			ctx := &verificationContext{Context: context.Background(), entered: make(chan struct{}), resume: make(chan struct{})}
			finished := make(chan error, 1)
			go func() {
				f, _, e := s.OpenContext(ctx, item.AttachmentID)
				if f != nil {
					f.Close()
				}
				finished <- e
			}()
			<-ctx.entered
			removed := make(chan error, 1)
			go func() {
				if operation == "remove" {
					removed <- s.Remove(item.AttachmentID)
				} else {
					removed <- s.Close()
				}
			}()
			select {
			case e := <-removed:
				if e != nil {
					t.Error(e)
				}
			case <-time.After(time.Second):
				close(ctx.resume)
				t.Fatal("owner lifecycle operation blocked behind verification")
			}
			close(ctx.resume)
			select {
			case e := <-finished:
				if e == nil {
					t.Fatal("deleted snapshot delivered")
				}
			case <-time.After(time.Second):
				t.Fatal("verification survived removal")
			}
		})
	}
}
func TestOpenContextCancellation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "original")
	os.WriteFile(p, []byte("data"), 0600)
	s, _ := NewStore()
	defer s.Close()
	item, e := s.Stage(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f, _, e := s.OpenContext(ctx, item.AttachmentID)
	if f != nil {
		f.Close()
		t.Fatal("cancelled verification delivered handle")
	}
	code(t, e, "TRANSFER_CANCELLED")
}
func TestCancelActiveVerification(t *testing.T) {
	p := filepath.Join(t.TempDir(), "original")
	os.WriteFile(p, []byte("data"), 0600)
	s, _ := NewStore()
	defer s.Close()
	item, e := s.Stage(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	base, cancel := context.WithCancel(context.Background())
	ctx := &verificationContext{Context: base, entered: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan error, 1)
	go func() {
		f, _, e := s.OpenContext(ctx, item.AttachmentID)
		if f != nil {
			f.Close()
		}
		finished <- e
	}()
	<-ctx.entered
	cancel()
	close(ctx.resume)
	select {
	case e := <-finished:
		code(t, e, "TRANSFER_CANCELLED")
	case <-time.After(time.Second):
		t.Fatal("cancel did not interrupt verification")
	}
	// Cancellation must retain the staged attachment for an explicit later use.
	f, _, e := s.Open(item.AttachmentID)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
func TestAbortDuringFinishVerification(t *testing.T) {
	dir := t.TempDir()
	r, e := NewReceiver(dir, manifest("out", []byte("abc")))
	if e != nil {
		t.Fatal(e)
	}
	r.Write([]byte("abc"))
	ctx := &verificationContext{Context: context.Background(), entered: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan error, 1)
	go func() { finished <- r.FinishContext(ctx) }()
	<-ctx.entered
	aborted := make(chan error, 1)
	go func() { aborted <- r.Abort() }()
	select {
	case e := <-aborted:
		if e != nil {
			t.Error(e)
		}
	case <-time.After(time.Second):
		close(ctx.resume)
		t.Fatal("Abort blocked behind hash")
	}
	close(ctx.resume)
	select {
	case e := <-finished:
		code(t, e, "TRANSFER_CANCELLED")
	case <-time.After(time.Second):
		t.Fatal("finish survived abort")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("aborted finish left output")
	}
}
func TestFinishContextCancellationRemovesPartial(t *testing.T) {
	dir := t.TempDir()
	r, e := NewReceiver(dir, manifest("out", []byte("abc")))
	if e != nil {
		t.Fatal(e)
	}
	r.Write([]byte("abc"))
	base, cancel := context.WithCancel(context.Background())
	ctx := &verificationContext{Context: base, entered: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan error, 1)
	go func() { finished <- r.FinishContext(ctx) }()
	<-ctx.entered
	cancel()
	close(ctx.resume)
	select {
	case e := <-finished:
		code(t, e, "TRANSFER_CANCELLED")
	case <-time.After(time.Second):
		t.Fatal("finish ignored cancellation")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("cancelled finish left output")
	}
}
