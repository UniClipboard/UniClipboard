package engine

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

const (
	lanOfferTimeout = 20 * time.Second
	lanClockSkew    = 30 * time.Second
	lanIdleTimeout  = time.Minute
	lanMaxOutgoing  = 4
)

type lanPeerBridge interface {
	SetLANDirectHandler(func(peerID, sessionID string, frame wire.LANControl))
	LANDirectSession(peerID string) (sessionID string, supported bool)
	LANDirectSessionDone(peerID, sessionID string) <-chan struct{}
	SendLANDirectControl(ctx context.Context, peerID, sessionID string, frame wire.LANControl) error
}

type lanKey struct{ peer, session, transfer string }

type lanWork struct {
	inbound bool
	cancel  context.CancelFunc
	frames  chan wire.LANControl
}

type lanCoordinator struct {
	b      *peerProcBackend
	bridge lanPeerBridge
	mu     sync.Mutex
	active map[lanKey]*lanWork
	reject chan struct{}
}

func (e *Engine) sweepLAN() {
	if e.opts.LANDirectDestination != nil && !e.opts.MigrationMode {
		_ = landirect.Sweep(filepath.Join(e.opts.DataDir, "lan-resume"))
	}
}

func (e *Engine) stopLANBinding(backend, peer string, inboundOnly bool) {
	for _, b := range e.peerProcs {
		if b.lan != nil && string(b.id) == backend {
			b.lan.stopPeer(peer, inboundOnly)
		}
	}
}

func newLANCoordinator(b *peerProcBackend, bridge lanPeerBridge) *lanCoordinator {
	return &lanCoordinator{b: b, bridge: bridge, active: make(map[lanKey]*lanWork), reject: make(chan struct{}, 1)}
}

func wantsLAN(req SubmitRequest, settings SyncSettings) bool {
	return req.Origin == OriginExplicit && !req.restored && req.action == nil && len(req.DeviceIDs) > 0 && settings.LanDirect.Enabled
}

func (e *Engine) dispatchLAN(ctx context.Context, h *dispatchHost, backends []syncBackend, view backendView) (OperationID, SyncDisposition, []BackendSubmissionResult, *Error, *Error) {
	for _, backend := range backends {
		b, ok := backend.(*peerProcBackend)
		if !ok || b.lan == nil {
			continue
		}
		res := BackendSubmissionResult{BackendID: b.id, Disposition: BackendFailed}
		catalog, err := e.planLANFiles(ctx, h.c)
		if err != nil {
			res.Error = err
			return "", SyncFailed, []BackendSubmissionResult{res}, err, nil
		}
		e.cs.mu.Lock()
		h.c.refs++ // transfers and their readers own this reference until final receipt
		e.cs.mu.Unlock()
		if err := b.lan.submit(view.workContext, h.req.DeviceIDs, catalog, h); err != nil {
			res.Error = err
		} else {
			res.Disposition = BackendQueued
		}
		h.finish()
		if h.op == nil {
			e.cs.unref(h.c)
		}
		return e.aggregate(h, []BackendSubmissionResult{res})
	}
	return "", SyncFailed, nil, newErr(CodeUnsupported, "no LAN Direct backend is available"), nil
}

func (l *lanCoordinator) policy(peer string, inbound bool) string {
	b, e := l.b, l.b.e
	e.mu.Lock()
	settings := e.settings.Value.Sync
	running, backendFiles := e.life == LifecycleRunning && e.netUp, e.policyLocked(b.id).Files
	e.mu.Unlock()
	switch {
	case !running || !settings.Enabled || !settings.LanDirect.Enabled || !b.syncEnabled(peer):
		return "sync_disabled"
	case !settings.Files || !backendFiles || (inbound && !b.bindingPolicy(peer).Files.AllowsReceive()):
		return "files_disabled"
	default:
		return ""
	}
}

func (l *lanCoordinator) ready(key lanKey, inbound bool) string {
	session, supported := l.bridge.LANDirectSession(key.peer)
	switch {
	case session == "" || session != key.session:
		return "lan_unreachable"
	case !supported:
		return "unsupported"
	default:
		return l.policy(key.peer, inbound)
	}
}

func (l *lanCoordinator) begin(lifetime context.Context, key lanKey, inbound bool) (context.Context, *lanWork) {
	e := l.b.e
	if !e.startPeerWork() {
		return nil, nil
	}
	e.mu.Lock()
	runtime := e.sendCtx
	e.mu.Unlock()
	if runtime == nil {
		e.opWG.Done()
		return nil, nil
	}
	ctx, cancel := submissionContext(runtime, lifetime)
	w := &lanWork{inbound: inbound, cancel: cancel, frames: make(chan wire.LANControl, 5)}
	l.mu.Lock()
	allowed := l.active[key] == nil && len(l.active) <= lanMaxOutgoing
	var count int
	for _, active := range l.active {
		if active.inbound == inbound {
			count++
		}
	}
	allowed = allowed && ((!inbound && count < lanMaxOutgoing) || (inbound && count == 0))
	if allowed {
		l.active[key] = w
	}
	l.mu.Unlock()
	if !allowed {
		cancel()
		e.opWG.Done()
		return nil, nil
	}
	if key.session != "" {
		done := l.bridge.LANDirectSessionDone(key.peer, key.session)
		go func() {
			select {
			case <-done:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, w
}

func (l *lanCoordinator) finish(key lanKey, w *lanWork) {
	w.cancel()
	l.mu.Lock()
	delete(l.active, key)
	l.mu.Unlock()
	l.b.e.opWG.Done()
}

func (l *lanCoordinator) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, w := range l.active {
		w.cancel()
	}
}

func (l *lanCoordinator) stopPeer(peer string, inboundOnly bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, work := range l.active {
		if key.peer == peer && (!inboundOnly || work.inbound) {
			work.cancel()
		}
	}
}

func (l *lanCoordinator) handle(peer, session string, msg wire.LANControl) {
	key := lanKey{peer: peer, session: session, transfer: msg.TransferID}
	if msg.T != wire.LANOffer {
		l.mu.Lock()
		defer l.mu.Unlock()
		if w := l.active[key]; w != nil {
			if w.inbound && msg.T == wire.LANCancel {
				w.cancel()
			} else if !w.inbound {
				select {
				case w.frames <- msg:
				default:
				}
			}
		}
		return
	}
	now := time.Now()
	if msg.ExpiresAtMS < now.Add(-lanClockSkew).UnixMilli() || msg.ExpiresAtMS > now.Add(lanOfferTimeout+lanClockSkew).UnixMilli() {
		return
	}
	ctx, w := l.begin(context.Background(), key, true)
	if w == nil {
		select {
		case l.reject <- struct{}{}:
			go func() {
				defer func() { <-l.reject }()
				_ = l.control(context.Background(), key, wire.LANControl{T: wire.LANAccept, Reason: "busy"})
			}()
		default:
		}
		return
	}
	go func() {
		defer l.finish(key, w)
		l.receiveLAN(ctx, key, msg, w.cancel)
	}()
}

func (l *lanCoordinator) control(ctx context.Context, key lanKey, frame wire.LANControl) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	frame.TransferID = key.transfer
	return l.bridge.SendLANDirectControl(ctx, key.peer, key.session, frame)
}

func (l *lanCoordinator) submit(lifetime context.Context, devices []DeviceID, catalog lanCatalog, h backendHost) *Error {
	if len(catalog.entries) == 0 || len(devices) == 0 {
		return newErr(CodeInvalidArgument, "LAN Direct requires files and selected devices")
	}
	selection := make([]targetKey, 0, len(devices))
	for _, peer := range devices {
		selection = append(selection, targetKey{backend: l.b.id, kind: TargetDevice, id: string(peer)})
	}
	if err := h.Register(selection); err != nil {
		return err
	}
	for _, target := range selection {
		h.ReportRoute(target, RouteLANDirect)
		session, _ := l.bridge.LANDirectSession(target.id)
		key := lanKey{peer: target.id, session: session, transfer: wire.NewID()}
		if reason := l.ready(key, false); reason != "" {
			h.Report(target, TargetFailed, lanReason(reason))
			continue
		}
		ctx, w := l.begin(lifetime, key, false)
		if w == nil {
			h.Report(target, TargetFailed, lanReason("busy"))
			continue
		}
		go func() {
			defer l.finish(key, w)
			h.Report(target, TargetSending, nil)
			progress := func(bytes int64) {
				h.ReportProgress(target, "", TransferProgress{BytesSent: bytes, TotalBytes: catalog.total, PartCount: catalog.files})
			}
			if err := l.sendLAN(ctx, key, w.frames, catalog, progress); err != nil {
				h.Report(target, TargetFailed, err)
			} else {
				progress(catalog.total)
				h.ReportReceipt(target, TargetSent, ReceiptStageRemoteReceived, nil)
			}
		}()
	}
	return nil
}

func lanReason(reason string) *Error {
	switch reason {
	case "sync_disabled", "files_disabled":
		return newErr(CodeSyncDisabled, "LAN Direct file sync is disabled")
	case "unsupported":
		return newErr(CodeUnsupported, "the device does not support LAN Direct reception")
	case "busy", "disk_full":
		return retryable(newErr(CodeResourceExhausted, "the device cannot reserve space for the LAN Direct transfer"))
	case "rejected":
		return newErr(CodePermissionDenied, "the device rejected the LAN Direct offer")
	case "user_cancelled":
		return ctxErr(context.Canceled)
	case "source_changed":
		return newErr(CodeSourceChanged, "the LAN Direct file source changed")
	default:
		return retryable(newErr(CodeLANUnreachable, "the device is unreachable over the local network"))
	}
}

func (l *lanCoordinator) newLANHandler(key lanKey, token string, c lanCatalog, progress func(int64), activity func()) (http.Handler, error) {
	var lock sync.Mutex
	lastVerified := int64(-1)
	return landirect.NewHandler(key.transfer, token, landirect.Source{
		Entries: c.entries,
		Open: func(ctx context.Context, id uint32) (landirect.ReadAtCloser, error) {
			activity()
			if l.ready(key, false) != "" {
				return nil, landirect.ErrUnavailable
			}
			return c.open(ctx, id)
		},
		Verify: func(ctx context.Context, id uint32) error {
			r, err := c.open(ctx, id)
			if err != nil {
				return err
			}
			return r.Close()
		},
		VerifiedProgress: func(bytes int64) {
			lock.Lock()
			defer lock.Unlock()
			if bytes > lastVerified && l.ready(key, false) == "" {
				lastVerified = bytes
				progress(bytes)
			}
		},
		Activity: func() {
			activity()
			lock.Lock()
			defer lock.Unlock()
			// Refresh operation activity without advancing verified bytes.
			if lastVerified >= 0 {
				progress(lastVerified)
			}
		},
	})
}

func (l *lanCoordinator) sendLAN(ctx context.Context, key lanKey, frames <-chan wire.LANControl, c lanCatalog, progress func(int64)) *Error {
	endpoint, err := landirect.NewEndpoint()
	if err != nil {
		return lanReason("lan_unreachable")
	}
	defer func() { _ = endpoint.Close() }()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return newErr(CodeUnavailable, "LAN Direct could not create a transfer token")
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	activity := make(chan struct{}, 1)
	handler, err := l.newLANHandler(key, token, c, progress, func() {
		select {
		case activity <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return newErr(CodeInvalidArgument, "LAN Direct manifest is invalid")
	}
	offer := wire.LANControl{T: wire.LANOffer, RootName: c.root, IsDir: c.isDir, FileCount: c.files, EntryCount: len(c.entries), TotalBytes: c.total,
		ChunkSize: wire.LANChunkSize, SmallFileThreshold: wire.LANChunkSize, SenderAddrs: endpoint.Addrs(),
		SenderCertFP: endpoint.Fingerprint(), SessionToken: token, ExpiresAtMS: time.Now().Add(lanOfferTimeout).UnixMilli()}
	if err := l.control(ctx, key, offer); err != nil {
		return lanReason("lan_unreachable")
	}
	answer, failure := waitLANAnswer(ctx, frames)
	if failure != nil {
		return failure
	}
	return l.serveLAN(ctx, key, frames, endpoint, token, answer, handler, activity)
}

func waitLANAnswer(ctx context.Context, frames <-chan wire.LANControl) (wire.LANControl, *Error) {
	timer := time.NewTimer(lanOfferTimeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return wire.LANControl{}, lanReason("lan_unreachable")
		case <-ctx.Done():
			return wire.LANControl{}, ctxErr(ctx.Err())
		case frame := <-frames:
			switch {
			case frame.T == wire.LANComplete:
				return frame, nil // receiver already durably committed this ID
			case frame.T == wire.LANAccept && frame.Accept:
				return frame, nil
			case frame.T == wire.LANAccept || frame.T == wire.LANCancel:
				return wire.LANControl{}, lanReason(frame.Reason)
			}
		}
	}
}

type lanServer struct {
	stop func()
	done <-chan struct{}
}

func (s *lanServer) start(ctx context.Context, serve func(context.Context) error) {
	s.close()
	ctx, cancel := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = serve(ctx)
	}()
	s.done = ended
	s.stop = func() { cancel(); <-ended }
}

func (s *lanServer) close() {
	if s.stop != nil {
		s.stop()
	}
}

func (l *lanCoordinator) serveLAN(ctx context.Context, key lanKey, frames <-chan wire.LANControl, endpoint *landirect.Endpoint, token string, answer wire.LANControl, handler http.Handler, activity <-chan struct{}) *Error {
	if answer.T == wire.LANComplete {
		return nil
	}
	forward := func(ctx context.Context) error {
		return endpoint.Serve(ctx, answer.ReceiverCertFP, key.transfer, token, handler)
	}
	var server lanServer
	server.start(ctx, forward)
	defer server.close()
	timer := time.NewTimer(lanIdleTimeout)
	defer timer.Stop()
	var forwardRestarted bool
	var reverseAttempts int
	for {
		select {
		case <-ctx.Done():
			_ = l.control(context.WithoutCancel(ctx), key, wire.LANControl{T: wire.LANCancel, Reason: "user_cancelled"})
			return ctxErr(ctx.Err())
		case <-timer.C:
			_ = l.control(ctx, key, wire.LANControl{T: wire.LANCancel, Reason: "lan_unreachable"})
			return lanReason("lan_unreachable")
		case <-activity:
			timer.Reset(lanIdleTimeout)
		case <-server.done:
			// The final authenticated receipt can follow the last data connection.
			server.done = nil
			if !forwardRestarted && reverseAttempts == 0 {
				server.start(ctx, forward)
				forwardRestarted = true
			}
		case frame := <-frames:
			switch {
			case frame.T == wire.LANComplete:
				return nil
			case frame.T == wire.LANCancel:
				return lanReason(frame.Reason)
			case frame.T == wire.LANDialFallback && reverseAttempts < 2:
				server.start(ctx, func(ctx context.Context) error {
					return endpoint.ReverseServe(ctx, answer.ReceiverAddrs, answer.ReceiverCertFP, key.transfer, token, handler)
				})
				reverseAttempts++
			}
		}
	}
}

func (l *lanCoordinator) receiveLAN(ctx context.Context, key lanKey, offer wire.LANControl, cancel func()) {
	host, dest, reason := l.lanDestination(key, offer)
	if reason != "" {
		_ = l.control(context.WithoutCancel(ctx), key, wire.LANControl{T: wire.LANAccept, Reason: reason})
		return
	}
	e := l.b.e
	dedup := store.Dedup{Key: store.DedupKey{Source: key.peer, Transfer: key.transfer, View: "lan_direct"},
		NowMs: time.Now().UnixMilli(), TTLMs: e.res.SyncDedupTTL.Milliseconds(), Max: e.res.MaxSyncDedupEntries}
	if _, committed, err := e.st.LookupDedup(dedup.Key, dedup.NowMs, dedup.TTLMs); err != nil || committed {
		if committed {
			_ = l.control(ctx, key, wire.LANControl{T: wire.LANComplete, Status: "received"})
		} else {
			_ = l.control(ctx, key, wire.LANControl{T: wire.LANAccept, Reason: "rejected"})
		}
		return
	}
	ep, err := landirect.NewEndpoint()
	if err != nil {
		_ = l.control(ctx, key, wire.LANControl{T: wire.LANAccept, Reason: "unsupported"})
		return
	}
	defer func() { _ = ep.Close() }()
	answer := wire.LANControl{T: wire.LANAccept, Accept: true, ReceiverAddrs: ep.Addrs(), ReceiverCertFP: ep.Fingerprint()}
	if err := l.control(ctx, key, answer); err != nil {
		return
	}
	kind := "files"
	if offer.IsDir {
		kind = "directory"
	}
	op := e.startReceiveOp(ReceiveOperation{BackendID: l.b.id, PeerID: DeviceID(key.peer), State: ReceiveReceiving,
		ContentKind: kind, FileCount: offer.FileCount, TransportRoute: RouteLANDirect,
		Progress: ReceiveProgress{TotalBytes: offer.TotalBytes, PartCount: offer.FileCount}}, cancel)
	failure := l.pullLAN(ctx, key, offer, ep, host, dest, dedup, op)
	if failure == "" {
		e.finishReceiveOp(op, ReceiveCommitted, nil)
		_ = l.control(ctx, key, wire.LANControl{T: wire.LANComplete, Status: "received"})
		return
	}
	e.finishReceiveOp(op, ReceiveFailed, lanReason(failure))
	_ = l.control(context.WithoutCancel(ctx), key, wire.LANControl{T: wire.LANCancel, Reason: failure})
}

func (l *lanCoordinator) lanDestination(key lanKey, offer wire.LANControl) (LANDirectDestination, landirect.Destination, string) {
	if reason := l.ready(key, true); reason != "" {
		if reason == "lan_unreachable" {
			reason = "rejected"
		}
		return LANDirectDestination{}, landirect.Destination{}, reason
	}
	e := l.b.e
	if e.opts.LANDirectDestination == nil {
		return LANDirectDestination{}, landirect.Destination{}, "unsupported"
	}
	host, err := e.opts.LANDirectDestination()
	if err != nil || host.Adopt == nil || !filepath.IsAbs(host.Directory) {
		return LANDirectDestination{}, landirect.Destination{}, "rejected"
	}
	dest := landirect.Destination{PeerID: key.peer, Dir: host.Directory, StateDir: filepath.Join(e.opts.DataDir, "lan-resume"),
		TotalBytes: offer.TotalBytes, FileCount: offer.FileCount, EntryCount: offer.EntryCount, Identity: host.Identity,
		BeforePublish: func() error {
			if reason := l.ready(key, true); reason != "" {
				return lanReason(reason)
			}
			if host.Identity != nil {
				current, err := os.Stat(host.Directory)
				if err != nil || !os.SameFile(host.Identity, current) {
					return landirect.ErrUnavailable
				}
			}
			return nil
		}}
	if err := landirect.CheckDestination(dest); err != nil {
		if errors.Is(err, landirect.ErrDiskFull) {
			return LANDirectDestination{}, landirect.Destination{}, "disk_full"
		}
		return LANDirectDestination{}, landirect.Destination{}, "rejected"
	}
	return host, dest, ""
}

func (l *lanCoordinator) connectLAN(ctx context.Context, key lanKey, offer wire.LANControl, ep *landirect.Endpoint, reverse bool) (*landirect.Client, bool, error) {
	if !reverse {
		client, err := ep.Dial(ctx, offer.SenderAddrs, offer.SenderCertFP)
		if err == nil || ctx.Err() != nil {
			return client, false, err
		}
	}
	if err := l.control(ctx, key, wire.LANControl{T: wire.LANDialFallback}); err != nil {
		return nil, true, err
	}
	client, err := ep.AcceptReverse(ctx, offer.SenderCertFP, key.transfer, offer.SessionToken)
	return client, true, err
}

func (l *lanCoordinator) pullLAN(ctx context.Context, key lanKey, offer wire.LANControl, ep *landirect.Endpoint, host LANDirectDestination, dest landirect.Destination, dedup store.Dedup, op OperationID) string {
	var roots []landirect.ReceivedRoot
	var err error
	var reverse bool
	for range 2 {
		var client *landirect.Client
		client, reverse, err = l.connectLAN(ctx, key, offer, ep, reverse)
		if err != nil {
			break
		}
		roots, err = landirect.Pull(ctx, client, key.transfer, offer.SessionToken, dest, func(bytes int64) {
			l.b.e.updateReceiveProgress(op, bytes, 0)
		})
		_ = client.Close()
		if ctx.Err() != nil || !errors.Is(err, landirect.ErrUnavailable) {
			break
		}
	}
	switch {
	case ctx.Err() != nil:
		return "user_cancelled"
	case errors.Is(err, landirect.ErrSourceChanged):
		return "source_changed"
	case errors.Is(err, landirect.ErrDiskFull):
		return "disk_full"
	case err != nil:
		return "lan_unreachable"
	}
	if err := l.commitLAN(ctx, key, host, roots, dedup); err != nil {
		return "user_cancelled"
	}
	return ""
}

func (l *lanCoordinator) commitLAN(ctx context.Context, key lanKey, host LANDirectDestination, roots []landirect.ReceivedRoot, dedup store.Dedup) *Error {
	e := l.b.e
	if l.ready(key, true) != "" {
		return newErr(CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	var input ContentInput
	for _, root := range roots {
		source, err := host.Adopt(root.Path, root.Directory)
		if err != nil || source == nil {
			return newErr(CodeUnavailable, "LAN Direct receive could not retain the completed file")
		}
		r, meta, err := source.Open(ctx)
		if err != nil {
			return sourceErr(ctx, err)
		}
		_ = r.Close()
		f := FileInput{Name: root.Name, Size: meta.Size, Source: source}
		if root.Directory {
			f.MIME = directory.ReferenceMIME
		}
		input.Files = append(input.Files, f)
	}
	handle, err := e.importContent(ctx, input)
	if err != nil {
		return asError(err)
	}
	e.cs.mu.Lock()
	c := e.cs.contents[handle.Content.ID]
	c.refs++
	e.cs.mu.Unlock()
	defer func() { _ = e.ReleaseContent(context.Background(), handle.LeaseID) }()
	processed, failure := e.processContent(ctx, pipelineReceived, c, pipelineOrigin{kind: "remote_device", deviceID: DeviceID(key.peer)})
	if failure != nil {
		return failure
	}
	defer e.cs.unref(processed.c)
	e.commitGate.RLock()
	defer e.commitGate.RUnlock()
	if ctx.Err() != nil || l.ready(key, true) != "" || !processed.policy.Persist {
		return newErr(CodePermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	generation := e.auditGeneration()
	id, persistErr := e.persistHistory(ctx, processed, &dedup, generation)
	if persistErr != nil {
		return persistErr
	}
	if ctx.Err() != nil || l.ready(key, true) != "" {
		e.rollbackReceivedHistory(id, dedup.Key)
		return newErr(CodePermissionDenied, "LAN Direct receive authorization changed")
	}
	e.auditRecordReceive(receiveTicket{auditGen: generation, source: DeviceID(key.peer), backend: l.b.id,
		started: time.Now(), auditTransfer: &AuditReceiveTransfer{Route: string(RouteLANDirect), DeliveryMode: string(DeliveryLive)}},
		processed.c, processed.auditRecs, processed.policy, id, nil)
	e.enqueueCommitEnrichment(generation, string(id), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
	e.notifyObservers(plugin.EventCommitted, string(id))
	return nil
}
