// Package files owns ephemeral staging snapshots and verified, exclusive outputs.
// Close removes all staging; Abort removes partial receives. Completed outputs
// belong to the owner and are never deleted by this package. Crashes can leave
// private staging/partial files; there is no resume or persistent transfer index.
package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"securetunnel/internal/domain"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const MaxFileBytes int64 = 2 << 30
const chunkSize = 256 << 10

type Item struct {
	AttachmentID string `json:"attachmentId"`
	Basename     string `json:"basename"`
	SHA256       string `json:"sha256"`
	Bytes        int64  `json:"bytes"`
}

func failure(code, msg string) error { return &domain.Error{Code: code, Message: msg} }
func randomID() string {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return failure("TRANSFER_CANCELLED", "File operation cancelled")
	}
	return nil
}
func safeName(name string) bool {
	if !utf8.ValidString(name) || name == "" || name == "." || name == ".." || strings.TrimRight(name, " .") != name || strings.ContainsAny(name, "/\\:<>\"|?*") {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return false
		}
	}
	stem := strings.ToUpper(strings.Split(name, ".")[0])
	stem = strings.NewReplacer("¹", "1", "²", "2", "³", "3").Replace(stem)
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || stem == "CLOCK$" || stem == "CONIN$" || stem == "CONOUT$" {
		return false
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9' {
		return false
	}
	return true
}
func openSource(path string) (*os.File, os.FileInfo, error) {
	before, e := os.Lstat(path)
	if e != nil {
		return nil, nil, failure("FILE_IO", "Cannot inspect selected file")
	}
	if !before.Mode().IsRegular() {
		return nil, nil, failure("UNSAFE_SOURCE", "Select an ordinary file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, failure("FILE_IO", "Cannot read selected file")
	}
	now, e := f.Stat()
	if e != nil || !now.Mode().IsRegular() || !os.SameFile(before, now) {
		f.Close()
		return nil, nil, failure("CONTENT_CHANGED", "Selected file changed")
	}
	return f, now, nil
}
func unchanged(path string, f *os.File, before os.FileInfo) bool {
	after, e := f.Stat()
	if e != nil {
		return false
	}
	named, e := os.Lstat(path)
	return e == nil && named.Mode().IsRegular() && os.SameFile(before, named) && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime() == after.ModTime() && before.Size() == named.Size() && before.ModTime() == named.ModTime()
}
func stream(ctx context.Context, w io.Writer, r io.Reader) (int64, error) {
	buf := make([]byte, chunkSize)
	var total int64
	for {
		if e := cancelled(ctx); e != nil {
			return total, e
		}
		n, e := r.Read(buf)
		if n > 0 {
			m, we := w.Write(buf[:n])
			total += int64(m)
			if we != nil {
				return total, we
			}
			if m != n {
				return total, io.ErrShortWrite
			}
		}
		if e == io.EOF {
			return total, nil
		}
		if e != nil {
			return total, e
		}
	}
}

type Store struct {
	mu        sync.Mutex
	dir       string
	closed    bool
	items     map[string]Item
	verifying map[*os.File]string
}

func NewStore() (*Store, error) {
	dir, e := os.MkdirTemp("", "secure-staging-")
	if e != nil {
		return nil, failure("FILE_IO", "Cannot create private staging")
	}
	return &Store{dir: dir, items: make(map[string]Item)}, nil
}
func (s *Store) Stage(ctx context.Context, path string) (Item, error) {
	var zero Item
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return zero, failure("SESSION_ENDED", "Session ended")
	}
	if e := cancelled(ctx); e != nil {
		return zero, e
	}
	source, before, e := openSource(path)
	if e != nil {
		return zero, e
	}
	defer source.Close()
	if before.Size() > MaxFileBytes {
		return zero, failure("SIZE_LIMIT", "File exceeds 2 GiB")
	}
	if !safeName(filepath.Base(path)) {
		return zero, failure("UNSAFE_FILENAME", "Unsupported file name")
	}
	id := randomID()
	dest := filepath.Join(s.dir, id)
	f, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		s.mu.Lock()
		closed = s.closed
		s.mu.Unlock()
		if closed {
			return zero, failure("SESSION_ENDED", "Session ended")
		}
		return zero, failure("FILE_IO", "Cannot stage file")
	}
	defer func() {
		if dest != "" {
			os.Remove(dest)
		}
		s.mu.Lock()
		if s.closed {
			os.RemoveAll(s.dir)
		}
		s.mu.Unlock()
	}()
	h := sha256.New()
	n, e := stream(ctx, io.MultiWriter(f, h), io.LimitReader(source, MaxFileBytes+1))
	closeErr := f.Close()
	if e != nil {
		return zero, e
	}
	if closeErr != nil {
		return zero, failure("FILE_IO", "Cannot freeze file")
	}
	if n > MaxFileBytes {
		return zero, failure("SIZE_LIMIT", "File exceeds 2 GiB")
	}
	if n != before.Size() || !unchanged(path, source, before) {
		return zero, failure("CONTENT_CHANGED", "Selected file changed during staging")
	}
	item := Item{id, filepath.Base(path), hex.EncodeToString(h.Sum(nil)), n}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return zero, failure("SESSION_ENDED", "Session ended")
	}
	if e = cancelled(ctx); e != nil {
		return zero, e
	}
	if e = os.Chmod(dest, 0400); e != nil {
		return zero, failure("FILE_IO", "Cannot freeze file")
	}
	s.items[id] = item
	// The owned snapshot survives only successful publication to this store.
	dest = ""
	return item, nil
}
func (s *Store) Open(id string) (*os.File, Item, error) {
	return s.OpenContext(context.Background(), id)
}

// OpenContext verifies outside the store mutex so owner cancellation and
// session cleanup can close active verification handles without waiting for IO.
func (s *Store) OpenContext(ctx context.Context, id string) (*os.File, Item, error) {
	s.mu.Lock()
	item, ok := s.items[id]
	if s.closed {
		s.mu.Unlock()
		return nil, Item{}, failure("SESSION_ENDED", "Session ended")
	}
	if !ok {
		s.mu.Unlock()
		return nil, Item{}, failure("ATTACHMENT_NOT_FOUND", "Attachment is unavailable")
	}
	path := filepath.Join(s.dir, id)
	f, before, e := openSource(path)
	if e != nil {
		s.mu.Unlock()
		return nil, Item{}, failure("CONTENT_CHANGED", "Staged snapshot changed")
	}
	if s.verifying == nil {
		s.verifying = make(map[*os.File]string)
	}
	s.verifying[f] = id
	s.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	h := sha256.New()
	n, e := stream(ctx, h, io.LimitReader(f, MaxFileBytes+1))
	valid := e == nil && n == item.Bytes && hex.EncodeToString(h.Sum(nil)) == item.SHA256 && unchanged(path, f, before)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.verifying, f)
	if s.closed {
		f.Close()
		return nil, Item{}, failure("SESSION_ENDED", "Session ended")
	}
	if live, ok := s.items[id]; !ok || live != item {
		f.Close()
		return nil, Item{}, failure("ATTACHMENT_NOT_FOUND", "Attachment is unavailable")
	}
	if e := cancelled(ctx); e != nil {
		f.Close()
		return nil, Item{}, e
	}
	if !valid {
		f.Close()
		return nil, Item{}, failure("CONTENT_CHANGED", "Staged snapshot changed")
	}
	if _, e = f.Seek(0, 0); e != nil {
		f.Close()
		return nil, Item{}, failure("FILE_IO", "Cannot read snapshot")
	}
	return f, item, nil
}
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return nil
	}
	delete(s.items, id)
	for f, activeID := range s.verifying {
		if activeID == id {
			f.Close()
			delete(s.verifying, f)
		}
	}
	e := os.Remove(filepath.Join(s.dir, id))
	if e != nil && !os.IsNotExist(e) {
		return failure("FILE_IO", "Cannot remove snapshot")
	}
	return nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for f := range s.verifying {
		f.Close()
		delete(s.verifying, f)
	}
	clear(s.items)
	if e := os.RemoveAll(s.dir); e != nil {
		return failure("FILE_IO", "Cannot remove staging")
	}
	return nil
}

type Receiver struct {
	mu         sync.Mutex
	root       *os.Root
	file       *os.File
	part, path string
	item       Item
	hash       hash.Hash
	written    int64
	done       bool
	verifying  bool
}

func NewReceiver(directory string, item Item) (*Receiver, error) {
	if !safeName(item.Basename) {
		return nil, failure("UNSAFE_FILENAME", "Unsupported destination name")
	}
	if item.Bytes < 0 || item.Bytes > MaxFileBytes {
		return nil, failure("SIZE_LIMIT", "Unsupported file size")
	}
	digest, e := hex.DecodeString(item.SHA256)
	if e != nil || len(digest) != 32 {
		return nil, failure("INTEGRITY_FAILED", "Invalid file digest")
	}
	root, e := os.OpenRoot(directory)
	if e != nil {
		return nil, failure("FILE_IO", "Cannot open approved directory")
	}
	if _, e = root.Lstat(item.Basename); e == nil {
		root.Close()
		return nil, failure("DESTINATION_CONFLICT", "Destination already exists")
	} else if !errors.Is(e, os.ErrNotExist) {
		root.Close()
		return nil, failure("FILE_IO", "Cannot inspect destination")
	}
	part := ".secure-" + randomID() + ".part"
	f, e := root.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		root.Close()
		return nil, failure("FILE_IO", "Cannot create partial file")
	}
	return &Receiver{root: root, file: f, part: part, path: filepath.Join(directory, item.Basename), item: item, hash: sha256.New()}, nil
}
func (r *Receiver) ExpectedBytes() int64 { return r.item.Bytes }
func (r *Receiver) Path() string         { return r.path }
func (r *Receiver) cleanup()             { r.file.Close(); r.root.Remove(r.part); r.root.Close(); r.done = true }
func (r *Receiver) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done || r.verifying {
		return 0, failure("TRANSFER_CANCELLED", "Receiver closed")
	}
	if int64(len(p)) > r.item.Bytes-r.written {
		r.cleanup()
		return 0, failure("INTEGRITY_FAILED", "Received length exceeds manifest")
	}
	n, e := r.file.Write(p)
	r.hash.Write(p[:n])
	r.written += int64(n)
	if e != nil {
		r.cleanup()
		return n, failure("FILE_IO", "Cannot write received file")
	}
	return n, nil
}
func (r *Receiver) Finish() error {
	return r.FinishContext(context.Background())
}

// FinishContext hashes without holding the receiver mutex. Abort can close the
// active file immediately; final publication requires a second live-state check.
func (r *Receiver) FinishContext(ctx context.Context) error {
	r.mu.Lock()
	if r.done || r.verifying {
		r.mu.Unlock()
		return failure("TRANSFER_CANCELLED", "Receiver closed")
	}
	if r.written != r.item.Bytes || !strings.EqualFold(hex.EncodeToString(r.hash.Sum(nil)), r.item.SHA256) {
		r.cleanup()
		r.mu.Unlock()
		return failure("INTEGRITY_FAILED", "Received file does not match manifest")
	}
	r.verifying = true
	r.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { r.file.Close() })
	defer stop()
	verified := sha256.New()
	_, seekErr := r.file.Seek(0, 0)
	var count int64
	var e error
	if seekErr == nil {
		count, e = stream(ctx, verified, io.LimitReader(r.file, MaxFileBytes+1))
	} else {
		e = seekErr
	}
	valid := e == nil && count == r.item.Bytes && strings.EqualFold(hex.EncodeToString(verified.Sum(nil)), r.item.SHA256)
	var syncErr error
	if valid {
		syncErr = r.file.Sync()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return failure("TRANSFER_CANCELLED", "Receiver closed")
	}
	defer r.cleanup()
	if e := cancelled(ctx); e != nil {
		return e
	}
	if !valid {
		return failure("INTEGRITY_FAILED", "Partial file changed before finalization")
	}
	if syncErr != nil {
		return failure("FILE_IO", "Cannot flush received file")
	}
	if e := r.file.Close(); e != nil {
		return failure("FILE_IO", "Cannot close received file")
	}
	if e := r.root.Link(r.part, r.item.Basename); e != nil {
		if errors.Is(e, os.ErrExist) {
			return failure("DESTINATION_CONFLICT", "Destination already exists")
		}
		return failure("FILE_IO", "Cannot finalize received file")
	}
	return nil
}
func (r *Receiver) Abort() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.done {
		r.cleanup()
	}
	return nil
}
func CopyVerified(ctx context.Context, sourcePath, destinationPath string, item Item) error {
	if e := cancelled(ctx); e != nil {
		return e
	}
	source, before, e := openSource(sourcePath)
	if e != nil {
		return e
	}
	defer source.Close()
	item.Basename = filepath.Base(destinationPath)
	r, e := NewReceiver(filepath.Dir(destinationPath), item)
	if e != nil {
		return e
	}
	defer r.Abort()
	if _, e = stream(ctx, r, io.LimitReader(source, MaxFileBytes+1)); e != nil {
		return e
	}
	if !unchanged(sourcePath, source, before) {
		return failure("CONTENT_CHANGED", "Source changed while saving")
	}
	if e = cancelled(ctx); e != nil {
		return e
	}
	return r.FinishContext(ctx)
}
