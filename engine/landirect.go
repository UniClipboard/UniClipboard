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

	"github.com/uniclipboard/unic/internal/audit"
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

var errLANRemoteCancelled = newErr(CodeCancelled, "the receiver cancelled the LAN Direct transfer")

type lanPeerBridge interface {
	SetLANDirectHandler(func(peerID, sessionID string, frame wire.LANControl))
	LANDirectSession(peerID string) (sessionID string, supported bool)
	LANDirectSessionDone(peerID, sessionID string) <-chan struct{}
	SendLANDirectControl(ctx context.Context, peerID, sessionID string, frame wire.LANControl) error
}

type lanKey struct {
	peer, session, transfer string
	local                   *lanLocalConnection
}

type lanWork struct {
	inbound bool
	cancel  context.CancelFunc
	frames  chan wire.LANControl
	done    chan struct{}
}

type lanCoordinator struct {
	b                *peerProcBackend
	files            *lanFileStorage
	bridge           lanPeerBridge
	endpoints        lanEndpointBridge
	clips            lanClipBridge
	mu               sync.Mutex
	active           map[lanKey]*lanWork
	reject           chan struct{}
	outgoing         chan struct{}
	local            *lanControlRuntime
	candidates       map[string]lanCandidate
	localConnections map[*lanLocalConnection]struct{}
}

// lanFileStorage owns the destination callback and the private resume
// directory shared by the LAN receive path and periodic cleanup.
type lanFileStorage struct {
	resolve   func() (LANDirectDestination, error)
	resumeDir string
}

func newLANFileStorage(dataDir string, resolve func() (LANDirectDestination, error)) *lanFileStorage {
	if resolve == nil {
		return nil
	}
	return &lanFileStorage{resolve: resolve, resumeDir: filepath.Join(dataDir, "lan-resume")}
}

func (e *Engine) sweepLAN() {
	if files := e.cs.receivedFiles.lan; files != nil && !e.migrationMode {
		_ = landirect.Sweep(files.resumeDir)
	}
}

func (e *Engine) stopLANBinding(backend, peer string, inboundOnly, revoked bool) {
	for _, b := range e.pluginRegistry.peerBackends {
		if b.lan != nil && string(b.id) == backend {
			b.lan.stopPeer(peer, inboundOnly, revoked)
		}
	}
}

func newLANCoordinator(b *peerProcBackend, bridge lanPeerBridge, files *lanFileStorage) *lanCoordinator {
	l := &lanCoordinator{b: b, bridge: bridge, files: files, active: make(map[lanKey]*lanWork), reject: make(chan struct{}, 1), outgoing: make(chan struct{}, lanMaxOutgoing)}
	bridge.SetLANDirectHandler(l.handle)
	if endpoints, ok := bridge.(lanEndpointBridge); ok {
		l.endpoints = endpoints
		l.clips, _ = bridge.(lanClipBridge)
		l.candidates = make(map[string]lanCandidate)
		l.localConnections = make(map[*lanLocalConnection]struct{})
		endpoints.SetLANEndpointHandler(l.receiveEndpoint, func(peer, session string) { l.announceOn(nil, peer, session) })
	}
	return l
}

func wantsLAN(req submissionCommand, settings SyncSettings) bool {
	return req.origin == OriginExplicit && !req.restored && req.action == nil && len(req.deviceIDs) > 0 && settings.LanDirect.Enabled
}

func (e *Engine) dispatchLAN(ctx context.Context, dispatch *sendDispatch, backends []syncBackend, view backendView, preparation *submissionDispatch) (OperationID, SyncDisposition, []BackendSubmissionResult, *Error, *Error) {
	for _, backend := range backends {
		b, ok := backend.(*peerProcBackend)
		if !ok || b.lan == nil {
			continue
		}
		res := BackendSubmissionResult{BackendID: b.id, Disposition: BackendFailed}
		catalog, err := e.planLANFiles(ctx, dispatch.c)
		if err != nil {
			res.Error = err
			return "", SyncFailed, []BackendSubmissionResult{res}, err, nil
		}
		e.cs.retain(dispatch.c) // transfers and their readers own this reference until final receipt
		queued, err := preparation.offer(dispatch, func(host backendHost) (bool, *Error) {
			err := b.lan.submit(view.workContext, dispatch.req.deviceIDs, catalog, host)
			return err == nil, err
		})
		if queued {
			res.Disposition = BackendQueued
		} else {
			res.Error = err
		}
		if preparation == nil {
			e.finishSendDispatch(dispatch, true)
		}
		return aggregateDispatch(dispatch.op.Load(), []BackendSubmissionResult{res})
	}
	return "", SyncFailed, nil, newErr(CodeUnsupported, "no LAN Direct backend is available"), nil
}

func (l *lanCoordinator) policy(peer string, inbound bool) string {
	e := l.b.e
	e.mu.Lock()
	defer e.mu.Unlock()
	return l.policyLocked(peer, inbound)
}

func (l *lanCoordinator) policyLocked(peer string, inbound bool) string {
	b, e := l.b, l.b.e
	settings := e.settings.value.Sync
	running, backendFiles := e.lifecycle.life == LifecycleRunning && e.lifecycle.netUp, e.policyLocked(b.id).Files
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
	if reason := l.controlReady(key); reason != "" {
		return reason
	}
	return l.policy(key.peer, inbound)
}

func (l *lanCoordinator) controlReady(key lanKey) string {
	if c := key.local; c != nil {
		if c.ctx.Err() != nil || !l.candidateAuthorized(key.peer, c.candidate) {
			return "lan_unreachable"
		}
		return ""
	}
	session, supported := l.bridge.LANDirectSession(key.peer)
	switch {
	case session == "" || session != key.session:
		return "lan_unreachable"
	case !supported:
		return "unsupported"
	default:
		return ""
	}
}

func (l *lanCoordinator) begin(lifetime context.Context, key lanKey, inbound bool) (context.Context, *lanWork) {
	e := l.b.e
	if !e.startPeerWork() {
		return nil, nil
	}
	e.mu.Lock()
	runtime := e.lifecycle.sendCtx
	e.mu.Unlock()
	if runtime == nil {
		e.lifecycle.opWG.Done()
		return nil, nil
	}
	ctx, cancel := submissionContext(runtime, lifetime)
	w := &lanWork{inbound: inbound, cancel: cancel, frames: make(chan wire.LANControl, 5), done: make(chan struct{})}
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
		e.lifecycle.opWG.Done()
		return nil, nil
	}
	if key.local != nil || key.session != "" {
		var done <-chan struct{}
		if key.local != nil {
			done = key.local.ctx.Done()
		} else {
			done = l.bridge.LANDirectSessionDone(key.peer, key.session)
		}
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
	close(w.done)
	l.mu.Unlock()
	l.b.e.lifecycle.opWG.Done()
}

func (l *lanCoordinator) stop(filesOnly bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, w := range l.active {
		w.cancel()
	}
	if !filesOnly {
		l.stopControlLocked(true)
	} else {
		for c := range l.localConnections {
			if c.clipFiles {
				c.close()
			}
		}
	}
}

func (l *lanCoordinator) stopPeer(peer string, inboundOnly, revoked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if revoked {
		delete(l.candidates, peer)
		if l.local != nil {
			delete(l.local.received, peer)
			delete(l.local.pending, peer)
		}
	}
	for c := range l.localConnections {
		if c.peer == peer && (!inboundOnly || c.incoming && c.clipFiles) {
			c.close()
		}
	}
	for key, work := range l.active {
		if key.peer == peer && (!inboundOnly || work.inbound) {
			work.cancel()
		}
	}
}

func (l *lanCoordinator) handle(peer, session string, msg wire.LANControl) {
	l.handleFrame(lanKey{peer: peer, session: session, transfer: msg.TransferID}, msg)
}

func (l *lanCoordinator) handleFrame(key lanKey, msg wire.LANControl) {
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
		if key.local != nil {
			key.local.close()
		}
		return
	}
	ctx, w := l.begin(context.Background(), key, true)
	if w == nil {
		l.rejectOffer(key)
		return
	}
	go func() {
		if key.local != nil {
			defer key.local.close()
		}
		defer l.finish(key, w)
		l.receiveLAN(ctx, key, msg, w.cancel)
	}()
}

func (l *lanCoordinator) rejectOffer(key lanKey) {
	select {
	case l.reject <- struct{}{}:
	default:
		if key.local != nil {
			key.local.close()
		}
		return
	}
	if !l.b.e.startPeerWork() {
		<-l.reject
		if key.local != nil {
			key.local.close()
		}
		return
	}
	go func() {
		defer l.b.e.lifecycle.opWG.Done()
		defer func() { <-l.reject }()
		if key.local != nil {
			defer key.local.close()
		}
		if l.controlReady(key) != "" {
			return
		}
		msg := wire.LANControl{T: wire.LANAccept, Reason: "busy"}
		if l.fileCommitted(key) {
			msg = wire.LANControl{T: wire.LANComplete, Status: "received"}
		}
		_ = l.control(context.Background(), key, msg)
	}()
}

func (l *lanCoordinator) control(ctx context.Context, key lanKey, frame wire.LANControl) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	frame.TransferID = key.transfer
	if key.local != nil {
		frame.V = wire.Version
		if !frame.Valid() {
			return landirect.ErrUnreachable
		}
		return key.local.send(ctx, frame)
	}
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
		if reason := l.policy(target.id, false); reason != "" {
			h.Report(target, TargetFailed, lanReason(reason))
			continue
		}
		select {
		case l.outgoing <- struct{}{}:
		default:
			h.Report(target, TargetFailed, lanReason("busy"))
			continue
		}
		if !l.b.e.startPeerWork() {
			<-l.outgoing
			h.Report(target, TargetFailed, lanReason("sync_disabled"))
			continue
		}
		go l.runFileSend(lifetime, target, catalog, h)
	}
	return nil
}

func (l *lanCoordinator) runFileSend(lifetime context.Context, target targetKey, catalog lanCatalog, h backendHost) {
	defer l.b.e.lifecycle.opWG.Done()
	defer func() { <-l.outgoing }()
	l.b.e.mu.Lock()
	runtime := l.b.e.lifecycle.sendCtx
	l.b.e.mu.Unlock()
	if runtime == nil {
		h.Report(target, TargetFailed, lanReason("sync_disabled"))
		return
	}
	dialCtx, stopDial := submissionContext(runtime, lifetime)
	defer stopDial()
	if dialCtx.Err() != nil {
		h.Report(target, TargetFailed, ctxErr(dialCtx.Err()))
		return
	}
	key := lanKey{peer: target.id, transfer: wire.NewID(), local: l.dialLocal(dialCtx, target.id)}
	if key.local == nil {
		key.session, _ = l.bridge.LANDirectSession(target.id)
	} else {
		defer l.releaseLocal(key.local)
	}
	if reason := l.ready(key, false); reason != "" {
		h.Report(target, TargetFailed, lanReason(reason))
		return
	}
	ctx, w := l.begin(lifetime, key, false)
	if w == nil {
		h.Report(target, TargetFailed, lanReason("busy"))
		return
	}
	defer l.finish(key, w)
	if key.local != nil {
		l.b.e.lifecycle.opWG.Go(func() { l.readLocal(key.local, false) })
	}
	h.Report(target, TargetSending, nil)
	progress := func(bytes int64) {
		h.ReportProgress(target, "", TransferProgress{BytesSent: bytes, TotalBytes: catalog.total, PartCount: catalog.files})
	}
	err := l.sendLAN(ctx, key, w.frames, catalog, progress)
	if err != nil && key.local != nil && dialCtx.Err() == nil &&
		(err.Code == CodeLANUnreachable || err.Code == CodeCancelled && key.local.ctx.Err() != nil && !errors.Is(err, errLANRemoteCancelled)) {
		key.local.close()
		if l.lookupFileReceipt(dialCtx, key) {
			err = nil
		} else if err.Code == CodeCancelled {
			err = lanReason("lan_unreachable")
		}
	}
	if err != nil {
		h.Report(target, TargetFailed, err)
		return
	}
	progress(catalog.total)
	h.ReportReceipt(target, TargetSent, ReceiptStageRemoteReceived, nil)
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
		return errLANRemoteCancelled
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
			if frame, ok := lastLANFrame(frames); ok {
				if frame.T == wire.LANComplete {
					return frame, nil
				}
				return wire.LANControl{}, lanReason(frame.Reason)
			}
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

// A peer may close immediately after writing the receipt or cancellation.
// The reader queues that frame before signalling the connection loss.
func lastLANFrame(frames <-chan wire.LANControl) (wire.LANControl, bool) {
	for range cap(frames) {
		select {
		case frame := <-frames:
			if frame.T == wire.LANComplete || frame.T == wire.LANCancel {
				return frame, true
			}
		default:
			return wire.LANControl{}, false
		}
	}
	return wire.LANControl{}, false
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
			if frame, ok := lastLANFrame(frames); ok {
				if frame.T == wire.LANComplete {
					return nil
				}
				return lanReason(frame.Reason)
			}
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
	e := l.b.e
	ticket := receiveTicket{
		auditGen: e.auditGeneration(), started: time.Now(), source: DeviceID(key.peer), backend: l.b.id,
	}
	dedup := l.fileDedup(key)
	if _, committed, err := e.st.LookupDedup(dedup.Key, dedup.NowMs, dedup.TTLMs); err != nil || committed {
		if committed && l.controlReady(key) == "" {
			_ = l.control(ctx, key, wire.LANControl{T: wire.LANComplete, Status: "received"})
		} else {
			_ = l.control(ctx, key, wire.LANControl{T: wire.LANAccept, Reason: "rejected"})
		}
		return
	}
	host, dest, reason := l.lanDestination(key, offer)
	if reason != "" {
		l.auditFilePolicyRejection(key, offer, reason)
		_ = l.control(context.WithoutCancel(ctx), key, wire.LANControl{T: wire.LANAccept, Reason: reason})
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
	failure := l.pullLAN(ctx, key, offer, ep, host, dest, dedup, op, ticket)
	if failure == "" {
		e.finishReceiveOp(op, ReceiveCommitted, nil)
		_ = l.control(ctx, key, wire.LANControl{T: wire.LANComplete, Status: "received"})
		return
	}
	e.finishReceiveOp(op, ReceiveFailed, lanReason(failure))
	_ = l.control(context.WithoutCancel(ctx), key, wire.LANControl{T: wire.LANCancel, Reason: failure})
}

func (l *lanCoordinator) auditFilePolicyRejection(key lanKey, offer wire.LANControl, reason string) {
	var category string
	switch reason {
	case "files_disabled":
		category = audit.ReasonFilePolicy
	case "sync_disabled":
		category = audit.ReasonSyncDisabled
	default:
		return
	}
	if l.b.e.audit == nil || l.controlReady(key) != "" {
		return
	}
	kind := DiagnosticContentKind("files")
	if offer.IsDir {
		kind = "directory"
	}
	l.b.e.auditRecordReceiveRejected(key.peer, l.b.id, RouteLANDirect, kind, offer.TotalBytes, offer.FileCount, category)
}

func (l *lanCoordinator) fileDedup(key lanKey) store.Dedup {
	e := l.b.e
	return store.Dedup{Key: store.DedupKey{Source: key.peer, Transfer: key.transfer, View: "lan_direct"},
		NowMs: time.Now().UnixMilli(), TTLMs: e.res.SyncDedupTTL.Milliseconds(), Max: e.res.MaxSyncDedupEntries}
}

func (l *lanCoordinator) fileCommitted(key lanKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, work := range l.active {
		if work.inbound && k.peer == key.peer && k.transfer == key.transfer {
			return false
		}
	}
	d := l.fileDedup(key)
	_, committed, err := l.b.e.st.LookupDedup(d.Key, d.NowMs, d.TTLMs)
	return err == nil && committed
}

func (l *lanCoordinator) replyFileResult(ctx context.Context, key lanKey) {
	ctx, cancel := context.WithTimeout(ctx, landirect.DialTimeout)
	defer cancel()
	l.mu.Lock()
	var active <-chan struct{}
	for k, work := range l.active {
		if work.inbound && k.peer == key.peer && k.transfer == key.transfer {
			active = work.done
		}
	}
	l.mu.Unlock()
	if active != nil {
		select {
		case <-active:
		case <-ctx.Done():
			return
		}
	}
	frame := wire.LANControl{T: wire.LANAccept, Reason: "rejected"}
	if l.controlReady(key) == "" && l.fileCommitted(key) {
		frame = wire.LANControl{T: wire.LANComplete, Status: "received"}
	}
	_ = l.control(ctx, key, frame)
}

func (l *lanCoordinator) lookupFileReceipt(ctx context.Context, key lanKey) bool {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	key.local = l.dialLocal(ctx, key.peer)
	if key.local == nil {
		return false
	}
	defer l.releaseLocal(key.local)
	if err := l.control(ctx, key, wire.LANControl{T: wire.LANResultQuery}); err != nil {
		return false
	}
	deadline, _ := ctx.Deadline()
	_ = key.local.raw.SetReadDeadline(deadline)
	unlink := context.AfterFunc(ctx, key.local.close)
	defer unlink()
	kind, raw, err := key.local.wire.ReadRaw()
	return err == nil && kind == wire.LANComplete && validFileReceipt(raw, key.transfer) && l.controlReady(key) == ""
}

func (l *lanCoordinator) lanDestination(key lanKey, offer wire.LANControl) (LANDirectDestination, landirect.Destination, string) {
	if reason := l.ready(key, true); reason != "" {
		if reason == "lan_unreachable" {
			reason = "rejected"
		}
		return LANDirectDestination{}, landirect.Destination{}, reason
	}
	return l.files.destination(key.peer, offer, func() error {
		if reason := l.ready(key, true); reason != "" {
			return lanReason(reason)
		}
		return nil
	})
}

func (files *lanFileStorage) destination(peer string, offer wire.LANControl, authorize func() error) (LANDirectDestination, landirect.Destination, string) {
	if files == nil {
		return LANDirectDestination{}, landirect.Destination{}, "unsupported"
	}
	host, err := files.resolve()
	if err != nil || host.Adopt == nil || !filepath.IsAbs(host.Directory) {
		return LANDirectDestination{}, landirect.Destination{}, "rejected"
	}
	dest := landirect.Destination{PeerID: peer, Dir: host.Directory, StateDir: files.resumeDir,
		TotalBytes: offer.TotalBytes, FileCount: offer.FileCount, EntryCount: offer.EntryCount, Identity: host.Identity,
		BeforePublish: func() error {
			if err := authorize(); err != nil {
				return err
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

func (l *lanCoordinator) pullLAN(ctx context.Context, key lanKey, offer wire.LANControl, ep *landirect.Endpoint, host LANDirectDestination, dest landirect.Destination, dedup store.Dedup, op OperationID, ticket receiveTicket) string {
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
	if err := l.commitLAN(ctx, key, host, roots, dedup, ticket); err != nil {
		return "user_cancelled"
	}
	return ""
}

func (l *lanCoordinator) commitLAN(ctx context.Context, key lanKey, host LANDirectDestination, roots []landirect.ReceivedRoot, dedup store.Dedup, ticket receiveTicket) *Error {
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
	e.cs.retainLocked(c)
	e.cs.mu.Unlock()
	defer func() { _ = e.ReleaseContent(context.Background(), handle.LeaseID) }()
	processed, failure := e.processContent(ctx, pipelineReceived, c, pipelineOrigin{kind: "remote_device", deviceID: DeviceID(key.peer)})
	if failure != nil {
		return failure
	}
	defer e.cs.unref(processed.c)
	if !processed.policy.Persist {
		return newErr(CodePermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	prepared, failure := e.prepareHistory(ctx, processed)
	if failure != nil {
		return failure
	}
	defer prepared.discard(e.hist.dir)
	e.commitGate.RLock()
	if ctx.Err() != nil || l.controlReady(key) != "" {
		e.commitGate.RUnlock()
		return newErr(CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	e.publishMu.Lock()
	e.hist.mu.Lock()
	e.mu.Lock()
	var evictions []historyEviction
	id := HistoryID(prepared.item.ID)
	if l.policyLocked(key.peer, true) != "" ||
		(key.local != nil && !l.candidateAuthorized(key.peer, key.local.candidate)) {
		failure = newErr(CodePermissionDenied, "LAN Direct receive is no longer authorized")
	} else {
		evictions, failure = e.commitPreparedHistoryLocked(ctx, processed, prepared, &dedup, false)
		if failure == nil {
			e.publishHistoryLocked(id, evictions)
		}
	}
	e.mu.Unlock()
	e.hist.mu.Unlock()
	e.publishMu.Unlock()
	e.commitGate.RUnlock()
	if failure != nil {
		return failure
	}
	generation := ticket.auditGen
	e.recordHistoryEvictions(generation, evictions)
	ticket.auditTransfer = &AuditReceiveTransfer{Route: string(RouteLANDirect), DeliveryMode: string(DeliveryLive)}
	e.auditRecordReceive(ticket, processed.c, processed.auditRecs, processed.policy, id, nil)
	e.enqueueCommitEnrichment(generation, string(id), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
	e.notifyObservers(plugin.EventCommitted, string(id))
	return nil
}
