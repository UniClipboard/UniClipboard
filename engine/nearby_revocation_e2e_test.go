package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localcontent"
)

// Run on a private multicast LAN. Use one fresh fixture per split-role case.
//
//	UNIC_LAN_E2E=1 UNIC_NEARBY_REVOCATION=1 go test -count=1 -parallel=2 -timeout=45m -artifacts -v ./engine -run '^TestNearbyRevocationEndToEnd$'
func TestNearbyRevocationEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_REVOCATION") != "1" {
		t.Skip("requires UNIC_LAN_E2E=1 and UNIC_NEARBY_REVOCATION=1")
	}
	used := false
	for _, fault := range []string{
		"cancel-queued", "revoke", "unpair", "pause-sync",
		"receiver-revoke", "receiver-pause", "receiver-files-off",
		"replace-inbox", "change-source",
	} {
		t.Run(fault, func(t *testing.T) {
			if used && os.Getenv("UNIC_NEARBY_ROLE") != "" {
				t.Fatal("select one case per split-role fixture")
			}
			used = true
			testNearbyPair(t, setupNearbyRevocation(fault))
		})
		if t.Failed() {
			return
		}
	}
}

const (
	// The manifest sorts by path before batching. The receiver must verify
	// the first member before the second member blocks in ReadAt.
	revocationPrefixName = "01-first.bin"
	revocationBodyName   = "02-active.bin"

	revocationControl = "completed.bin"
	revocationPrefix  = 4096
	revocationBody    = 2 << 20
	revocationWindow  = time.Second
)

// Each side starts with one completed transfer. The next transfer has a
// verified first file and a blocked second file. The sender also holds a
// waiting submission when the action applies to the queue.
type revocationSide struct {
	t         *testing.T
	e         *engine.Engine
	fault     string
	peer      string
	inbox     string
	adoptions atomic.Int32
	report    strings.Builder
}

func setupNearbyRevocation(fault string) nearbySetup {
	return func(t *testing.T, opts *engine.Options) nearbyExercise {
		s := &revocationSide{t: t, fault: fault, inbox: configureNearbyInbox(t, opts)}
		opts.HostCapabilities.ReadFiles, opts.HostCapabilities.WriteFiles = true, true
		destination := opts.LANDirectDestination
		opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
			dest, err := destination()
			adopt := dest.Adopt
			dest.Adopt = func(path string, tree bool) (api.PersistentFileSource, error) {
				s.adoptions.Add(1)
				return adopt(path, tree)
			}
			return dest, err
		}
		return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
			s.e, s.peer = e, peer
			fmt.Fprintf(&s.report, "case=%s role=%s sender=%s window_ms=%d\n", fault, role, initiator, revocationWindow.Milliseconds())
			defer func() {
				fmt.Fprintf(&s.report, "adoptions=%d failed=%t\n", s.adoptions.Load(), t.Failed())
				t.Log(s.report.String())
				if dir := t.ArtifactDir(); dir != "" {
					if os.WriteFile(filepath.Join(dir, "revocation.log"), []byte(s.report.String()), 0o600) != nil {
						t.Error("write revocation evidence")
					}
				}
			}()
			backends, err := e.ListSyncBackends(ctx)
			if err != nil || len(backends) != 0 {
				t.Fatal("expected a fresh LAN-only profile")
			}
			s.history(ctx, 0)
			exchange("ready", "1")
			if role == initiator {
				s.send(ctx, exchange)
			} else {
				s.receive(ctx, exchange)
			}
		}
	}
}

// Keep the real host reference and version checks. Only payload reads pass
// through this gate. Import, catalog inspection and verification may open the
// source without counting a read or satisfying the barrier.
type revocationSource struct {
	localcontent.PathSource
	read    atomic.Int64
	once    sync.Once
	paused  chan struct{}
	release chan struct{}
	stopped atomic.Bool
	expired atomic.Bool
}

type revocationReader struct {
	io.ReaderAt
	source *revocationSource
	done   <-chan struct{}
}

func (s *revocationSource) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	f, meta, err := s.PathSource.Open(ctx)
	if err != nil {
		return nil, meta, err
	}
	file, ok := f.(io.ReaderAt)
	if !ok {
		_ = f.Close()
		return nil, meta, fmt.Errorf("expected random access to a persistent file")
	}
	reader := revocationReader{file, s, ctx.Done()}
	return struct {
		*io.SectionReader
		io.Closer
	}{io.NewSectionReader(reader, 0, meta.Size), f}, meta, nil
}

func (r revocationReader) ReadAt(b []byte, off int64) (int, error) {
	s := r.source
	if s.paused != nil && off > 0 {
		s.once.Do(func() {
			close(s.paused)
			select {
			case <-r.done:
				s.stopped.Store(true)
			case <-s.release:
			case <-time.After(20 * time.Second):
				s.expired.Store(true)
			}
		})
		if s.stopped.Load() || s.expired.Load() {
			return 0, context.Canceled
		}
	}
	n, err := r.ReaderAt.ReadAt(b, off)
	s.read.Add(int64(n))
	return n, err
}

func (s *revocationSide) submit(ctx context.Context, name string, size int, source *revocationSource) engine.SubmissionResult {
	t := s.t
	dir := t.TempDir()
	var files []api.FileInput
	if source.paused != nil {
		path := filepath.Join(dir, revocationPrefixName)
		if os.WriteFile(path, nearbyPayload("first", revocationPrefix), 0o600) != nil {
			t.Fatal("write first batch member")
		}
		files = append(files, api.FileInput{Name: revocationPrefixName, Size: revocationPrefix, Source: localcontent.PathSource{Path: path}})
	}
	source.Path = filepath.Join(dir, name)
	if os.WriteFile(source.Path, nearbyPayload(name, size), 0o600) != nil {
		t.Fatal("write persistent source")
	}
	files = append(files, api.FileInput{Name: name, Size: int64(size), Source: source})
	h, err := s.e.ImportContent(ctx, api.ContentInput{Files: files})
	if err != nil {
		t.Fatal("import persistent files")
	}
	sub, err := s.e.CommitContent(ctx, api.CommitRequest{
		RequestID: api.RequestID(name), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(s.peer)}, CancelOnContext: true,
	})
	releaseErr := s.e.ReleaseContent(context.Background(), h.LeaseID)
	if err != nil || releaseErr != nil || sub.Phase != api.SubmissionCommitted || sub.SyncDisposition != api.SyncQueued ||
		sub.HistoryID == "" || sub.OperationID == "" || sub.SyncError != nil {
		t.Fatalf("expected committed LAN send, disposition=%s", sub.SyncDisposition)
	}
	return sub
}

func (s *revocationSide) send(ctx context.Context, exchange func(string, string) string) {
	t := s.t
	control := s.submit(ctx, revocationControl, 1024, &revocationSource{})
	s.settled(ctx, control, true)
	exchange("committed", "1")
	exchange("guarded", "1")

	body := &revocationSource{paused: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(body.release) })
	defer release()
	active := s.submit(ctx, revocationBodyName, revocationBody, body)
	select {
	case <-body.paused:
	case <-ctx.Done():
		t.Fatal("timeout waiting for the active body read")
	case <-time.After(15 * time.Second):
		t.Fatal("a persistent source never reached the second body read")
	}
	before := body.read.Load()
	if before <= 0 || before >= revocationBody {
		t.Fatalf("expected a partially read file, bytes=%d", before)
	}
	fmt.Fprintf(&s.report, "paused_bytes=%d\n", before)
	var queued engine.SubmissionResult
	waiting := &revocationSource{}
	switch s.fault {
	case "cancel-queued", "revoke", "unpair", "pause-sync":
		queued = s.submit(ctx, "queued.bin", 2048, waiting)
		if target := s.target(ctx, queued); target.State != api.TargetQueued || waiting.read.Load() != 0 {
			t.Fatal("second explicit file did not wait behind the active pull")
		}
	}
	exchange("pulling", "1")
	if s.fault == "cancel-queued" {
		if s.e.CancelSubmission(ctx, queued.RequestID) != nil || s.settled(ctx, queued, false) != api.CodeCancelled {
			t.Fatal("pending submission was not cancelled while the first pull remained active")
		}
	}
	if target := s.target(ctx, active); target.State != api.TargetSending || target.TransportRoute != api.RouteLANDirect ||
		body.stopped.Load() || body.expired.Load() || body.read.Load() != before {
		t.Fatal("first pull did not remain active until intervention")
	}
	exchange("armed", "1")
	switch s.fault {
	case "revoke", "unpair", "pause-sync":
		s.withdraw(ctx)
	case "change-source":
		// The open descriptor can still supply the advertised length. The
		// final source verification must catch the changed size.
		if os.Truncate(body.Path, revocationBody+1) != nil {
			t.Fatal("change the source after the pull started")
		}
	}
	exchange("intervened", "1")
	finishBody := s.fault == "replace-inbox" || s.fault == "change-source"
	if finishBody {
		release()
	}
	code := s.settled(ctx, active, false)
	if (s.fault == "change-source" && code != api.CodeSourceChanged) || (s.fault == "cancel-queued" && code != api.CodeCancelled) {
		t.Fatalf("unexpected active failure code=%s", code)
	}
	wantSends := 2
	if queued.OperationID != "" {
		queuedCode := s.settled(ctx, queued, false)
		fmt.Fprintf(&s.report, "queued_code=%s\n", queuedCode)
		wantSends++
	}
	exchange("settled", "1")
	wantBytes := before
	if finishBody {
		wantBytes = revocationBody
	} else {
		s.wait(ctx, "transport cancellation of the blocked read", body.stopped.Load)
	}
	s.observe(ctx, func() {
		if body.expired.Load() || body.read.Load() != wantBytes || waiting.read.Load() != 0 {
			t.Fatalf("unexpected source activity bytes=%d waiting=%d stopped=%t expired=%t", body.read.Load(), waiting.read.Load(), body.stopped.Load(), body.expired.Load())
		}
		s.checkCounts(ctx, wantSends, 0)
		s.history(ctx, wantSends)
	})
	fmt.Fprintf(&s.report, "active_code=%s final_bytes=%d waiting_bytes=%d cancelled_read=%t sends=%d success_receipts=1\n",
		code, body.read.Load(), waiting.read.Load(), body.stopped.Load(), wantSends)
}

func (s *revocationSide) withdraw(ctx context.Context) {
	t := s.t
	switch s.fault {
	case "revoke", "receiver-revoke", "unpair":
		d, err := s.e.GetDevice(ctx, s.peer)
		if err != nil || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != api.LANInstance {
			t.Fatal("expected one authorized LAN binding")
		}
		b := d.Bindings[0]
		if s.fault == "unpair" {
			err = s.e.UnpairDevice(ctx, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision})
		} else {
			err = s.e.RemoveBinding(ctx, api.BindingRequest{ID: b.ID, ExpectedRevision: b.Revision})
		}
		if err != nil {
			t.Fatal("revoke the active LAN grant")
		}
		devices, err := s.e.ListDevices(ctx)
		if err != nil {
			t.Fatal("read device grants after revocation")
		}
		for _, device := range devices {
			if device.ID == s.peer && (len(device.Bindings) != 0 || s.fault == "unpair" && device.Trust == api.DeviceTrustTrusted) {
				t.Fatal("revoked device retained authorization")
			}
		}
	case "pause-sync", "receiver-pause", "receiver-files-off":
		st, err := s.e.GetState(ctx)
		if err != nil || !st.Settings.Value.Sync.Enabled || !st.Settings.Value.Sync.Files {
			t.Fatal("expected enabled file sync before intervention")
		}
		settings := st.Settings.Value
		if s.fault == "receiver-files-off" {
			settings.Sync.Files = false
		} else {
			settings.Sync.Enabled = false
		}
		next, err := s.e.UpdateSettings(ctx, engine.UpdateSettingsRequest{ExpectedRevision: st.Settings.Revision, Value: settings})
		if err != nil || next.Value.Sync != settings.Sync {
			t.Fatal("withdraw sync permission while pulling")
		}
	}
}

func (s *revocationSide) target(ctx context.Context, sub engine.SubmissionResult) engine.TargetStatus {
	op, err := s.e.GetOperation(ctx, sub.OperationID)
	if err != nil || op.Kind != api.OperationSend || op.HistoryID != sub.HistoryID || len(op.Targets) != 1 {
		s.t.Fatal("expected one target on the original send")
	}
	target := op.Targets[0]
	if target.TargetID != s.peer || target.BackendID != api.LANInstance || target.TargetKind != api.TargetDevice ||
		target.TransportRoute != "" && target.TransportRoute != api.RouteLANDirect {
		s.t.Fatal("unexpected transfer target or route")
	}
	return target
}

// The final operation can precede its durable history summary.
func (s *revocationSide) settled(ctx context.Context, sub engine.SubmissionResult, success bool) api.Code {
	var code api.Code
	s.wait(ctx, "terminal send and history", func() bool {
		dst := s.target(ctx, sub)
		if dst.State == api.TargetQueued || dst.State == api.TargetSending {
			return false
		}
		want := api.HistorySyncFailed
		if success {
			want = api.HistorySyncSent
			if dst.State != api.TargetSent || dst.ReceiptStage != api.ReceiptStageRemoteReceived || dst.TransportRoute != api.RouteLANDirect || dst.Error != nil {
				s.t.Fatal("missing authenticated control receipt")
			}
		} else {
			if dst.State != api.TargetFailed || dst.ReceiptStage != "" || dst.Error == nil {
				s.t.Fatalf("interrupted target state=%s receipt=%s", dst.State, dst.ReceiptStage)
			}
			code = dst.Error.Code
		}
		item, err := s.e.GetItem(ctx, sub.HistoryID)
		if err != nil || len(item.SyncTargets) > 1 || !success && item.SyncState == api.HistorySyncSent {
			s.t.Fatal("lost or incorrectly confirmed history entry")
		}
		if item.SyncState != want || len(item.SyncTargets) == 0 {
			return false
		}
		p := item.SyncTargets[0]
		if p.BackendID != dst.BackendID || p.TargetID != s.peer || p.State != dst.State || p.ErrorCode != code ||
			p.ReceiptStage != dst.ReceiptStage || p.TransportRoute != dst.TransportRoute {
			s.t.Fatal("terminal target disagrees with history")
		}
		return true
	})
	return code
}

func (s *revocationSide) receive(ctx context.Context, exchange func(string, string) string) {
	t := s.t
	exchange("committed", "1")
	revision := s.checkCounts(ctx, 0, 1)
	guard := s.history(ctx, 1)[0]
	if guard.Origin.Kind != api.OriginKindRemoteDevice || string(guard.Origin.DeviceID) != s.peer || guard.TotalBytes != 1024 {
		t.Fatal("expected the committed control in remote history")
	}
	root := s.inbox
	original, err := os.Lstat(filepath.Join(root, revocationControl))
	if err != nil || !original.Mode().IsRegular() {
		t.Fatal("missing completed user file")
	}
	s.checkInbox(root, original, nil)
	exchange("guarded", "1")
	exchange("pulling", "1")
	var receive api.OperationID
	s.wait(ctx, "verified first batch member", func() bool {
		ops, err := s.e.ListOperations(ctx)
		if err != nil {
			t.Fatal("read incoming operations")
		}
		for _, op := range ops {
			r := op.Receive
			if r == nil || r.State != api.ReceiveReceiving {
				continue
			}
			if r.BackendID != api.LANInstance || string(r.PeerID) != s.peer || r.TransportRoute != api.RouteLANDirect ||
				r.FileCount != 2 || r.Progress.TotalBytes != revocationPrefix+revocationBody {
				t.Fatal("unexpected active receive")
			}
			receive = op.ID
			return r.Progress.BytesReceived == revocationPrefix
		}
		return false
	})
	stage := s.heldStage()
	s.checkInbox(root, original, stage)
	fmt.Fprintf(&s.report, "verified_before=%d\n", revocationPrefix)
	exchange("armed", "1")
	switch s.fault {
	case "cancel-queued":
		// The sender has already confirmed the pending cancellation and
		// checked that the first pull is still active.
		if s.e.DiscardReceive(ctx, receive) != nil {
			t.Fatal("discard the active receive")
		}
	case "receiver-revoke", "receiver-pause", "receiver-files-off":
		s.withdraw(ctx)
	case "replace-inbox":
		root = filepath.Join(t.TempDir(), "original")
		if os.Rename(s.inbox, root) != nil || os.Mkdir(s.inbox, 0o700) != nil {
			t.Fatal("replace the destination during the admitted pull")
		}
	}
	exchange("intervened", "1")
	s.wait(ctx, "receive cancellation", func() bool {
		op, err := s.e.GetOperation(ctx, receive)
		if err != nil || op.Receive == nil {
			t.Fatal("lost the admitted receive")
		}
		if !op.Done() {
			return false
		}
		want := api.ReceiveFailed
		if s.fault == "cancel-queued" {
			want = api.ReceiveDiscarded
		}
		r := op.Receive
		if r.State != want || s.fault == "replace-inbox" && r.Progress.BytesReceived != r.Progress.TotalBytes {
			t.Fatalf("unexpected receive state=%s verified=%d", r.State, r.Progress.BytesReceived)
		}
		fmt.Fprintf(&s.report, "receive=%s verified_after=%d\n", r.State, r.Progress.BytesReceived)
		return true
	})
	exchange("settled", "1")
	s.observe(ctx, func() {
		if s.checkCounts(ctx, 0, 2) != revision {
			t.Fatal("receiver history changed during the interrupted transfer")
		}
		if item := s.history(ctx, 1)[0]; item.ID != guard.ID || item.Revision != guard.Revision {
			t.Fatal("failed transfer changed the previous history record")
		}
		s.checkInbox(root, original, stage)
	})
	if s.e.DeleteItem(ctx, api.DeleteItemRequest{ID: guard.ID, ExpectedRevision: guard.Revision}) != nil {
		t.Fatal("delete the completed control history")
	}
	s.history(ctx, 0)
	s.checkInbox(root, original, stage)
	fmt.Fprintln(&s.report, "new_publications=0 new_commits=0 retained_after_delete=true")
}

// A failed transfer may retain its own private checkpoint. Pin the directory
// observed during the pull so an arbitrary hidden output cannot pass.
func (s *revocationSide) heldStage() os.FileInfo {
	entries, err := os.ReadDir(s.inbox)
	if err != nil || len(entries) != 2 {
		s.t.Fatal("expected only the control file and one private stage")
	}
	for _, entry := range entries {
		if nearbyOwnedStage(s.inbox, entry) {
			if info, err := entry.Info(); err == nil {
				return info
			}
		}
	}
	s.t.Fatal("missing private stage during the pull")
	return nil
}

func (s *revocationSide) checkInbox(root string, original, stage os.FileInfo) {
	t := s.t
	if root != s.inbox {
		if entries, err := os.ReadDir(s.inbox); err != nil || len(entries) != 0 {
			t.Fatal("replacement destination received output")
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || s.adoptions.Load() != 1 {
		t.Fatal("inbox unavailable or unexpected adoption")
	}
	for _, entry := range entries {
		if entry.Name() == revocationControl {
			continue
		}
		info, err := entry.Info()
		if err != nil || stage == nil || entry.Name() != stage.Name() || !os.SameFile(stage, info) || !nearbyOwnedStage(root, entry) {
			t.Fatal("unexpected publication in the original inbox")
		}
	}
	path := filepath.Join(root, revocationControl)
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(original, now) {
		t.Fatal("previously completed user file was removed or replaced")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, nearbyPayload(revocationControl, 1024)) {
		t.Fatal("previously completed user file was modified")
	}
}

func (s *revocationSide) history(ctx context.Context, want int) []api.HistoryItem {
	page, err := s.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 4})
	if err != nil || page.NextCursor != "" || len(page.Items) != want {
		s.t.Fatalf("history count=%d want=%d", len(page.Items), want)
	}
	return page.Items
}

func (s *revocationSide) checkCounts(ctx context.Context, wantSends, wantReceives int) uint64 {
	st, err := s.e.GetState(ctx)
	if err != nil || len(st.Received) != 0 {
		s.t.Fatal("expected no ordinary clipboard receipts")
	}
	var sends, receives, successes int
	for _, op := range st.Operations {
		switch op.Kind {
		case api.OperationSend:
			sends++
			if !op.Done() || len(op.Targets) != 1 {
				s.t.Fatal("unexpected pending or multi-target send")
			}
			dst := op.Targets[0]
			if dst.ReceiptStage == api.ReceiptStageRemoteReceived && op.Outcome == api.OutcomeSuccess {
				successes++
			} else if op.Outcome != api.OutcomeFailed || dst.ReceiptStage != "" {
				s.t.Fatal("unexpected receipt or terminal outcome")
			}
		case api.OperationReceive:
			receives++
			if !op.Done() || op.Receive == nil {
				s.t.Fatal("unexpected pending receive")
			}
			if op.Receive.State == api.ReceiveCommitted {
				successes++
			}
		}
	}
	if sends != wantSends || receives != wantReceives || successes != 1 {
		s.t.Fatalf("sends=%d receives=%d successful_transfers=%d", sends, receives, successes)
	}
	return st.HistoryRevision
}

func (s *revocationSide) wait(ctx context.Context, stage string, ready func() bool) {
	s.t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for !ready() {
		select {
		case <-deadline.Done():
			s.t.Fatalf("timeout waiting for %s", stage)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s *revocationSide) observe(ctx context.Context, check func()) {
	until := time.Now().Add(revocationWindow)
	for {
		check()
		if !time.Now().Before(until) {
			return
		}
		select {
		case <-ctx.Done():
			s.t.Fatal("duplicate observation interrupted")
		case <-time.After(100 * time.Millisecond):
		}
	}
}
