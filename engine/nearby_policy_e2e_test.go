package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/localcontent"
)

type nearbyPolicyCase struct {
	name, action                string
	limit, size                 int64
	receiverLimit               *int64
	want                        string
	tree, autoTrees, manualOnly bool
	disable                     string
}

// UNIC_LAN_E2E=1 UNIC_NEARBY_POLICY_E2E=1 go test -count=1 -parallel=2 -artifacts -v ./engine -run '^TestNearbyFilePolicyEndToEnd$'
// Add UNIC_NEARBY_POLICY_LARGE=1 for the 100 MiB boundary. Select a single
// group per fresh split-role fixture. Each round sends from the initiator.
func TestNearbyFilePolicyEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_POLICY_E2E") != "1" {
		t.Skip("requires UNIC_LAN_E2E=1 and UNIC_NEARBY_POLICY_E2E=1")
	}
	used := false
	run := func(name string, cases ...nearbyPolicyCase) {
		t.Run(name, func(t *testing.T) {
			if os.Getenv("UNIC_NEARBY_ROLE") != "" && used {
				t.Fatal("select one policy group per split-role fixture")
			}
			used = true
			testNearbyPair(t, func(t *testing.T, opts *engine.Options) nearbyExercise {
				return setupNearbyFilePolicy(t, opts, cases)
			})
		})
	}
	run("automatic",
		nearbyPolicyCase{name: "auto-off", action: "copy", limit: 64, size: 64, manualOnly: true, want: "local"},
		nearbyPolicyCase{name: "auto-equal", action: "copy", limit: 64, size: 64, want: "ordinary"},
		nearbyPolicyCase{name: "auto-over", action: "copy", limit: 64, size: 65, want: "blocked"},
		nearbyPolicyCase{name: "zero-auto-empty", action: "copy", want: "blocked"},
		nearbyPolicyCase{name: "zero-auto-byte", action: "copy", size: 1, want: "blocked"},
	)
	run("directories",
		nearbyPolicyCase{name: "tree-off", action: "copy", limit: 64, size: 64, tree: true, want: "local"},
		nearbyPolicyCase{name: "tree-equal", action: "copy", limit: 64, size: 64, tree: true, autoTrees: true, want: "ordinary"},
		nearbyPolicyCase{name: "tree-over", action: "copy", limit: 64, size: 65, tree: true, autoTrees: true, want: "blocked"},
		nearbyPolicyCase{name: "zero-auto-tree", action: "copy", tree: true, autoTrees: true, want: "blocked"},
	)
	run("selection",
		nearbyPolicyCase{name: "unnamed-over", action: "unnamed", limit: 64, size: 65, want: "limit"},
		nearbyPolicyCase{name: "manual-equal", action: "send", limit: 64, size: 64, manualOnly: true, want: "ordinary"},
		nearbyPolicyCase{name: "invalid-targets", action: "invalid", limit: 64, size: 65, want: "local"},
	)
	run("asymmetric",
		nearbyPolicyCase{name: "history-above-receiver", action: "history", limit: 100 << 20, receiverLimit: new(int64(1 << 20)), size: 5<<20 + 3, manualOnly: true, want: "ordinary"},
		nearbyPolicyCase{name: "zero-receiver", action: "send", limit: 64, receiverLimit: new(int64), size: 64, want: "ordinary"},
		nearbyPolicyCase{name: "zero-receiver-directory", action: "copy", limit: 64, receiverLimit: new(int64), size: 64, tree: true, autoTrees: true, want: "ordinary"},
		nearbyPolicyCase{name: "zero-receiver-empty-directory", action: "copy", limit: 64, receiverLimit: new(int64), tree: true, autoTrees: true, want: "ordinary"},
	)
	run("history",
		nearbyPolicyCase{name: "history-equal", action: "history", limit: 64, size: 64, manualOnly: true, want: "ordinary"},
		nearbyPolicyCase{name: "history-over", action: "history", limit: 64, size: 65, manualOnly: true, want: "inbox"},
	)
	run("explicit",
		nearbyPolicyCase{name: "manual-over", action: "send", limit: 64, size: 65, want: "inbox"},
		nearbyPolicyCase{name: "zero-manual-empty", action: "send", want: "inbox"},
		nearbyPolicyCase{name: "zero-manual-byte", action: "send", size: 1, want: "inbox"},
		nearbyPolicyCase{name: "zero-manual-tree", action: "send", tree: true, want: "inbox"},
	)
	run("sender",
		nearbyPolicyCase{name: "sender-files", action: "send", limit: 64, size: 65, disable: "sender-files", want: "denied"},
		nearbyPolicyCase{name: "sync-off", action: "send", limit: 64, size: 65, disable: "sync", want: "disabled"},
		nearbyPolicyCase{name: "lan-off", action: "send", limit: 64, size: 65, disable: "lan", want: "no-backend"},
	)
	run("receiver", nearbyPolicyCase{name: "receiver-files", action: "send", limit: 64, size: 65, disable: "receiver-files", want: "denied"})
	run("direction", nearbyPolicyCase{name: "receiver-direction", action: "send", limit: 64, size: 65, disable: "direction", want: "denied"})
	run("offline", nearbyPolicyCase{name: "receiver-offline", action: "send", limit: 64, size: 65, disable: "receiver-lan", want: "unreachable"})
	if os.Getenv("UNIC_NEARBY_POLICY_LARGE") == "1" {
		limit := engine.DefaultSettings().Sync.CrossNetworkFileMaxBytes
		if limit != 100<<20 {
			t.Fatal("unexpected default file limit")
		}
		run("default",
			nearbyPolicyCase{name: "default-auto-equal", action: "copy", limit: limit, size: limit, want: "ordinary"},
			nearbyPolicyCase{name: "default-auto-over", action: "copy", limit: limit, size: limit + 1, want: "blocked"},
			nearbyPolicyCase{name: "default-manual-equal", action: "send", limit: limit, size: limit, want: "ordinary"},
			nearbyPolicyCase{name: "default-manual-over", action: "send", limit: limit, size: limit + 1, want: "inbox"},
		)
	} else {
		t.Run("default", func(t *testing.T) { t.Skip("100 MiB cases require UNIC_NEARBY_POLICY_LARGE=1") })
	}
}

func setupNearbyFilePolicy(t *testing.T, opts *engine.Options, cases []nearbyPolicyCase) nearbyExercise {
	inbox := configureNearbyInbox(t, opts)
	opts.HostCapabilities.ReadFiles, opts.HostCapabilities.WriteFiles = true, true
	opts.Audit = &api.AuditOptions{Enabled: true}
	var read, starts, adopted atomic.Int64
	opts.Diagnostics = func(_ context.Context, r api.DiagnosticRecord) {
		if r.Stage == "send_queue" && r.Result == "started" {
			starts.Add(1)
		}
	}
	destination := opts.LANDirectDestination
	opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
		dest, err := destination()
		adopt := dest.Adopt
		dest.Adopt = func(path string, tree bool) (api.PersistentFileSource, error) {
			adopted.Add(1)
			return adopt(path, tree)
		}
		return dest, err
	}
	resolve := opts.ResolveFileRef
	opts.ResolveFileRef = func(ref string) api.FileSource {
		source := resolve(ref)
		if file, ok := source.(localcontent.PathSource); ok {
			return nearbyPolicySource{file, &read}
		}
		return source
	}
	return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
		sender := role == initiator
		backends, err := e.ListSyncBackends(ctx)
		if err != nil || len(backends) != 0 {
			t.Fatal("expected no plugin backend")
		}
		var evidence strings.Builder
		defer func() {
			fmt.Fprintf(&evidence, "failed=%t\n", t.Failed())
			if dir := t.ArtifactDir(); dir != "" {
				if os.WriteFile(filepath.Join(dir, "file-policy.log"), []byte(evidence.String()), 0o600) != nil {
					t.Error("write policy evidence")
				}
			}
		}()
		var want nearbyPolicyCounts
		var sequence uint64 = 1
		for _, c := range cases {
			if !sender && c.receiverLimit != nil {
				c.limit = *c.receiverLimit
			}
			header := fmt.Sprintf("case=%s role=%s initiator=%s limit=%d bytes=%d window_ms=1000", c.name, role, initiator, c.limit, c.size)
			t.Log(header)
			fmt.Fprintln(&evidence, header)
			c.configure(ctx, t, e, peer, sender)
			before := nearbyPolicySnapshot(ctx, t, e, inbox, peer)
			if before != want {
				t.Fatalf("unexpected initial counts=%+v want=%+v", before, want)
			}
			exchange("ready-"+c.name, "1")
			if sender && (c.disable == "direction" || c.disable == "receiver-lan") {
				c.waitBinding(ctx, t, e, peer)
			}
			initialBytes := read.Load()
			if sender {
				if c.action == "copy" {
					sequence++
				}
				if c.submit(ctx, t, e, role, peer, sequence, &read) {
					want.sends++
				}
				want.history++
			} else if c.want == "ordinary" || c.want == "inbox" {
				want.history++
				want.commits++
				if c.want == "ordinary" {
					want.receipts++
				} else {
					want.roots += len(c.sizes())
				}
			}
			exchange("terminal-"+c.name, "1")
			// Observe both endpoints after the terminal result, before the next policy change.
			until := time.Now().Add(time.Second)
			for {
				got := nearbyPolicySnapshot(ctx, t, e, inbox, peer)
				if got != want || starts.Load() != int64(want.sends) || adopted.Load() != int64(want.roots) {
					t.Fatalf("case=%s counts=%+v queue_starts=%d adopted=%d want=%+v", c.name, got, starts.Load(), adopted.Load(), want)
				}
				if !time.Now().Before(until) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("policy observation interrupted")
				case <-time.After(100 * time.Millisecond):
				}
			}
			sourceBytes := read.Load() - initialBytes
			if sender && !c.tree {
				delivered := c.want == "ordinary" || c.want == "inbox"
				if !delivered && sourceBytes != 0 || delivered && sourceBytes < c.size {
					t.Fatalf("case=%s unexpected source bytes=%d", c.name, sourceBytes)
				}
			}
			if !sender && want.commits != before.commits {
				c.checkReceive(ctx, t, e, inbox, peer)
			}
			exchange("checked-"+c.name, "1")
			fmt.Fprintf(&evidence, "verified=%s queue_starts=%d commits=%d history=%d ordinary_receipts=%d adopted=%d",
				c.want, starts.Load()-int64(before.sends), want.commits-before.commits, want.history-before.history, want.receipts-before.receipts, adopted.Load()-int64(before.roots))
			if sender && !c.tree {
				fmt.Fprintf(&evidence, " source_bytes=%d", sourceBytes)
			}
			evidence.WriteByte('\n')
		}
	}
}

func (c nearbyPolicyCase) configure(ctx context.Context, t *testing.T, e *engine.Engine, peer string, sender bool) {
	t.Helper()
	st, err := e.GetState(ctx)
	if err != nil {
		t.Fatal("read settings")
	}
	settings := st.Settings.Value
	settings.Sync.CrossNetworkFileMaxBytes = c.limit
	settings.Sync.Automatic = !c.manualOnly
	settings.Sync.Directories.Automatic = c.autoTrees
	settings.Sync.Files = (sender && c.disable != "sender-files") || (!sender && c.disable != "receiver-files")
	settings.Sync.Enabled = !sender || c.disable != "sync"
	settings.Sync.LanDirect.Enabled = (sender && c.disable != "lan") || (!sender && c.disable != "receiver-lan")
	if settings.Sync != st.Settings.Value.Sync {
		_, err = e.UpdateSettings(ctx, engine.UpdateSettingsRequest{ExpectedRevision: st.Settings.Revision, Value: settings})
		if err != nil {
			t.Fatal("update policy")
		}
	}
	if !sender && c.disable == "direction" {
		d, err := e.GetDevice(ctx, peer)
		if err != nil || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != api.LANInstance {
			t.Fatal("expected one independent LAN binding")
		}
		b := d.Bindings[0]
		b.Policy.Files = api.SyncDirectionSendOnly
		updated, err := e.SetBindingPolicy(ctx, api.SetBindingPolicyRequest{ID: b.ID, ExpectedRevision: b.Revision, Policy: b.Policy})
		if err != nil || updated.Policy.Files != api.SyncDirectionSendOnly || !updated.SyncEnabled {
			t.Fatal("restrict LAN receive direction")
		}
	}
}

// A direction change may retire the socket. Require an authorized connection
// for a policy refusal and a retained offline grant for the unreachable case.
func (c nearbyPolicyCase) waitBinding(ctx context.Context, t *testing.T, e *engine.Engine, peer string) {
	t.Helper()
	want := api.Connected
	if c.disable == "receiver-lan" {
		want = api.Disconnected
	}
	// The independent session publishes its own binding transitions.
	// RefreshConnections probes installed peer plugins, absent in this fixture.
	for {
		device, err := e.GetDevice(ctx, peer)
		if err != nil || device.Trust != api.DeviceTrustTrusted || len(device.Bindings) != 1 {
			t.Fatal("expected one trusted peer binding")
		}
		b := device.Bindings[0]
		if b.InstanceID != api.LANInstance || b.State != api.BindingAuthorized || !b.SyncEnabled {
			t.Fatal("expected an authorized LAN-only target")
		}
		if b.Connection == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for binding state=%s", want)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Count both sequential and random reads. Opening a persistent reference to
// validate its size and version is not a body read.
type nearbyPolicySource struct {
	localcontent.PathSource
	read *atomic.Int64
}

type nearbyPolicyReader struct {
	io.ReaderAt
	read *atomic.Int64
}

func (r nearbyPolicyReader) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, offset)
	r.read.Add(int64(n))
	return n, err
}

func (s nearbyPolicySource) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	f, meta, err := s.PathSource.Open(ctx)
	if err != nil {
		return nil, meta, err
	}
	ra, ok := f.(io.ReaderAt)
	if !ok {
		_ = f.Close()
		return nil, meta, errors.New("policy source requires random access")
	}
	reader := nearbyPolicyReader{ra, s.read}
	return struct {
		*io.SectionReader
		io.Closer
	}{io.NewSectionReader(reader, 0, meta.Size), f}, meta, nil
}

// Split the batch so neither member exceeds the positive limit on its own.
func (c nearbyPolicyCase) sizes() []int64 {
	if c.tree || c.size < 2 {
		return []int64{c.size}
	}
	return []int64{c.size / 2, c.size - c.size/2}
}

func (c nearbyPolicyCase) input(t *testing.T, read *atomic.Int64) api.ContentInput {
	t.Helper()
	dir := t.TempDir()
	if c.tree {
		if c.size > 0 && os.WriteFile(filepath.Join(dir, "item"), make([]byte, c.size), 0o600) != nil {
			t.Fatal("create tree member")
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal("inspect tree")
		}
		return api.ContentInput{Files: []api.FileInput{{Name: c.name, MIME: directory.ReferenceMIME, Source: localcontent.NewDirectorySource(dir, info)}}}
	}
	var input api.ContentInput
	for i, n := range c.sizes() {
		name := fmt.Sprintf("%s-%d", c.name, i)
		path := filepath.Join(dir, name)
		if os.WriteFile(path, nil, 0o600) != nil || os.Truncate(path, n) != nil {
			t.Fatal("create persistent source")
		}
		src := nearbyPolicySource{localcontent.PathSource{Path: path}, read}
		input.Files = append(input.Files, api.FileInput{Name: name, Size: n, Source: src})
	}
	return input
}

// Both submission APIs must honor the selection with no plugin configured.
func (c nearbyPolicyCase) history(ctx context.Context, t *testing.T, e *engine.Engine, lease api.LeaseID, devices []api.DeviceID) engine.SubmissionResult {
	t.Helper()
	local, err := e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID("store-" + c.name), LeaseID: lease, LocalOnly: true})
	if err != nil || local.HistoryID == "" || local.SyncDisposition != api.SyncNotRequested || local.OperationID != "" {
		t.Fatal("store a local history item")
	}
	if c.action == "invalid" {
		for _, selection := range []struct {
			name     string
			devices  []api.DeviceID
			backends []api.PluginID
		}{
			{"empty-devices", []api.DeviceID{}, nil},
			{"duplicate-device", []api.DeviceID{devices[0], devices[0]}, nil},
			{"unknown-device", []api.DeviceID{devices[0], "not-paired"}, nil},
			{"empty-backends", devices, []api.PluginID{}},
			{"missing-backend", devices, []api.PluginID{api.BackendTailcat}},
			{"binding-as-backend", devices, []api.PluginID{api.LANInstance}},
		} {
			rejected := func(result engine.SubmissionResult, err error) {
				t.Helper()
				if sdk, ok := errors.AsType[*engine.Error](err); !ok || sdk.Code != api.CodeInvalidArgument || result.OperationID != "" {
					t.Fatalf("selection=%s expected invalid_argument without dispatch", selection.name)
				}
			}
			rejected(e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID("new-" + selection.name), LeaseID: lease, DeviceIDs: selection.devices, BackendIDs: selection.backends}))
			rejected(e.SendHistory(ctx, api.SendHistoryRequest{RequestID: api.RequestID("old-" + selection.name), HistoryID: local.HistoryID, DeviceIDs: selection.devices, BackendIDs: selection.backends}))
		}
	}
	if e.ReleaseContent(ctx, lease) != nil {
		t.Fatal("release original content")
	}
	if c.action == "invalid" {
		return local
	}
	req := api.SendHistoryRequest{RequestID: api.RequestID("resend-" + c.name), HistoryID: local.HistoryID, DeviceIDs: devices}
	result, err := e.SendHistory(ctx, req)
	if err != nil || result.HistoryID != local.HistoryID || result.OperationID == "" {
		t.Fatal("send from the original history item")
	}
	replay, err := e.SendHistory(ctx, req)
	if err != nil || replay.HistoryID != local.HistoryID || replay.OperationID != result.OperationID {
		t.Fatal("duplicate history request changed the send")
	}
	return result
}

func (c nearbyPolicyCase) submit(ctx context.Context, t *testing.T, e *engine.Engine, role, peer string, sequence uint64, read *atomic.Int64) bool {
	t.Helper()
	h, err := e.ImportContent(ctx, c.input(t, read))
	if err != nil {
		t.Fatal("import policy fixture")
	}
	devices := []api.DeviceID{api.DeviceID(peer)}
	var result engine.SubmissionResult
	switch c.action {
	case "copy":
		o := api.Observation{Epoch: role, Sequence: sequence, Mode: api.ObserveChange, CopyID: c.name, LeaseID: h.LeaseID}
		first, err := e.ObserveClipboard(ctx, o)
		if releaseErr := e.ReleaseContent(ctx, h.LeaseID); err != nil || releaseErr != nil {
			t.Fatal("observe file copy")
		}
		// A replay after lease release joins pending directory preparation.
		got, err := e.ObserveClipboard(ctx, o)
		if err != nil || got.HistoryID == "" || first.Disposition != api.DispPreparing && first != got {
			t.Fatal("copy replay lost its original result")
		}
		if c.want == "blocked" || c.want == "local" {
			if got.OperationID != "" || got.Disposition != api.DispDisabled {
				t.Fatalf("unexpected automatic dispatch: disposition=%s", got.Disposition)
			}
			if c.want == "blocked" {
				if e.FlushAudit(ctx) != nil {
					t.Fatal("flush blocked copy audit")
				}
				traces, err := e.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(got.HistoryID), ReasonCode: "large_file_auto_sync_blocked"})
				if err != nil || len(traces.Traces) != 1 {
					t.Fatal("missing batch limit rejection for the local copy")
				}
			}
			return false
		}
		if got.Disposition != api.DispSubmitted {
			t.Fatalf("expected automatic dispatch: disposition=%s", got.Disposition)
		}
		return c.waitTarget(ctx, t, e, peer, got.HistoryID, got.OperationID)
	case "history", "invalid":
		result = c.history(ctx, t, e, h.LeaseID, devices)
		if c.action == "invalid" {
			return false
		}
	case "send", "unnamed":
		if c.action == "unnamed" {
			devices = nil
		}
		result, err = e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(c.name), LeaseID: h.LeaseID, DeviceIDs: devices})
		if releaseErr := e.ReleaseContent(ctx, h.LeaseID); err != nil || releaseErr != nil {
			t.Fatal("commit policy fixture")
		}
	}
	if result.Phase != api.SubmissionCommitted || result.HistoryID == "" {
		t.Fatal("submission did not retain local history")
	}
	if result.OperationID == "" {
		switch c.want {
		case "limit":
			if result.SyncDisposition == api.SyncFailed && result.SyncError != nil && result.SyncError.Code == api.CodeLimitExceeded {
				return false
			}
		case "disabled":
			if result.SyncDisposition == api.SyncDisabled {
				return false
			}
		case "no-backend":
			if result.SyncDisposition == api.SyncNoBackend {
				return false
			}
		case "denied":
			if c.disable == "sender-files" && (result.SyncDisposition == api.SyncPolicyFilter || result.SyncDisposition == api.SyncDisabled) {
				return false
			}
		}
		if result.SyncError != nil {
			t.Fatalf("unexpected sync rejection: code=%s", result.SyncError.Code)
		}
		t.Fatalf("unexpected disposition=%s", result.SyncDisposition)
	}
	if result.SyncDisposition != api.SyncQueued || result.SyncError != nil {
		t.Fatal("inconsistent queued operation")
	}
	return c.waitTarget(ctx, t, e, peer, result.HistoryID, result.OperationID)
}

func (c nearbyPolicyCase) waitTarget(ctx context.Context, t *testing.T, e *engine.Engine, peer string, id api.HistoryID, opID api.OperationID) bool {
	t.Helper()
	for {
		op, err := e.GetOperation(ctx, opID)
		if err != nil || op.Kind != api.OperationSend || op.HistoryID != id {
			t.Fatal("missing send for the committed history item")
		}
		if op.Done() {
			if len(op.Targets) != 1 {
				t.Fatalf("targets=%d want=1", len(op.Targets))
			}
			dst := op.Targets[0]
			if dst.TargetKind != api.TargetDevice || dst.TargetID != peer || dst.BackendID != api.LANInstance || dst.TransportRoute != api.RouteLANDirect {
				t.Fatal("expected the named LAN-only target")
			}
			switch c.want {
			case "denied", "unreachable":
				code := api.CodeSyncDisabled
				if c.want == "unreachable" {
					code = api.CodeLANUnreachable
				}
				if op.Outcome != api.OutcomeFailed || dst.State != api.TargetFailed || dst.Error == nil || dst.ReceiptStage != "" {
					t.Fatal("expected failure without a receipt")
				}
				if dst.Error.Code != code {
					t.Fatalf("rejection code=%s want=%s", dst.Error.Code, code)
				}
			case "ordinary", "inbox":
				if op.Outcome != api.OutcomeSuccess || dst.State != api.TargetSent || dst.ReceiptStage != api.ReceiptStageRemoteReceived {
					if dst.Error != nil {
						t.Fatalf("send failed: code=%s", dst.Error.Code)
					}
					t.Fatal("missing authenticated receipt")
				}
			default:
				t.Fatal("unexpected send operation")
			}
			item, err := e.GetItem(ctx, id)
			if err != nil || len(item.SyncTargets) > 1 {
				t.Fatal("missing or duplicated history target")
			}
			if len(item.SyncTargets) == 1 {
				s := item.SyncTargets[0]
				if s.TargetKind == api.TargetDevice && s.TargetID == peer && s.BackendID == dst.BackendID && s.TransportRoute == dst.TransportRoute && s.State == dst.State && s.ReceiptStage == dst.ReceiptStage {
					return true
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("timeout waiting for terminal target and history")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

type nearbyPolicyCounts struct {
	sends, commits, history, receipts, roots int
}

func nearbyPolicySnapshot(ctx context.Context, t *testing.T, e *engine.Engine, inbox, peer string) nearbyPolicyCounts {
	t.Helper()
	st, err := e.GetState(ctx)
	if err != nil {
		t.Fatal("read policy state")
	}
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
	if err != nil || page.NextCursor != "" {
		t.Fatal("read complete history")
	}
	entries, err := os.ReadDir(inbox)
	if err != nil {
		t.Fatal("read isolated inbox")
	}
	counts := nearbyPolicyCounts{history: len(page.Items), receipts: len(st.Received), roots: len(entries)}
	for _, op := range st.Operations {
		switch op.Kind {
		case api.OperationSend:
			counts.sends++
		case api.OperationReceive:
			r := op.Receive
			if r == nil || r.State != api.ReceiveCommitted || string(r.PeerID) != peer || r.BackendID != api.LANInstance || r.TransportRoute != api.RouteLANDirect {
				t.Fatal("unexpected receive admission or route")
			}
			counts.commits++
		}
	}
	return counts
}

func (c nearbyPolicyCase) checkReceive(ctx context.Context, t *testing.T, e *engine.Engine, inbox, peer string) {
	t.Helper()
	page, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatal("read received history")
	}
	item := page.Items[0]
	if item.Origin.Kind != api.OriginKindRemoteDevice || string(item.Origin.DeviceID) != peer {
		t.Fatal("unexpected history origin")
	}
	if c.want == "ordinary" {
		rows, err := e.ListReceived(ctx)
		intent := "explicit"
		if c.action == "copy" {
			intent = "automatic"
		}
		if err != nil || len(rows) == 0 || rows[0].HistoryID != item.ID || string(rows[0].PeerID) != peer || rows[0].SendSeq == 0 || rows[0].SendIntent != intent {
			t.Fatal("missing sequenced ordinary receipt")
		}
		var size int64
		for _, p := range rows[0].Content.Parts {
			if p.Kind == api.PartFile {
				size += p.Size
			}
		}
		if size != c.size || (c.tree && item.Kind != api.HistoryDirectory) {
			t.Fatal("ordinary batch or directory mismatch")
		}
		return
	}
	if c.tree {
		entries, err := os.ReadDir(filepath.Join(inbox, c.name))
		if err != nil || len(entries) != 0 || item.Kind != api.HistoryDirectoryReference {
			t.Fatal("missing empty directory")
		}
		return
	}
	for i, size := range c.sizes() {
		st, err := os.Lstat(filepath.Join(inbox, fmt.Sprintf("%s-%d", c.name, i)))
		if err != nil || !st.Mode().IsRegular() || st.Size() != size {
			t.Fatal("missing or incorrect published file")
		}
	}
}
