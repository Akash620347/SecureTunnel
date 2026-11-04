package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"securetunnel/internal/adapters/files"
	"securetunnel/internal/adapters/peer"
	"securetunnel/internal/domain"
	"strings"
	"sync"
	"time"
)

const maxTransferRecords = 64
const maxSelections = 32

type selectionJob struct {
	view    domain.Selection
	cancel  context.CancelFunc
	created time.Time
}
type transferJob struct {
	view       domain.Transfer
	manifest   domain.Manifest
	proposalID string
	cancel     context.CancelFunc
	ctx        context.Context
	started    time.Time
	created    time.Time
	receivers  map[string]*files.Receiver
	busy       map[string]bool
	done       map[string]bool
	paths      map[string]string
}
type fileManager struct {
	mu            sync.Mutex
	store         *files.Store
	selections    map[string]*selectionJob
	order         []string
	stages        map[string]domain.Attachment
	claimed       map[string]string
	transfers     map[string]*transferJob
	deleted       map[string]bool
	transferOrder []string
	endpoints     map[string]string
	slots         chan struct{}
	closed        bool
}

func newFileManager() (*fileManager, error) {
	store, err := files.NewStore()
	if err != nil {
		return nil, err
	}
	return &fileManager{store: store, selections: map[string]*selectionJob{}, stages: map[string]domain.Attachment{}, claimed: map[string]string{}, transfers: map[string]*transferJob{}, deleted: map[string]bool{}, endpoints: map[string]string{}, slots: make(chan struct{}, 2)}, nil
}
func fileID() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func fileError(code, message string) error { return &domain.Error{Code: code, Message: message} }
func fileDecode(raw json.RawMessage, out any) error {
	if len(raw) > 64<<10 {
		return fileError("SIZE_LIMIT", "File command is too large.")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return fileError("INVALID_PARAMS", "Invalid file command fields.")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fileError("INVALID_PARAMS", "Trailing file command data.")
	}
	return nil
}
func fileItem(i domain.Attachment) files.Item {
	return files.Item{AttachmentID: i.AttachmentID, Basename: i.Basename, SHA256: i.SHA256, Bytes: i.Bytes}
}
func domainItem(i files.Item) domain.Attachment {
	return domain.Attachment{AttachmentID: i.AttachmentID, Basename: i.Basename, SHA256: i.SHA256, Bytes: i.Bytes}
}
func terminalFile(state string) bool {
	return state == "complete" || state == "declined" || state == "cancelled" || state == "failed"
}
func (r *Runtime) fileOwner(method string, params json.RawMessage) (any, error, bool) {
	switch method {
	case "stage_attachments":
		var p struct {
			Paths []string `json:"paths"`
		}
		if err := fileDecode(params, &p); err != nil {
			return nil, err, true
		}
		v, e := r.stage(p.Paths)
		return v, e, true
	case "cancel_selection":
		var p struct {
			SelectionID string `json:"selectionId"`
		}
		if e := fileDecode(params, &p); e != nil {
			return nil, e, true
		}
		m := r.files
		m.mu.Lock()
		defer m.mu.Unlock()
		j := m.selections[p.SelectionID]
		if j == nil {
			return nil, fileError("NOT_FOUND", "Selection not found."), true
		}
		j.cancel()
		j.view.State = "cancelled"
		for _, item := range j.view.Items {
			if m.claimed[item.AttachmentID] == "" {
				m.store.Remove(item.AttachmentID)
				delete(m.stages, item.AttachmentID)
			}
		}
		j.view.Items = []domain.Attachment{}
		return j.view, nil, true
	case "remove_attachment":
		var p struct {
			AttachmentID string `json:"attachmentId"`
		}
		if e := fileDecode(params, &p); e != nil {
			return nil, e, true
		}
		m := r.files
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.stages[p.AttachmentID]; !ok {
			return nil, fileError("NOT_FOUND", "Attachment not found."), true
		}
		if m.claimed[p.AttachmentID] != "" {
			return nil, fileError("OPERATION_PENDING", "Attachment belongs to a reviewed transfer."), true
		}
		m.store.Remove(p.AttachmentID)
		delete(m.stages, p.AttachmentID)
		for _, j := range m.selections {
			items := []domain.Attachment{}
			for _, item := range j.view.Items {
				if item.AttachmentID != p.AttachmentID {
					items = append(items, item)
				}
			}
			j.view.Items = items
		}
		return map[string]string{"state": "deleted"}, nil, true
	case "accept_transfer":
		var p struct {
			TransferID string `json:"transferId"`
			Directory  string `json:"directory"`
		}
		if e := fileDecode(params, &p); e != nil {
			return nil, e, true
		}
		v, e := r.acceptTransfer(p.TransferID, p.Directory)
		return v, e, true
	case "decline_transfer", "cancel_transfer", "delete_transfer":
		var p struct {
			TransferID string `json:"transferId"`
		}
		if e := fileDecode(params, &p); e != nil {
			return nil, e, true
		}
		v, e := r.stopTransfer(p.TransferID, method, true)
		return v, e, true
	case "copy_received_file":
		var p struct {
			TransferID   string `json:"transferId"`
			AttachmentID string `json:"attachmentId"`
			Path         string `json:"path"`
		}
		if e := fileDecode(params, &p); e != nil {
			return nil, e, true
		}
		v, e := r.copyReceived(p.TransferID, p.AttachmentID, p.Path)
		return v, e, true
	}
	return nil, nil, false
}
func (r *Runtime) stage(paths []string) (domain.Selection, error) {
	if len(paths) < 1 || len(paths) > 20 {
		return domain.Selection{}, fileError("SIZE_LIMIT", "Select between one and twenty files.")
	}
	for _, p := range paths {
		if p == "" || len(p) > 32768 {
			return domain.Selection{}, fileError("INVALID_PARAMS", "Invalid selected path.")
		}
	}
	m := r.files
	m.mu.Lock()
	if m.closed || len(m.selections) >= maxSelections {
		m.mu.Unlock()
		return domain.Selection{}, fileError("QUEUE_FULL", "The selection limit was reached. Start a new session.")
	}
	active := 0
	for _, j := range m.selections {
		if j.view.State == "preparing" {
			active++
		}
	}
	if active >= 2 {
		m.mu.Unlock()
		return domain.Selection{}, fileError("QUEUE_FULL", "Two file selections are already preparing.")
	}
	ctx, cancel := context.WithCancel(r.ctx)
	id := fileID()
	j := &selectionJob{view: domain.Selection{SelectionID: id, State: "preparing", Items: []domain.Attachment{}}, cancel: cancel, created: time.Now()}
	m.selections[id] = j
	m.order = append(m.order, id)
	view := j.view
	m.mu.Unlock()
	go func() {
		items := []domain.Attachment{}
		var stageErr error
		names := map[string]bool{}
		for _, path := range paths {
			item, err := m.store.Stage(ctx, path)
			if err != nil {
				stageErr = err
				break
			}
			d := domainItem(item)
			items = append(items, d)
			if names[strings.ToLower(d.Basename)] {
				stageErr = fileError("DESTINATION_CONFLICT", "Selected files have the same basename.")
				break
			}
			names[strings.ToLower(d.Basename)] = true
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil || m.closed || stageErr != nil {
			for _, item := range items {
				m.store.Remove(item.AttachmentID)
			}
			if j.view.State != "cancelled" {
				j.view.State = "failed"
				j.view.ErrorCode = domain.Code(stageErr)
				j.view.ErrorMessage = "The selected files could not be staged."
			}
			return
		}
		j.view.Items = items
		j.view.State = "ready"
		for _, item := range items {
			m.stages[item.AttachmentID] = item
		}
	}()
	return view, nil
}
func (r *Runtime) proposeFiles(method string, params json.RawMessage) (any, error, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(params, &fields) != nil {
		return nil, nil, false
	}
	rawIDs, has := fields["attachmentIds"]
	if !has {
		return nil, nil, false
	}
	delete(fields, "attachmentIds")
	if _, external := fields["manifest"]; external {
		return nil, fileError("FORBIDDEN", "Only native staged handles may create a manifest."), true
	}
	var ids []string
	if json.Unmarshal(rawIDs, &ids) != nil || len(ids) > 20 {
		return nil, fileError("INVALID_PARAMS", "Invalid attachment handles."), true
	}
	clean, _ := json.Marshal(fields)
	if len(ids) == 0 {
		v, e := r.core.Call("owner", "", method, clean)
		return v, e, true
	}
	m := r.files
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || len(m.transfers)+len(m.deleted) >= maxTransferRecords {
		return nil, fileError("QUEUE_FULL", "Transfer record limit reached."), true
	}
	manifest := domain.Manifest{TransferID: fileID(), Items: []domain.Attachment{}}
	seen := map[string]bool{}
	for _, id := range ids {
		item, ok := m.stages[id]
		if !ok || m.claimed[id] != "" || seen[id] {
			return nil, fileError("NOT_FOUND", "An attachment handle is unavailable or already claimed."), true
		}
		seen[id] = true
		manifest.Items = append(manifest.Items, item)
		manifest.TotalBytes += item.Bytes
	}
	p, e := r.core.ProposeWithManifest(method, clean, manifest)
	if e != nil {
		return nil, e, true
	}
	manifest = *p.Manifest
	peerID := ""
	for _, agent := range r.core.Snapshot().Agents {
		if agent.AgentID == p.RecipientAgentID {
			peerID = agent.PeerID
		}
	}
	j := r.newTransferLocked(manifest, peerID, "outgoing", "sender_review")
	j.proposalID = p.ProposalID
	for _, id := range ids {
		m.claimed[id] = manifest.TransferID
	}
	for _, selection := range m.selections {
		items := []domain.Attachment{}
		for _, item := range selection.view.Items {
			if !seen[item.AttachmentID] {
				items = append(items, item)
			}
		}
		selection.view.Items = items
	}
	return p, nil, true
}
func (r *Runtime) newTransferLocked(manifest domain.Manifest, peerID, direction, state string) *transferJob {
	ctx, cancel := context.WithCancel(r.ctx)
	j := &transferJob{view: domain.Transfer{TransferID: manifest.TransferID, MessageID: manifest.MessageID, PeerID: peerID, Direction: direction, State: state, Items: append([]domain.Attachment{}, manifest.Items...), TotalBytes: manifest.TotalBytes}, manifest: manifest, ctx: ctx, cancel: cancel, receivers: map[string]*files.Receiver{}, busy: map[string]bool{}, done: map[string]bool{}, paths: map[string]string{}}
	j.created = time.Now()
	r.files.transfers[manifest.TransferID] = j
	r.files.transferOrder = append(r.files.transferOrder, manifest.TransferID)
	return j
}
func (r *Runtime) offerSent(e domain.Envelope) error {
	if e.Payload.Manifest == nil {
		return nil
	}
	m := r.files
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.transfers[e.Payload.Manifest.TransferID]
	if j == nil || j.view.State != "sender_review" {
		return fileError("TRANSFER_CANCELLED", "The reviewed file offer was cancelled.")
	}
	j.view.State = "offered"
	return nil
}
func (r *Runtime) receiveOffer(peerID string, e domain.Envelope) error {
	if e.Payload.Manifest == nil {
		return nil
	}
	manifest := *e.Payload.Manifest
	if manifest.MessageID != e.MessageID {
		return fileError("CORRELATION_INVALID", "Manifest belongs to another message.")
	}
	m := r.files
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deleted[manifest.TransferID] {
		return nil
	}
	if old := m.transfers[manifest.TransferID]; old != nil {
		if old.view.PeerID == peerID && old.view.MessageID == e.MessageID && old.view.Direction == "incoming" {
			return nil
		}
		return fileError("DUPLICATE_ID", "Transfer ID is already used.")
	}
	if m.closed || len(m.transfers)+len(m.deleted) >= maxTransferRecords {
		return fileError("QUEUE_FULL", "Transfer record limit reached.")
	}
	r.newTransferLocked(manifest, peerID, "incoming", "receiver_review")
	return nil
}
func (r *Runtime) acceptTransfer(id, directory string) (any, error) {
	if directory == "" {
		return nil, fileError("INVALID_PARAMS", "Choose a receive folder.")
	}
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil || j.view.Direction != "incoming" {
		m.mu.Unlock()
		return nil, fileError("NOT_FOUND", "Incoming transfer not found.")
	}
	if j.view.State != "receiver_review" {
		m.mu.Unlock()
		return nil, fileError("OPERATION_FINAL", "Transfer cannot be accepted again.")
	}
	active := 0
	for _, other := range m.transfers {
		if other.view.State == "accepted" || other.view.State == "streaming" || other.view.State == "verifying" {
			active++
		}
	}
	if active >= 2 {
		m.mu.Unlock()
		return nil, fileError("QUEUE_FULL", "Two transfers are already active.")
	}
	for _, item := range j.manifest.Items {
		receiver, err := files.NewReceiver(directory, fileItem(item))
		if err != nil {
			for _, v := range j.receivers {
				v.Abort()
			}
			j.receivers = map[string]*files.Receiver{}
			m.mu.Unlock()
			return nil, err
		}
		j.receivers[item.AttachmentID] = receiver
	}
	j.view.State = "accepted"
	peerID := j.view.PeerID
	m.mu.Unlock()
	if err := r.send(peerID, wireMessage{Type: "transfer_accept", TransferID: id}); err != nil {
		r.failTransfer(id, err)
		return nil, fileError("TRANSPORT_UNAVAILABLE", "The peer is disconnected.")
	}
	return map[string]string{"state": "accepted", "transferId": id}, nil
}
func (r *Runtime) stopTransfer(id, method string, notify bool) (any, error) {
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil {
		m.mu.Unlock()
		return nil, fileError("NOT_FOUND", "Transfer not found.")
	}
	if method == "decline_transfer" && (j.view.Direction != "incoming" || j.view.State != "receiver_review") {
		m.mu.Unlock()
		return nil, fileError("OPERATION_FINAL", "Only an unaccepted incoming offer can be declined.")
	}
	state := "cancelled"
	wasUnsent := j.view.State == "sender_review"
	proposalID := j.proposalID
	if proposalID != "" {
		_, _ = r.core.Call("owner", "", "cancel_operation", json.RawMessage(`{"operationId":"`+proposalID+`"}`))
	}
	typ := "transfer_cancel"
	if method == "decline_transfer" {
		state = "declined"
		typ = "transfer_decline"
	}
	if j.view.State != "complete" {
		r.releaseTransferLocked(j)
		j.view.State = state
	}
	peerID := j.view.PeerID
	if method == "delete_transfer" {
		r.releaseTransferLocked(j)
		delete(m.transfers, id)
		m.deleted[id] = true
		m.transferOrder = removeID(m.transferOrder, id)
		state = "deleted"
	}
	m.mu.Unlock()
	if notify && peerID != "" && !wasUnsent {
		_ = r.send(peerID, wireMessage{Type: typ, TransferID: id})
	}
	return map[string]string{"state": state, "transferId": id}, nil
}
func removeID(ids []string, id string) []string {
	out := ids[:0]
	for _, v := range ids {
		if v != id {
			out = append(out, v)
		}
	}
	return out
}
func (r *Runtime) releaseTransferLocked(j *transferJob) {
	j.cancel()
	for _, receiver := range j.receivers {
		receiver.Abort()
	}
	if j.view.Direction == "outgoing" {
		for _, item := range j.manifest.Items {
			r.files.store.Remove(item.AttachmentID)
			delete(r.files.stages, item.AttachmentID)
			delete(r.files.claimed, item.AttachmentID)
		}
	}
}
func (r *Runtime) failTransfer(id string, err error) {
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil || terminalFile(j.view.State) {
		m.mu.Unlock()
		return
	}
	j.view.State = "failed"
	j.view.ErrorCode = domain.Code(err)
	j.view.ErrorMessage = "The file transfer did not complete. Partial files were removed."
	r.releaseTransferLocked(j)
	peerID := j.view.PeerID
	m.mu.Unlock()
	if peerID != "" {
		go func() { _ = r.send(peerID, wireMessage{Type: "transfer_cancel", TransferID: id}) }()
	}
}
func (r *Runtime) fileControl(peerID, typ, id string) error {
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil {
		m.mu.Unlock()
		return nil
	} // Late owner cancellation/deletion is harmless.
	if j.view.PeerID != peerID {
		m.mu.Unlock()
		return fileError("FORBIDDEN", "Transfer does not belong to this peer.")
	}
	if terminalFile(j.view.State) {
		m.mu.Unlock()
		return nil
	}
	if typ == "transfer_accept" {
		if j.view.Direction == "outgoing" && (j.view.State == "accepted" || j.view.State == "streaming" || j.view.State == "verifying") {
			m.mu.Unlock()
			return nil
		}
		if j.view.Direction != "outgoing" || j.view.State != "offered" {
			m.mu.Unlock()
			return fileError("OPERATION_FINAL", "Transfer cannot be accepted.")
		}
		endpoint := m.endpoints[peerID]
		if endpoint == "" {
			m.mu.Unlock()
			return fileError("PEER_UNVERIFIED", "The peer listening endpoint is unavailable.")
		}
		j.view.State = "accepted"
		m.mu.Unlock()
		go r.sendTransfer(id, endpoint)
		return nil
	}
	m.mu.Unlock()
	_, err := r.stopTransfer(id, "cancel_transfer", false)
	if typ == "transfer_decline" && err == nil {
		m.mu.Lock()
		if current := m.transfers[id]; current != nil && current.view.State != "complete" {
			current.view.State = "declined"
		}
		m.mu.Unlock()
	}
	return err
}
func (r *Runtime) sendTransfer(id, endpoint string) {
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil {
		m.mu.Unlock()
		return
	}
	ctx := j.ctx
	m.mu.Unlock()
	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-m.slots }()
	m.mu.Lock()
	if terminalFile(j.view.State) {
		m.mu.Unlock()
		return
	}
	j.view.State = "streaming"
	j.started = time.Now()
	items := append([]domain.Attachment{}, j.manifest.Items...)
	peerID := j.view.PeerID
	m.mu.Unlock()
	var base int64
	for _, item := range items {
		source, _, err := m.store.OpenContext(ctx, item.AttachmentID)
		if err != nil {
			r.failTransfer(id, err)
			return
		}
		header, _ := json.Marshal(fileHeader{TransferID: id, AttachmentID: item.AttachmentID, Bytes: item.Bytes})
		err = r.peer.SendFile(ctx, peerID, endpoint, header, source, item.Bytes, func(ack int64) {
			m.mu.Lock()
			if current := m.transfers[id]; current == j && !terminalFile(j.view.State) {
				j.view.BytesAcknowledged = base + ack
				updateRate(j)
			}
			m.mu.Unlock()
		})
		source.Close()
		if err != nil {
			r.failTransfer(id, err)
			return
		}
		base += item.Bytes
	}
	m.mu.Lock()
	if current := m.transfers[id]; current == j && !terminalFile(j.view.State) {
		j.view.State = "complete"
		j.view.BytesAcknowledged = j.view.TotalBytes
		updateRate(j)
		r.releaseTransferLocked(j)
	}
	m.mu.Unlock()
}
func updateRate(j *transferJob) {
	elapsed := time.Since(j.started).Seconds()
	if elapsed > 0 && j.view.BytesAcknowledged > 0 {
		j.view.RateBytesPerSecond = float64(j.view.BytesAcknowledged) / elapsed
		eta := float64(j.view.TotalBytes-j.view.BytesAcknowledged) / j.view.RateBytesPerSecond
		j.view.ETASeconds = &eta
	}
}

type fileHeader struct {
	TransferID   string `json:"transferId"`
	AttachmentID string `json:"attachmentId"`
	Bytes        int64  `json:"bytes"`
}

func (r *Runtime) receiveFile(peerID string, raw json.RawMessage) (peer.FileSink, error) {
	var header fileHeader
	if e := fileDecode(raw, &header); e != nil {
		return nil, e
	}
	m := r.files
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.transfers[header.TransferID]
	if j == nil || j.view.PeerID != peerID || j.view.Direction != "incoming" || (j.view.State != "accepted" && j.view.State != "streaming") || j.busy[header.AttachmentID] || j.done[header.AttachmentID] {
		return nil, fileError("FORBIDDEN", "This attachment was not accepted or is already used.")
	}
	receiver := j.receivers[header.AttachmentID]
	if receiver == nil || receiver.ExpectedBytes() != header.Bytes {
		return nil, fileError("CONTENT_CHANGED", "The transfer header differs from the reviewed manifest.")
	}
	j.busy[header.AttachmentID] = true
	if j.started.IsZero() {
		j.started = time.Now()
	}
	j.view.State = "streaming"
	return &trackedSink{runtime: r, job: j, id: header.AttachmentID, receiver: receiver}, nil
}

type trackedSink struct {
	runtime  *Runtime
	job      *transferJob
	id       string
	receiver *files.Receiver
}

func (s *trackedSink) ExpectedBytes() int64 { return s.receiver.ExpectedBytes() }
func (s *trackedSink) Write(p []byte) (int, error) {
	if err := s.job.ctx.Err(); err != nil {
		return 0, err
	}
	n, e := s.receiver.Write(p)
	m := s.runtime.files
	m.mu.Lock()
	if !terminalFile(s.job.view.State) {
		s.job.view.BytesAcknowledged += int64(n)
		updateRate(s.job)
	}
	m.mu.Unlock()
	return n, e
}
func (s *trackedSink) Finish() error {
	m := s.runtime.files
	m.mu.Lock()
	if terminalFile(s.job.view.State) {
		m.mu.Unlock()
		return fileError("TRANSFER_CANCELLED", "Transfer was cancelled.")
	}
	s.job.view.State = "verifying"
	m.mu.Unlock()
	if err := s.receiver.FinishContext(s.job.ctx); err != nil {
		s.runtime.failTransfer(s.job.view.TransferID, err)
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if terminalFile(s.job.view.State) {
		return fileError("TRANSFER_CANCELLED", "Transfer was cancelled.")
	}
	s.job.done[s.id] = true
	s.job.paths[s.id] = s.receiver.Path()
	if len(s.job.done) == len(s.job.manifest.Items) {
		s.job.view.State = "complete"
	} else {
		s.job.view.State = "streaming"
	}
	return nil
}
func (s *trackedSink) Abort() error {
	err := s.receiver.Abort()
	s.runtime.failTransfer(s.job.view.TransferID, fileError("TRANSFER_INTERRUPTED", "The stream ended before verification."))
	return err
}
func (r *Runtime) copyReceived(id, attachmentID, path string) (any, error) {
	m := r.files
	m.mu.Lock()
	j := m.transfers[id]
	if j == nil || j.view.Direction != "incoming" || j.view.State != "complete" || j.paths[attachmentID] == "" {
		m.mu.Unlock()
		return nil, fileError("NOT_FOUND", "Only a completed accepted incoming file can be copied.")
	}
	if len(m.transfers)+len(m.deleted) >= maxTransferRecords || path == "" {
		m.mu.Unlock()
		return nil, fileError("QUEUE_FULL", "Cannot create another copy job.")
	}
	var item domain.Attachment
	for _, v := range j.manifest.Items {
		if v.AttachmentID == attachmentID {
			item = v
		}
	}
	source := j.paths[attachmentID]
	manifest := domain.Manifest{TransferID: fileID(), MessageID: j.view.MessageID, Items: []domain.Attachment{item}, TotalBytes: item.Bytes}
	copyJob := r.newTransferLocked(manifest, "", "local", "verifying")
	copyJob.started = time.Now()
	copyID := manifest.TransferID
	ctx := copyJob.ctx
	m.mu.Unlock()
	go func() {
		select {
		case m.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-m.slots }()
		if err := files.CopyVerified(ctx, source, path, fileItem(item)); err != nil {
			r.failTransfer(copyID, err)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if !terminalFile(copyJob.view.State) {
			copyJob.view.State = "complete"
			copyJob.view.BytesAcknowledged = item.Bytes
			updateRate(copyJob)
		}
	}()
	return map[string]string{"state": "copying", "transferId": copyID}, nil
}
func (r *Runtime) fileSnapshot(core domain.Snapshot) ([]domain.Selection, []domain.Transfer) {
	m := r.files
	m.mu.Lock()
	defer m.mu.Unlock()
	// Refresh while holding the manager lock; a snapshot captured before a
	// concurrently created proposal must not cancel its new transfer.
	core = r.core.Snapshot()
	proposals := map[string]domain.Proposal{}
	messages := map[string]bool{}
	peers := map[string]bool{}
	for _, p := range core.Proposals {
		proposals[p.ProposalID] = p
	}
	for _, msg := range core.Messages {
		messages[msg.MessageID] = true
	}
	for _, p := range core.Peers {
		peers[p.PeerID] = p.State == "verified"
	}
	for _, j := range m.transfers {
		if terminalFile(j.view.State) {
			continue
		}
		cancel := false
		if (j.view.State == "offered" || j.view.State == "receiver_review") && time.Since(j.created) > 10*time.Minute {
			cancel = true
		}
		if j.view.Direction == "outgoing" {
			p, ok := proposals[j.proposalID]
			cancel = cancel || !ok || p.State == "denied" || p.State == "cancelled" || p.State == "expired" || p.State == "failed"
		} else if j.view.Direction == "incoming" {
			cancel = cancel || !messages[j.view.MessageID]
		}
		if j.view.Direction != "local" && !peers[j.view.PeerID] {
			cancel = true
		}
		if cancel || core.Ended {
			wasUnsent := j.view.State == "sender_review"
			r.releaseTransferLocked(j)
			j.view.State = "cancelled"
			if j.view.PeerID != "" && !wasUnsent && !core.Ended {
				peerID, id := j.view.PeerID, j.view.TransferID
				go func() { _ = r.send(peerID, wireMessage{Type: "transfer_cancel", TransferID: id}) }()
			}
		}
	}
	selections := []domain.Selection{}
	for _, id := range m.order {
		j := m.selections[id]
		if time.Since(j.created) > 10*time.Minute && j.view.State != "cancelled" {
			j.cancel()
			for _, item := range j.view.Items {
				if m.claimed[item.AttachmentID] == "" {
					m.store.Remove(item.AttachmentID)
					delete(m.stages, item.AttachmentID)
				}
			}
			j.view.State = "cancelled"
			j.view.Items = []domain.Attachment{}
		}
		v := j.view
		v.Items = append([]domain.Attachment{}, v.Items...)
		selections = append(selections, v)
	}
	transfers := []domain.Transfer{}
	for _, id := range m.transferOrder {
		if j := m.transfers[id]; j != nil {
			v := j.view
			v.Items = append([]domain.Attachment{}, v.Items...)
			if v.ETASeconds != nil {
				eta := *v.ETASeconds
				v.ETASeconds = &eta
			}
			transfers = append(transfers, v)
		}
	}
	return selections, transfers
}
func (r *Runtime) closeFiles() {
	if r.files == nil {
		return
	}
	m := r.files
	m.mu.Lock()
	m.closed = true
	for _, j := range m.selections {
		j.cancel()
	}
	for _, j := range m.transfers {
		r.releaseTransferLocked(j)
		if !terminalFile(j.view.State) {
			j.view.State = "cancelled"
		}
	}
	m.selections = map[string]*selectionJob{}
	m.order = nil
	m.transfers = map[string]*transferJob{}
	m.transferOrder = nil
	m.stages = map[string]domain.Attachment{}
	m.claimed = map[string]string{}
	m.endpoints = map[string]string{}
	m.deleted = map[string]bool{}
	m.mu.Unlock()
	m.store.Close()
}
func (r *Runtime) setPeerEndpoint(peerID, endpoint string) error {
	host, port, err := net.SplitHostPort(endpoint)
	ip := net.ParseIP(host)
	if err != nil || port == "0" || ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) || ip.IsUnspecified() {
		return errors.New("invalid peer listening endpoint")
	}
	r.files.mu.Lock()
	r.files.endpoints[peerID] = endpoint
	r.files.mu.Unlock()
	return nil
}
