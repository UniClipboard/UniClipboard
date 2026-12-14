package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var errReceiveDiscarded = fault.New(fault.Cancelled, "receive discarded by user")

// pendingRecv is an admitted clip waiting for its body. Admission reserved
// storage, so an unclaimed grant must give it back when it expires.
type pendingRecv struct {
	adm       *receiveAdmission
	parts     []rpc.ClipPart
	total     int64
	fileCount int
	timer     *time.Timer
	route     delivery.TransportRoute
}

// rxState holds the grants of one backend; it has its own lock.
type rxState struct {
	mu sync.Mutex
	m  map[string]*pendingRecv
}

// OpenReceive decides on the clip header alone (sync-backend-contract §5).
func (e *Node) peerOpenReceive(ctx context.Context, b *delivery.PeerBackend, o rpc.ReceiveOpen) (rpc.ReceiveGrant, error) {
	discard := rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}
	s, err := b.Authenticated(o.ConnectionID, o.SessionToken)
	if err != nil {
		return discard, err
	}
	peer, live, rev := s.Peer, !s.Ended(), s.Trust
	if binding, cur, ok := b.TrustedBinding(peer); !live || !ok || cur != rev || !binding.SyncEnabled {
		return discard, nil
	}
	return e.openReceive(ctx, b, peer, o.Clip, o.ConnectionID, nil)
}

func (e *Node) openReceive(ctx context.Context, b *delivery.PeerBackend, peer string, msg rpc.Clip, connID string, local *lan.Conn) (rpc.ReceiveGrant, error) {
	discard := rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}
	var route delivery.TransportRoute
	if local != nil {
		route = delivery.RouteLANDirect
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
	if err := e.checkClipLimits(parts); err != nil {
		kind := receivePartsKind(parts)
		outcome, code := receiveFailureOutcome(err)
		if outcome == "failed" {
			outcome = "rejected"
		}
		_, endTrace := e.startReceiveTrace(b.ID(), kind, msg.TraceParent)
		e.finishReceiveTrace(&receiveTicket{backend: b.ID(), kind: kind, endTrace: endTrace}, outcome, code)
		if code == fault.LimitExceeded {
			e.auditRecordReceiveRejected(peer, b.ID(), route, kind, total, fileCount, audit.ReasonSizeLimit)
			discard.Reason = rpc.CodeLimitExceeded
		}
		return discard, nil
	}
	var evidence *AuditReceiveTransfer
	if e.obs.Recorder() != nil {
		evidence = &AuditReceiveTransfer{Route: string(delivery.RouteLANDirect), DeliveryMode: string(DeliveryLive)}
		if local == nil {
			evidence.Route = string(delivery.RouteP2P)
			evidence.P2P = &AuditReceivePath{Bytes: total, TransportPath: b.SendSessionPath(peer, connID)}
		}
	}
	request := receiveRequest{
		hedgeView: peerbackend.HedgeView(ctx), hedgeRoute: hedgeReceiveP2P,
		auditTransfer: evidence,
		catchupID:     msg.ReconnectCandidate,
		sendSeq:       uint64(msg.SendSeq), sendIntent: msg.SendIntent,
		sourceApplication: msg.SourceApplication, traceParent: msg.TraceParent, backend: b.ID(), source: ids.Device(peer), origin: msg.Origin,
		transfer: msg.WireID, view: msg.Hash, total: total, parts: parts,
	}
	if local != nil {
		request.ctx = ctx
		request.lan = &lanReceiveCommit{revision: local.Binding().Revision, bindingID: local.Binding().ID}
	}
	adm, ok := e.admitReceive(request)
	if !ok {
		return discard, nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		adm.fail("", fault.New(fault.Internal, "receive id generation failed"))
		return discard, rpc.NewError(rpc.CodeInternal)
	}
	id := hex.EncodeToString(raw[:])
	pr := &pendingRecv{adm: adm, parts: msg.Parts, total: total, fileCount: fileCount, route: route}
	pr.timer = time.AfterFunc(rpc.ReceiveOpenTTLMs*time.Millisecond, func() {
		if e.takeRecv(id) != nil {
			adm.fail("", fault.New(fault.Timeout, "receive grant expired"))
		}
	})
	e.rx.mu.Lock()
	if e.rx.m == nil {
		e.rx.m = map[string]*pendingRecv{}
	}
	e.rx.m[id] = pr
	e.rx.mu.Unlock()
	return rpc.ReceiveGrant{Decision: rpc.DecisionAccept, ReceiveID: &id}, nil
}

func (e *Node) takeRecv(id string) *pendingRecv {
	e.rx.mu.Lock()
	defer e.rx.mu.Unlock()
	pr := e.rx.m[id]
	delete(e.rx.m, id)
	return pr
}

// Receive reads every part of an admitted clip and hands it to the pipeline.
func (e *Node) peerReceive(ctx context.Context, b *delivery.PeerBackend, receiveID string, parts plugin.ReceiveParts) (string, error) {
	pr := e.takeRecv(receiveID)
	if pr == nil {
		return "", rpc.NewError(rpc.CodeNotFound)
	}
	pr.timer.Stop()
	t := &pr.adm.ticket
	readCtx, cancelRead := context.WithCancel(ctx)
	defer cancelRead()
	if d := t.claim.hedge; d != nil {
		stop := context.AfterFunc(d.ctx, cancelRead)
		defer stop()
	}
	opID := e.startReceiveRoute(ReceiveOperation{
		BackendID: b.ID(), PeerID: t.source, State: ReceiveReceiving,
		ContentKind: string(t.kind), FileCount: pr.fileCount, TransportRoute: pr.route,
		Progress: ReceiveProgress{TotalBytes: pr.total, PartCount: len(pr.parts)},
	}, t.route, func() {
		cancelRead()
		if d := t.claim.hedge; d != nil {
			e.discardHedgeClaim(t.claim.identity(), d, b.ID())
		}
	})
	var received int64
	onRead := func(delta int64, partIdx int) {
		received += delta
		e.updateReceiveProgress(opID, received, partIdx)
	}
	var readStarted time.Time
	if t.auditTransfer != nil && t.auditTransfer.P2P != nil {
		readStarted = time.Now()
	}
	snap, dir, err := pr.readClip(readCtx, parts, onRead)
	if !readStarted.IsZero() {
		duration := time.Since(readStarted).Milliseconds()
		t.auditTransfer.P2P.DurationMs = &duration
	}
	if errors.Is(err, wire.ErrClipCancelled) {
		err = fault.New(fault.Cancelled, "cancelled by sender")
	}
	outcome, err := pr.adm.finishBody(snap, dir, err)
	switch {
	case outcome == receive.Discarded:
		e.finishReceiveOp(opID, ReceiveDiscarded, nil)
		return rpc.OutcomeDiscard, nil
	case outcome.Committed():
		e.finishReceiveOp(opID, ReceiveCommitted, nil)
		return rpc.OutcomeCommit, nil
	}
	if errors.Is(err, errReceiveHashMismatch) {
		err = rpc.NewError(rpc.CodeInvalidState)
	} else if err == nil {
		err = rpc.NewError(rpc.CodeUnavailable)
	}
	e.finishReceiveOp(opID, ReceiveFailed, err)
	return "", err
}

type receiveBodyReader struct {
	r       io.Reader
	route   *receive.Route
	partIdx int
	onRead  func(delta int64, partIdx int)
}

func (r *receiveBodyReader) Read(p []byte) (int, error) {
	if r.route.Discarded() {
		return 0, errReceiveDiscarded
	}
	n, err := r.r.Read(p)
	if r.route.Discarded() {
		return 0, errReceiveDiscarded
	}
	if n > 0 && r.onRead != nil {
		r.onRead(int64(n), r.partIdx)
	}
	return n, err
}

func (pr *pendingRecv) readClip(ctx context.Context, parts plugin.ReceiveParts, onRead func(int64, int)) (snap clip.Snapshot, dir string, err error) {
	route := pr.adm.ticket.route
	for want := range pr.parts {
		if route.Discarded() {
			return snap, dir, errReceiveDiscarded
		}
		idx, body, nerr := parts.Next(ctx)
		if nerr != nil {
			if errors.Is(nerr, io.EOF) {
				nerr = rpc.NewError(rpc.CodeInvalidState)
			}
			return snap, dir, nerr
		}
		if idx != want {
			_ = body.Close()
			return snap, dir, rpc.NewError(rpc.CodeInvalidState)
		}
		tracked := &receiveBodyReader{r: body, route: route, partIdx: idx, onRead: onRead}
		err = pr.readPart(pr.parts[idx], tracked, &snap, &dir)
		_ = body.Close()
		if err != nil {
			return snap, dir, err
		}
	}
	if route.Discarded() {
		return snap, dir, errReceiveDiscarded
	}
	if _, extra, nerr := parts.Next(ctx); !errors.Is(nerr, io.EOF) {
		if extra != nil {
			_ = extra.Close()
		}
		return snap, dir, rpc.NewError(rpc.CodeInvalidState)
	}
	return snap, dir, nil
}

func (pr *pendingRecv) readPart(p rpc.ClipPart, body io.Reader, snap *clip.Snapshot, dir *string) error {
	original := p.Kind == "representation" && clip.IsOriginalImage(p.MIME)
	if *dir == "" && (original || p.Kind == "file") {
		inbox := pr.adm.engine.recvDir()
		if err := os.MkdirAll(inbox, 0o700); err != nil {
			return err
		}
		staging, err := os.MkdirTemp(inbox, "clip-")
		if err != nil {
			return err
		}
		*dir = staging
	}
	size := int64(p.Size)
	switch {
	case original:
		part, err := wire.StageOriginalImage(*dir, p.MIME, size, body)
		if err != nil {
			return err
		}
		snap.Parts = append(snap.Parts, part)
	case p.Kind == "file":
		sub, err := os.MkdirTemp(*dir, "f-")
		if err != nil {
			return err
		}
		name := wire.SafeName(p.Name)
		path := filepath.Join(sub, name)
		if err := writeBody(path, body, size); err != nil {
			return err
		}
		snap.Files = append(snap.Files, clip.File{Name: name, Path: path, Size: size})
	default:
		data, err := io.ReadAll(io.LimitReader(body, size+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != size {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		if p.MIME == directory.MIME {
			if err := pr.validateManifest(data); err != nil {
				return err
			}
		}
		snap.Parts = append(snap.Parts, clip.Part{Format: p.MIME, Data: data})
	}
	return nil
}

func (pr *pendingRecv) validateManifest(data []byte) error {
	sizes := make([]int64, 0, pr.fileCount)
	for _, part := range pr.parts {
		if part.Kind == "file" {
			sizes = append(sizes, int64(part.Size))
		}
	}
	if _, err := directory.Decode(data, sizes); err != nil {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	return nil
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
		err = rpc.NewError(rpc.CodeInvalidState)
	}
	return err
}
