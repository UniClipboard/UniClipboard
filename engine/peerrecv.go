package engine

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/directory"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var errReceiveDiscarded = newErr(CodeCancelled, "receive discarded by user")

// pendingRecv is an admitted clip waiting for its body. Admission reserved
// storage, so an unclaimed grant must give it back when it expires.
type pendingRecv struct {
	adm       peerbackend.Admission
	peer      DeviceID
	parts     []rpc.ClipPart
	total     int64
	kind      string
	fileCount int
	hash      string
	timer     *time.Timer
	audit     *AuditReceiveTransfer
	route     TransportRoute
}

// peerReceiveGrants owns the admitted bodies awaiting a one-time claim.
type peerReceiveGrants struct {
	mu sync.Mutex
	m  map[string]*pendingRecv
}

// OpenReceive decides on the clip header alone (sync-backend-contract §5).
func (b *peerProcBackend) OpenReceive(ctx context.Context, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error) {
	discard := rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}
	b.authority.mu.Lock()
	b.authority.sweepLocked(time.Now())
	s := b.authority.sessions[o.ConnectionID]
	if s == nil {
		b.authority.mu.Unlock()
		return discard, rpcErr(rpc.CodeNotFound)
	}
	if subtle.ConstantTimeCompare([]byte(s.token), []byte(o.SessionToken)) != 1 {
		b.authority.mu.Unlock()
		return discard, rpcErr(rpc.CodePermission)
	}
	peer, live := s.peerID, s.ended.IsZero()
	rev := s.trustRev
	b.authority.mu.Unlock()
	if cur, ok := b.trustRevision(peer); !live || !ok || cur != rev {
		return discard, nil
	}
	if !b.syncEnabled(peer) {
		return discard, nil
	}
	return b.openReceive(ctx, peer, o.Clip, o.ConnectionID, nil)
}

func (b *peerProcBackend) openReceive(ctx context.Context, peer string, msg rpc.Clip, connID string, local *lanLocalConnection) (rpc.ReceiveGrant, error) {
	discard := rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}
	var route TransportRoute
	if local != nil {
		route = RouteLANDirect
	}
	var total int64
	var fileCount int
	parts := make([]receivePart, len(msg.Parts))
	for i, p := range msg.Parts {
		total += int64(p.Size)
		if p.Kind == "file" {
			fileCount++
		}
		parts[i] = receivePart{file: p.Kind == "file", mime: p.MIME, size: int64(p.Size)}
	}
	kind := receivePartsKind(parts)
	if err := b.e.checkClipLimits(msg.Parts); err != nil {
		outcome, code := receiveFailureOutcome(err)
		if outcome == "failed" {
			outcome = "rejected"
		}
		backend := diagnosticBackend(b.id)
		_, endTrace := b.e.startSpan(context.Background(), TraceSpanSpec{
			Name:         "unic.sync.receive",
			Kind:         TraceSpanServer,
			RemoteParent: msg.TraceParent,
			Backend:      backend,
			ContentKind:  kind,
		})
		endTrace(TraceSpanFinish{Result: outcome, Code: code, Backend: backend, ContentKind: kind})
		b.e.diagnostic(context.Background(), DiagnosticRecord{Stage: "receive", Result: outcome, Code: code, Backend: backend, ContentKind: kind})
		b.e.logPipelineFailure(context.Background(), "receive", outcome, backend, kind, code)
		if code == CodeLimitExceeded {
			b.e.auditRecordReceiveRejected(peer, b.id, route, kind, total, fileCount, audit.ReasonSizeLimit)
			discard.Reason = rpc.CodeLimitExceeded
		}
		return discard, nil
	}
	var evidence *AuditReceiveTransfer
	if b.e.audit != nil {
		evidence = &AuditReceiveTransfer{Route: string(RouteLANDirect), DeliveryMode: string(DeliveryLive)}
		if local == nil {
			evidence.Route = string(RouteP2P)
			evidence.P2P = &AuditReceivePath{Bytes: total, TransportPath: b.sendSessionPath(peer, connID)}
		}
	}
	request := receiveRequest{
		hedgeView: peerbackend.HedgeView(ctx), hedgeRoute: hedgeReceiveP2P,
		auditTransfer: evidence,
		catchupID:     msg.ReconnectCandidate,
		sendSeq:       uint64(msg.SendSeq), sendIntent: msg.SendIntent,
		sourceApplication: msg.SourceApplication, traceParent: msg.TraceParent, backend: b.id, source: DeviceID(peer), origin: msg.Origin,
		transfer: msg.WireID, view: msg.Hash, total: total, parts: parts,
	}
	if local != nil {
		request.ctx = ctx
		request.lan = &lanReceiveCommit{revision: local.candidate.revision, bindingID: local.candidate.bindingID}
	}
	admitted, result := b.e.admitReceiveWithResult(request)
	if result != receiveAdmitted {
		return discard, nil
	}
	adm := admitted.Admission
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		adm.Fail(newErr(CodeInternal, "receive id generation failed"))
		return discard, rpcErr(rpc.CodeInternal)
	}
	id := hex.EncodeToString(raw[:])
	pr := &pendingRecv{
		adm:       adm,
		peer:      DeviceID(peer),
		parts:     msg.Parts,
		total:     total,
		kind:      string(kind),
		fileCount: fileCount,
		hash:      msg.Hash,
		audit:     evidence,
		route:     route,
	}
	pr.timer = time.AfterFunc(rpc.ReceiveOpenTTLMs*time.Millisecond, func() {
		if b.receives.take(id) != nil {
			adm.Fail(newErr(CodeTimeout, "receive grant expired"))
		}
	})
	b.receives.put(id, pr)
	return rpc.ReceiveGrant{Decision: rpc.DecisionAccept, ReceiveID: &id}, nil
}

func (g *peerReceiveGrants) put(id string, pr *pendingRecv) {
	g.mu.Lock()
	if g.m == nil {
		g.m = map[string]*pendingRecv{}
	}
	g.m[id] = pr
	g.mu.Unlock()
}

func (g *peerReceiveGrants) take(id string) *pendingRecv {
	g.mu.Lock()
	defer g.mu.Unlock()
	pr := g.m[id]
	delete(g.m, id)
	return pr
}

// Receive reads every part of an admitted clip and hands it to the pipeline.
func (b *peerProcBackend) Receive(ctx context.Context, receiveID string, parts plugin.ReceiveParts) (string, error) {
	pr := b.receives.take(receiveID)
	if pr == nil {
		return "", rpcErr(rpc.CodeNotFound)
	}
	pr.timer.Stop()
	var discarded atomic.Bool
	readCtx, cancelRead := context.WithCancel(ctx)
	defer cancelRead()
	if pr.adm.SharedContext != nil {
		stop := context.AfterFunc(pr.adm.SharedContext, cancelRead)
		defer stop()
	}
	opID := b.e.startReceiveOp(ReceiveOperation{
		BackendID:      b.id,
		PeerID:         pr.peer,
		State:          ReceiveReceiving,
		ContentKind:    pr.kind,
		FileCount:      pr.fileCount,
		TransportRoute: pr.route,
		Progress: ReceiveProgress{
			TotalBytes: pr.total,
			PartCount:  len(pr.parts),
		},
	}, func() {
		discarded.Store(true)
		cancelRead()
		if pr.adm.Discard != nil {
			pr.adm.Discard()
		}
	})
	b.e.receiveDiscardGuard(opID, pr.adm.MarkDiscard)
	var received int64
	onRead := func(delta int64, partIdx int) {
		if delta <= 0 {
			return
		}
		received += delta
		b.e.updateReceiveProgress(opID, received, partIdx)
	}
	var readStarted time.Time
	if pr.audit != nil && pr.audit.P2P != nil {
		readStarted = time.Now()
	}
	snap, dir, err := b.readClip(readCtx, pr, parts, &discarded, onRead)
	if pr.audit != nil && pr.audit.P2P != nil {
		duration := time.Since(readStarted).Milliseconds()
		pr.audit.P2P.DurationMs = &duration
	}
	if discarded.Load() || errors.Is(err, errReceiveDiscarded) {
		pr.adm.Fail(errReceiveDiscarded)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		b.e.finishReceiveOp(opID, ReceiveDiscarded, nil)
		return rpc.OutcomeDiscard, nil
	}
	if err == nil && snap.Hash() != pr.hash {
		err = rpcErr(rpc.CodeInvalidState) // the content is not what its header promised
	}
	if err != nil {
		if errors.Is(err, wire.ErrClipCancelled) {
			err = newErr(CodeCancelled, "cancelled by sender")
		}
		pr.adm.Fail(err)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		b.e.finishReceiveOp(opID, ReceiveFailed, err)
		return "", err
	}
	if discarded.Load() {
		pr.adm.Fail(errReceiveDiscarded)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		b.e.finishReceiveOp(opID, ReceiveDiscarded, nil)
		return rpc.OutcomeDiscard, nil
	}
	if pr.adm.Complete != nil {
		switch pr.adm.Complete(snap, dir) {
		case "discarded":
			b.e.finishReceiveOp(opID, ReceiveDiscarded, nil)
			return rpc.OutcomeDiscard, nil
		case "committed":
		default:
			err := rpcErr(rpc.CodeUnavailable)
			b.e.finishReceiveOp(opID, ReceiveFailed, err)
			return "", err
		}
	} else {
		pr.adm.Done(snap, dir, true)
	}
	b.e.finishReceiveOp(opID, ReceiveCommitted, nil)
	return rpc.OutcomeCommit, nil
}

type receiveBodyReader struct {
	r         io.Reader
	discarded *atomic.Bool
	partIdx   int
	onRead    func(delta int64, partIdx int)
}

func (r *receiveBodyReader) Read(p []byte) (int, error) {
	if r.discarded != nil && r.discarded.Load() {
		return 0, errReceiveDiscarded
	}
	n, err := r.r.Read(p)
	if r.discarded != nil && r.discarded.Load() {
		return 0, errReceiveDiscarded
	}
	if n > 0 && r.onRead != nil {
		r.onRead(int64(n), r.partIdx)
	}
	return n, err
}

func (b *peerProcBackend) readClip(ctx context.Context, pr *pendingRecv, parts plugin.ReceiveParts, discarded *atomic.Bool, onRead func(int64, int)) (snap clip.Snapshot, dir string, err error) {
	defer func() {
		if err != nil && dir != "" {
			_ = os.RemoveAll(dir)
			dir = ""
		}
	}()
	for want := 0; want < len(pr.parts); want++ {
		if discarded != nil && discarded.Load() {
			return snap, dir, errReceiveDiscarded
		}
		idx, body, nerr := parts.Next(ctx)
		if nerr != nil {
			if discarded != nil && discarded.Load() {
				return snap, dir, errReceiveDiscarded
			}
			if errors.Is(nerr, io.EOF) {
				nerr = rpcErr(rpc.CodeInvalidState)
			}
			return snap, dir, nerr
		}
		if idx != want {
			_ = body.Close()
			return snap, dir, rpcErr(rpc.CodeInvalidState)
		}
		tracked := &receiveBodyReader{r: body, discarded: discarded, partIdx: idx, onRead: onRead}
		p := pr.parts[idx]
		if p.Kind == "representation" && clip.IsOriginalImage(p.MIME) {
			if dir == "" {
				if err = os.MkdirAll(pr.adm.Inbox, 0o700); err == nil {
					dir, err = os.MkdirTemp(pr.adm.Inbox, "clip-")
				}
			}
			var part clip.Part
			if err == nil {
				part, err = wire.StageOriginalImage(dir, p.MIME, int64(p.Size), tracked)
			}
			_ = body.Close()
			if err != nil {
				return snap, dir, err
			}
			snap.Parts = append(snap.Parts, part)
			continue
		}
		if p.Kind == "file" {
			if dir == "" {
				if err = os.MkdirAll(pr.adm.Inbox, 0o700); err == nil {
					dir, err = os.MkdirTemp(pr.adm.Inbox, "clip-")
				}
			}
			var path, name string
			if err == nil {
				name = wire.SafeName(p.Name)
				var sub string
				if sub, err = os.MkdirTemp(dir, "f-"); err == nil {
					path = filepath.Join(sub, name)
					err = writeBody(path, tracked, int64(p.Size))
				}
			}
			_ = body.Close()
			if err != nil {
				return snap, dir, err
			}
			snap.Files = append(snap.Files, clip.File{Name: name, Path: path, Size: int64(p.Size)})
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(tracked, int64(p.Size)+1))
		_ = body.Close()
		if rerr != nil {
			return snap, dir, rerr
		}
		if int64(len(data)) != int64(p.Size) {
			return snap, dir, rpcErr(rpc.CodeInvalidState)
		}
		if p.MIME == directory.MIME {
			var sizes []int64
			for _, part := range pr.parts {
				if part.Kind == "file" {
					sizes = append(sizes, int64(part.Size))
				}
			}
			if _, err := directory.Decode(data, sizes); err != nil {
				return snap, dir, rpcErr(rpc.CodeInvalidArgument)
			}
		}
		snap.Parts = append(snap.Parts, clip.Part{Format: p.MIME, Data: data})
	}
	if discarded != nil && discarded.Load() {
		return snap, dir, errReceiveDiscarded
	}
	if _, _, nerr := parts.Next(ctx); !errors.Is(nerr, io.EOF) {
		if discarded != nil && discarded.Load() {
			return snap, dir, errReceiveDiscarded
		}
		return snap, dir, rpcErr(rpc.CodeInvalidState)
	}
	return snap, dir, nil
}

func writeBody(path string, r io.Reader, n int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w, err := io.Copy(f, io.LimitReader(r, n+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && w != n {
		err = rpcErr(rpc.CodeInvalidState)
	}
	return err
}

// checkClipLimits rejects a clip over the protocol caps or the configured
// limits, judged on the header alone.
func (e *Engine) checkClipLimits(parts []rpc.ClipPart) error {
	e.mu.Lock()
	lim := e.settings.value.Limits
	fileMax := e.settings.value.Sync.CrossNetworkFileMaxBytes
	e.mu.Unlock()
	if err := checkClipDirectoryParts(parts, fileMax); err != nil {
		return err
	}
	var total, fileBytes int64
	for _, p := range parts {
		n := int64(p.Size)
		if p.MIME == directory.ReferenceMIME || (p.MIME == directory.MIME && (n <= 0 || n > directory.MaxManifest)) {
			return rpcErr(rpc.CodeInvalidArgument)
		}
		if n < 0 || (p.Kind == "file" && (n > wire.MaxFileBytes || n > lim.fileByteLimit())) {
			return rpcErr(rpc.CodeLimitExceeded)
		}
		if p.Kind == "file" {
			if fileMax == 0 || n > fileMax-fileBytes {
				return rpcErr(rpc.CodeLimitExceeded)
			}
			fileBytes += n
		}
		if p.Kind == "representation" {
			maxSize := int64(wire.MaxPartBytes)
			if clip.IsOriginalImage(p.MIME) {
				maxSize = clip.MaxOriginalImageBytes
			}
			if n > maxSize {
				return rpcErr(rpc.CodeLimitExceeded)
			}
		}
		if n > min(int64(wire.MaxTotal), lim.MaxTotalBytes)-total {
			return rpcErr(rpc.CodeLimitExceeded)
		}
		total += n
	}
	return nil
}

func checkClipDirectoryParts(parts []rpc.ClipPart, fileMax int64) error {
	for i, p := range parts {
		if p.MIME == directory.MIME && (i != 0 || p.Kind != "representation") {
			return rpcErr(rpc.CodeInvalidArgument)
		}
	}
	if len(parts) == 0 || parts[0].MIME != directory.MIME {
		return nil
	}
	if fileMax == 0 {
		return rpcErr(rpc.CodeLimitExceeded)
	}
	for _, p := range parts[1:] {
		if p.Kind != "file" {
			return rpcErr(rpc.CodeInvalidArgument)
		}
	}
	return nil
}
