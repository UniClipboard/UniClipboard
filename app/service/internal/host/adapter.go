package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const adapterTTL = 10 * time.Second

type adapterState struct {
	mu                   sync.Mutex
	n                    *Node
	session              string
	launchID             string
	lastStartup          string
	until                time.Time
	leases               map[engine.LeaseID]bool
	leaseContent         map[engine.LeaseID]engine.ContentID
	ticket               engine.ApplyToken
	commands             chan api.DesktopCommand
	waiting              map[string]chan api.DesktopResult
	ready                bool
	baseline             bool
	obsEpoch             string
	lastEngineSeq        uint64
	seqOffset            uint64
	lastObservedContent  engine.ContentID
	lastPanelPreContent  engine.ContentID
	lastPanelPostContent engine.ContentID
	panelCommitSeq       uint64
	panelTx              *panelApplyTx
	panelHeldLease       engine.LeaseID
	panelHeldToken       engine.ApplyToken
	panelHeldPaths       []string
	panelHeldEpoch       string
	panelHeldSeq         uint64
	panelHeldSeen        bool
	panelRestores        map[string]*panelRestoreRecord
	slotChanged          chan struct{}
	readers              map[*engine.ContentReader]context.CancelFunc
	gate                 chan struct{}
}

func (a *adapterState) init(n *Node) {
	a.n = n
	a.readers = map[*engine.ContentReader]context.CancelFunc{}
	a.gate = make(chan struct{}, 8)
	a.commands = make(chan api.DesktopCommand, 16)
	a.waiting = map[string]chan api.DesktopResult{}
	a.leases = map[engine.LeaseID]bool{}
	a.leaseContent = map[engine.LeaseID]engine.ContentID{}
	a.panelRestores = map[string]*panelRestoreRecord{}
	a.slotChanged = make(chan struct{})
}

func (a *adapterState) notifySlotLocked() {
	if a.slotChanged != nil {
		close(a.slotChanged)
	}
	a.slotChanged = make(chan struct{})
}

func adapterError(code engine.Code) *engine.Error {
	return &engine.Error{Code: code, Message: "desktop adapter request failed"}
}
func (a *adapterState) resetLocked() {
	if a.session == "" {
		return
	}
	hadPanel := a.panelTx != nil
	if hadPanel && a.panelTx.withObserver {
		a.abortPanelTxLocked("unavailable")
		hadPanel = false
	}
	if !hadPanel {
		_ = a.n.e.UpdateHostCapabilities(context.Background(), engine.HostCapabilities{Observe: engine.AbilityUnavailable, Apply: engine.AbilityUnavailable})
	}
	if a.ticket != "" {
		_ = a.n.e.ReportApplyResult(context.Background(), engine.ApplyResult{Token: a.ticket, Outcome: engine.ApplyOutcomeFailed, ErrorCode: "unavailable"})
	}
	for r, cancel := range a.readers {
		cancel()
		_ = r.Close()
		delete(a.readers, r)
	}
	for l := range a.leases {
		_ = a.n.e.ReleaseContent(context.Background(), l)
	}
	for id, ch := range a.waiting {
		ch <- api.DesktopResult{ID: id, Error: adapterError(engine.CodeUnavailable)}
	}
	a.session = ""
	a.launchID = ""
	a.ready = false
	a.baseline = false
	a.ticket = ""
	if !hadPanel {
		a.obsEpoch = ""
		a.lastEngineSeq = 0
		a.lastObservedContent = ""
	}
	a.seqOffset = 0
	a.leases = map[engine.LeaseID]bool{}
	a.leaseContent = map[engine.LeaseID]engine.ContentID{}
	a.waiting = map[string]chan api.DesktopResult{}
	a.commands = make(chan api.DesktopCommand, 16)
	a.notifySlotLocked()
	a.n.hub.emit(api.Event{Kind: "capabilities"})
}
func (a *adapterState) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetLocked()
	a.abortPanelTxLocked("unavailable")
	a.releasePanelHeldLocked()
}
func (a *adapterState) watch(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.mu.Lock()
			if a.session != "" && time.Now().After(a.until) {
				a.resetLocked()
			}
			a.expirePanelTxLocked(time.Now())
			a.mu.Unlock()
		}
	}
}
func (a *adapterState) validLocked(session string) bool {
	if a.session != "" && time.Now().After(a.until) {
		a.resetLocked()
	}
	return a.session != "" && a.session == session
}
func (a *adapterState) command(ctx context.Context, c api.DesktopCommand) (api.DesktopResult, error) {
	a.mu.Lock()
	if !a.validLocked(a.session) || !a.ready {
		a.mu.Unlock()
		return api.DesktopResult{}, adapterError(engine.CodeUnavailable)
	}
	if len(a.waiting) >= 16 {
		a.mu.Unlock()
		return api.DesktopResult{}, adapterError(engine.CodeResourceExhausted)
	}
	c.ID = randomID()
	ch := make(chan api.DesktopResult, 1)
	a.waiting[c.ID] = ch
	select {
	case a.commands <- c:
	default:
		delete(a.waiting, c.ID)
		a.mu.Unlock()
		return api.DesktopResult{}, adapterError(engine.CodeResourceExhausted)
	}
	a.mu.Unlock()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	defer func() { a.mu.Lock(); delete(a.waiting, c.ID); a.mu.Unlock() }()
	select {
	case out := <-ch:
		if out.Error != nil {
			return out, out.Error
		}
		return out, nil
	case <-ctx.Done():
		return api.DesktopResult{}, adapterError(engine.CodeTimeout)
	case <-timer.C:
		return api.DesktopResult{}, adapterError(engine.CodeTimeout)
	}
}
func (n *Node) AdapterCall(ctx context.Context, in api.AdapterRequest) api.AdapterReply {
	a := &n.adapter
	ctx, finish, ok := a.startCall(ctx)
	if !ok {
		return api.AdapterReply{Error: adapterError(engine.CodeResourceExhausted)}
	}
	defer finish()
	var out any
	var err error
	decode := func(v any) bool {
		if json.Unmarshal(in.Value, v) != nil {
			err = adapterError(engine.CodeInvalidArgument)
			return false
		}
		return true
	}
	if in.Method == "register" {
		var registration api.AdapterRegistration
		if len(in.Value) > 0 && !decode(&registration) {
			return api.AdapterReply{Error: adapterError(engine.CodeInvalidArgument)}
		}
		key := registration.LaunchID
		if key != "" && (len(key) != 16 || strings.Trim(key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "") {
			return api.AdapterReply{Error: adapterError(engine.CodeInvalidArgument)}
		}
		if a.session != "" && time.Now().After(a.until) {
			a.resetLocked()
		}
		if a.session != "" {
			err = adapterError(engine.CodeInUse)
		} else {
			a.session = randomID()
			a.launchID = key
			a.until = time.Now().Add(adapterTTL)
			out = a.session
		}
	} else if !a.validLocked(in.Session) {
		err = adapterError(engine.CodeResourceExpired)
	} else {
		waitedPanelApplied := false
		switch in.Method {
		case "capabilities", "observe", "external-observe", "apply", "apply-history", "reconcile":
			hadPanel := a.panelTx != nil
			beforeCommits := a.panelCommitSeq
			if werr := a.waitPanelClearLocked(ctx); werr != nil {
				err = werr
				break
			}
			waitedPanelApplied = hadPanel && a.panelCommitSeq > beforeCommits
			if !a.validLocked(in.Session) {
				err = adapterError(engine.CodeResourceExpired)
				break
			}
		}
		if err != nil {
			goto replyOut
		}
		switch in.Method {
		case "activity":
			var ev api.Event
			if decode(&ev) {
				if ev.Kind != "sent" || (ev.Info != "text" && ev.Info != "image" && ev.Info != "1 file" && !validFileSummary(ev.Info)) {
					err = adapterError(engine.CodeInvalidArgument)
				} else {
					n.hub.emit(api.Event{Kind: "sent", Info: ev.Info})
				}
			}
		case "heartbeat":
			a.until = time.Now().Add(adapterTTL)
		case "close":
			a.resetLocked()
		case "capabilities":
			var c engine.HostCapabilities
			if decode(&c) {
				err = n.e.UpdateHostCapabilities(ctx, c)
			}
		case "ready":
			if !a.baseline {
				err = adapterError(engine.CodeInvalidState)
			} else {
				rs, e := n.e.ListReceived(ctx)
				if e != nil {
					err = e
				} else {
					ids := make([]engine.ReceiptID, 0, len(rs))
					for _, r := range rs {
						ids = append(ids, r.ReceiptID)
					}
					out = ids
					if a.launchID != "" && a.launchID != a.lastStartup {
						a.lastStartup = a.launchID
						n.diagnostics.ProductEvent(ctx, engine.ProductEvent{Name: "app_started", Product: "desktop"})
					}
					a.ready = true
				}
			}
		case "next":
			commands := a.commands
			a.mu.Unlock()
			select {
			case c := <-commands:
				out = c
			case <-ctx.Done():
				out = api.DesktopCommand{}
			}
			a.mu.Lock()
			if c, ok := out.(api.DesktopCommand); ok && c.ID != "" && a.waiting[c.ID] == nil {
				out = api.DesktopCommand{}
			}
			if !a.validLocked(in.Session) {
				err = adapterError(engine.CodeResourceExpired)
			}
		case "result":
			var r api.DesktopResult
			if decode(&r) {
				err = a.completeCommandLocked(r)
			}
		case "wants-file-image":
			out, err = n.e.WantsClipboardFileImage(ctx)
		case "import":
			var s api.AdapterImport
			if decode(&s) {
				s.Snapshot.FileImagePNG = s.FileImagePNG
				out, err = a.importLocked(ctx, func() (engine.ContentInput, error) {
					return contentInput(s.Snapshot)
				})
			}
		case "tree-references":
			var l engine.LeaseID
			if decode(&l) {
				if !a.leases[l] {
					err = adapterError(engine.CodeResourceExpired)
				} else {
					out, err = n.e.DirectoryReferences(ctx, l)
				}
			}
		case "tree-paths":
			var l engine.LeaseID
			if decode(&l) {
				if !a.leases[l] {
					err = adapterError(engine.CodeResourceExpired)
				} else {
					out, err = n.e.DirectoryPaths(ctx, l)
				}
			}
		case "retain":
			var id engine.ContentID
			if decode(&id) {
				if len(a.leases) >= 128 {
					err = adapterError(engine.CodeResourceExhausted)
					break
				}
				var h engine.ContentHandle
				h, err = n.e.RetainContent(ctx, id)
				if err == nil {
					a.leases[h.LeaseID] = true
					a.leaseContent[h.LeaseID] = h.Content.ID
					out = h
				}
			}
		case "release":
			var l engine.LeaseID
			if decode(&l) {
				if !a.leases[l] {
					err = adapterError(engine.CodeResourceExpired)
				} else {
					err = n.e.ReleaseContent(ctx, l)
					delete(a.leases, l)
					delete(a.leaseContent, l)
				}
			}
		case "observe", "external-observe":
			var v api.ExternalClipboardObservation
			if decode(&v) {
				o := v.Observation
				if o.LeaseID != "" && !a.leases[o.LeaseID] {
					err = adapterError(engine.CodeResourceExpired)
				} else if in.Method == "external-observe" && o.Mode != engine.ObserveBaseline {
					err = adapterError(engine.CodeInvalidArgument)
				} else if waitedPanelApplied && o.Mode == engine.ObserveChange && o.Epoch == a.obsEpoch && a.obsEpoch != "" && a.shouldSuppressPostPanelObserveLocked(o.LeaseID) {
					// This observation was sampled before or during a panel write that
					// has since been verified by read-back and committed as the new
					// baseline, and matches either the transient empty window, the
					// pre-write state, or the panel's committed content. Drop it rather
					// than letting a stale snapshot clobber e.obs.baseline and echo the
					// panel write, while allowing genuine new user copies through.
					if a.seqOffset > 0 {
						a.seqOffset--
					}
					out = engine.ObservationResult{Disposition: engine.DispUnchanged}
				} else {
					mapped := o
					if mapped.Mode == engine.ObserveChange && mapped.Epoch == a.obsEpoch && a.obsEpoch != "" {
						mapped.Sequence += a.seqOffset
					}
					result, observeErr := n.e.ObserveClipboard(ctx, mapped)
					out, err = result, observeErr
					if err == nil {
						// Emit only for a new local copy, including copies that sync skips.
						if a.ready && in.Method == "observe" && mapped.Mode == engine.ObserveChange &&
							mapped.Epoch == a.obsEpoch && mapped.Sequence > a.lastEngineSeq &&
							mapped.LeaseID != "" && mapped.AppliedToken == "" && !mapped.LocalOnly && !mapped.UserInitiated {
							switch result.Disposition {
							case engine.DispSubmitted, engine.DispPreparing, engine.DispDisabled, engine.DispNoTargets, engine.DispTooLarge:
								n.hub.emit(api.Event{Kind: api.EventClipboardCopy})
							}
						}
						if mapped.Mode == engine.ObserveBaseline {
							a.baseline = true
							a.obsEpoch = mapped.Epoch
							a.lastEngineSeq = mapped.Sequence
							a.seqOffset = 0
						} else if mapped.Epoch == a.obsEpoch {
							a.lastEngineSeq = mapped.Sequence
						}
						if mapped.LeaseID == "" {
							a.lastObservedContent = ""
						} else {
							a.lastObservedContent = a.leaseContent[mapped.LeaseID]
						}
						if a.ready {
							if in.Method == "external-observe" {
								out = n.publishExternalSystem(ctx, a.lastObservedContent, "external", v.ClientWriteID)
							} else {
								origin := "clipboard"
								if mapped.Mode == engine.ObserveBaseline {
									origin = "local"
								}
								n.publishExternalSystem(ctx, a.lastObservedContent, origin, "")
							}
						}
					}
				}
			}
		case "apply":
			if len(a.leases) >= 128 {
				err = adapterError(engine.CodeResourceExhausted)
				break
			}
			var r engine.ApplyRequest
			if decode(&r) {
				if r.ExpectedEpoch == a.obsEpoch && a.obsEpoch != "" {
					r.ExpectedSequence += a.seqOffset
				}
				var t engine.ApplyTicket
				t, err = n.e.BeginApply(ctx, r)
				if err == nil {
					a.ticket = t.Token
					a.leases[t.LeaseID] = true
					a.leaseContent[t.LeaseID] = t.ContentID
					out = t
				}
			}
		case "apply-history":
			if len(a.leases) >= 128 {
				err = adapterError(engine.CodeResourceExhausted)
				break
			}
			var r engine.ApplyHistoryRequest
			if decode(&r) {
				if r.ExpectedEpoch == a.obsEpoch && a.obsEpoch != "" {
					r.ExpectedSequence += a.seqOffset
				}
				var t engine.ApplyTicket
				t, err = n.e.BeginApplyHistory(ctx, r)
				if err == nil {
					a.ticket = t.Token
					a.leases[t.LeaseID] = true
					a.leaseContent[t.LeaseID] = t.ContentID
					out = t
				}
			}
		case "report":
			var r engine.ApplyResult
			if decode(&r) {
				if r.Token != a.ticket || (r.BaselineLeaseID != "" && !a.leases[r.BaselineLeaseID]) {
					err = adapterError(engine.CodeConflict)
				} else {
					mapped := r
					if mapped.Outcome == engine.ApplyOutcomeApplied && mapped.Epoch == a.obsEpoch && a.obsEpoch != "" {
						mapped.Sequence += a.seqOffset
					}
					err = n.e.ReportApplyResult(ctx, mapped)
					if err == nil {
						a.ticket = ""
						if mapped.Outcome == engine.ApplyOutcomeApplied && mapped.Epoch == a.obsEpoch && a.obsEpoch != "" {
							a.lastEngineSeq = mapped.Sequence
							if mapped.BaselineLeaseID == "" {
								a.lastObservedContent = ""
							} else {
								a.lastObservedContent = a.leaseContent[mapped.BaselineLeaseID]
							}
							n.publishExternalSystem(ctx, a.lastObservedContent, "local", "")
						}
						a.notifySlotLocked()
					}
				}
			}
		case "received":
			out, err = n.e.ListReceived(ctx)
		case "dismiss":
			var id engine.ReceiptID
			if decode(&id) {
				err = n.e.DismissReceived(ctx, id)
			}
		case "reconcile":
			var paths []string
			if decode(&paths) {
				err = n.e.ReconcileClipboardFiles(ctx, paths)
				if err == nil && a.panelTx == nil && a.panelHeldLease != "" && !waitedPanelApplied {
					if hasAnyProtectedPath(paths, a.panelHeldPaths) {
						a.panelHeldSeen = true
					} else if a.panelHeldSeen || a.reconcilePostHoldLocked() {
						a.releasePanelHeldLocked()
					}
				}
			}
		case "submit":
			var r engine.SubmitRequest
			if decode(&r) {
				if !a.leases[r.LeaseID] {
					err = adapterError(engine.CodeResourceExpired)
				} else {
					out, err = n.e.SubmitContent(ctx, r)
				}
			}
		case "restore-sync":
			var r struct {
				Token engine.ApplyToken
				Lease engine.LeaseID
			}
			if decode(&r) {
				if !a.leases[r.Lease] {
					err = adapterError(engine.CodeResourceExpired)
				} else {
					out, err = n.e.SyncRestoredHistory(ctx, r.Token, r.Lease)
				}
			}
		case "path", "reference", "read":
			var r struct {
				Lease engine.LeaseID
				Part  engine.PartID
			}
			if decode(&r) {
				if !a.leases[r.Lease] {
					err = adapterError(engine.CodeResourceExpired)
					break
				}
				switch in.Method {
				case "path":
					out, err = n.e.LocalFilePath(ctx, r.Lease, r.Part)
				case "reference":
					out, err = n.e.FileReference(ctx, r.Lease, r.Part)
				case "read":
					err = adapterError(engine.CodeUnsupported)
				}
			}
		default:
			err = adapterError(engine.CodeUnsupported)
		}
	}
replyOut:
	reply := api.AdapterReply{}
	if err != nil {
		reply.Error = adapterReplyError(err)
	} else {
		reply.Value, _ = json.Marshal(out)
	}
	return reply
}

func (a *adapterState) startCall(ctx context.Context) (context.Context, func(), bool) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	select {
	case a.gate <- struct{}{}:
	default:
		cancel()
		return ctx, nil, false
	}
	a.mu.Lock()
	return ctx, func() {
		a.mu.Unlock()
		<-a.gate
		cancel()
	}, true
}

// ImportAdapterContent imports a built-in clipboard snapshot for its active session.
func (n *Node) ImportAdapterContent(ctx context.Context, session string, in engine.ContentInput) (engine.ContentHandle, error) {
	a := &n.adapter
	ctx, finish, ok := a.startCall(ctx)
	if !ok {
		return engine.ContentHandle{}, adapterError(engine.CodeResourceExhausted)
	}
	defer finish()
	if !a.validLocked(session) {
		return engine.ContentHandle{}, adapterError(engine.CodeResourceExpired)
	}
	h, err := a.importLocked(ctx, func() (engine.ContentInput, error) { return in, nil })
	if err != nil {
		return engine.ContentHandle{}, adapterReplyError(err)
	}
	return h, nil
}

func (a *adapterState) importLocked(ctx context.Context, input func() (engine.ContentInput, error)) (engine.ContentHandle, error) {
	if len(a.leases) >= 128 {
		return engine.ContentHandle{}, adapterError(engine.CodeResourceExhausted)
	}
	in, err := input()
	if err != nil {
		return engine.ContentHandle{}, err
	}
	h, err := a.n.e.ImportContent(ctx, in)
	if err != nil {
		return engine.ContentHandle{}, err
	}
	a.leases[h.LeaseID] = true
	a.leaseContent[h.LeaseID] = h.Content.ID
	return h, nil
}

func adapterReplyError(err error) *engine.Error {
	if ee, ok := errors.AsType[*engine.Error](err); ok {
		return ee
	}
	return adapterError(engine.CodeUnavailable)
}

type remoteDesktop struct{ n *Node }

// CompleteAdapterRead delivers a built-in adapter read without round-tripping
// the image through the adapter's JSON request body. It uses the same waiting
// command and generation checks as an IPC result.
func (n *Node) CompleteAdapterRead(ctx context.Context, session string, result api.DesktopResult) error {
	a := &n.adapter
	ctx, finish, ok := a.startCall(ctx)
	if !ok {
		return adapterError(engine.CodeResourceExhausted)
	}
	defer finish()
	if !a.validLocked(session) {
		return adapterError(engine.CodeResourceExpired)
	}
	if ctx.Err() != nil {
		return adapterError(engine.CodeTimeout)
	}
	return a.completeCommandLocked(result)
}

func (a *adapterState) completeCommandLocked(result api.DesktopResult) error {
	ch := a.waiting[result.ID]
	if ch == nil {
		return adapterError(engine.CodeConflict)
	}
	delete(a.waiting, result.ID)
	ch <- result
	return nil
}

func (r *remoteDesktop) Read(ctx context.Context) (clip.Snapshot, error) {
	o, e := r.n.adapter.command(ctx, api.DesktopCommand{Kind: "read"})
	return o.Snapshot, e
}
func (r *remoteDesktop) Send(ctx context.Context, s clip.Snapshot) error {
	_, e := r.n.adapter.command(ctx, api.DesktopCommand{Kind: "copy", Snapshot: s})
	return e
}
func (r *remoteDesktop) UseHistory(ctx context.Context, id engine.HistoryID) error {
	_, e := r.n.adapter.command(ctx, api.DesktopCommand{Kind: "apply", HistoryID: id})
	return e
}
func (r *remoteDesktop) RestoreHistory(ctx context.Context, id engine.HistoryID, request string) (engine.RestoreSyncResult, error) {
	o, e := r.n.adapter.command(ctx, api.DesktopCommand{Kind: "restore", HistoryID: id, RequestID: request})
	return o.Restore, e
}

func (n *Node) AdapterContent(ctx context.Context, s string, l engine.LeaseID, p engine.PartID) (api.HistoryContent, error) {
	a := &n.adapter
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validLocked(s) || !a.leases[l] {
		return api.HistoryContent{}, apiErr(adapterError(engine.CodeResourceExpired), false)
	}
	if len(a.readers) >= 4 {
		return api.HistoryContent{}, apiErr(adapterError(engine.CodeResourceExhausted), false)
	}
	stream, cancel := context.WithTimeout(ctx, 8*time.Second)
	reader, err := n.e.ReadContent(stream, l, p)
	if err != nil {
		cancel()
		return api.HistoryContent{}, apiErr(err, false)
	}
	a.readers[reader] = cancel
	go func() { <-stream.Done(); _ = reader.Close() }()
	done := func() { cancel(); a.mu.Lock(); delete(a.readers, reader); a.mu.Unlock() }
	return api.HistoryContent{ReadCloser: releasing{reader, done}}, nil
}

func validFileSummary(s string) bool {
	var n int
	var rest string
	if _, err := fmt.Sscanf(s, "%d %s", &n, &rest); err != nil {
		return false
	}
	return n >= 2 && n <= 128 && s == fmt.Sprintf("%d files", n)
}
