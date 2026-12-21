package delivery

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const relayCleanupTimeout = relay.CleanupTimeout

type relayPlan struct {
	waitAuth           relay.AuthWait
	reservationCleanup func(func())
	peerPK             []byte
	route              store.RelayRoute
	effectiveMax       int64
	key                Target
	view               BackendView
	clip               wire.Clip
	packedImages       map[int]io.ReadCloser
	rejection          *fault.Error
}

func (s *Service) relayTargets(v BackendView) []store.Device {
	if len(v.Devices) == 1 {
		d, err := s.st.Device(string(v.Devices[0]))
		if err != nil {
			return nil
		}
		return []store.Device{d}
	}
	ds, err := s.st.Devices()
	if err != nil {
		return nil
	}
	return ds
}

func (b *PeerBackend) planRelayFallbacks(v BackendView, live map[string]bool) ([]*peerTarget, *fault.Error) {
	s := b.s
	if s.Relay == nil || !syncpolicy.OutboundCloud(b.syncSettings()) {
		return nil, nil
	}
	cli, _, limit, ok := s.Relay.SnapshotClient()
	if !ok {
		return nil, nil
	}
	_, trusted, official := s.Relay.Directory(context.Background(), false)

	var plans []*peerTarget
	var sizeErr *fault.Error
	for _, d := range s.relayTargets(v) {
		if live[d.ID] || !v.AllowsDevice(d.ID) {
			continue
		}
		binding, err := s.st.InstanceBinding(d.ID, string(b.id))
		if err != nil || !devices.Authorized(d, binding) || !binding.SyncEnabled {
			continue
		}
		route, err := s.Relay.RelayRoute(d.ID)
		if err != nil || !relay.RouteCanRefresh(cli, route, trusted, official) {
			continue
		}
		pv := v
		if !v.Manual && !pv.FilterBinding(binding.Policy) {
			continue
		}
		next, tooLarge := b.offlineSend(pv, d, binding, route, limit)
		if tooLarge {
			if v.Manual {
				sizeErr = fault.New(api.CodeLimitExceeded, "content exceeds relay size limit while peer is offline")
			}
			continue
		}
		plans = append(plans, next)
	}
	return plans, sizeErr
}

func (b *PeerBackend) offlineSend(v BackendView, d store.Device, binding store.Binding, route store.RelayRoute, limit int64) (*peerTarget, bool) {
	if route.MaxBytes > 0 {
		limit = min(limit, route.MaxBytes)
	}
	var rejection *fault.Error
	if !v.Set.SupportedBy(route) {
		rejection = UnsupportedOriginalImage()
	} else if v.Set.Total > limit && !v.Set.HasTIFF() {
		return nil, true
	}
	key := Target{Backend: b.id, Kind: api.TargetDevice, ID: d.ID}
	return &peerTarget{
		b:    b,
		s:    devices.Session[operations.CatchupClipboard]{Peer: d.ID, Binding: binding.ID, BindingRevision: binding.AuthRevision},
		view: v, key: key, clip: b.clipOf(v),
		relay: relayPlan{peerPK: d.PublicKey, route: route, effectiveMax: limit, key: key, view: v, clip: b.wireClipOf(v), rejection: rejection},
	}, false
}

func (b *PeerBackend) wireClipOf(v BackendView) wire.Clip {
	c := wire.Clip{
		SourceApplication:  v.Set.Content.Source.Clone(),
		T:                  "clip",
		ID:                 v.ID,
		Origin:             b.s.ident.DeviceID(),
		TS:                 max(v.TsMs, 0),
		Hash:               v.Set.Hash,
		ReconnectCandidate: v.ReconnectCatchup.ID,
	}
	if v.SendSeq != 0 {
		c.SendSeq, c.SendIntent = v.SendSeq, v.SendIntent()
	}
	for _, p := range v.Set.Parts {
		pm := wire.PartMeta{Size: p.Desc.Size}
		if p.Desc.Kind == api.PartFile {
			pm.Kind, pm.Name = "file", p.Desc.Name
		} else if clip.IsOriginalImage(p.Desc.MIME) {
			pm.Kind, pm.Name = "image", p.Desc.MIME
		} else {
			pm.Kind, pm.Name = "fmt", p.Desc.MIME
		}
		c.Parts = append(c.Parts, pm)
	}
	return c
}

func (b *PeerBackend) wakePeer(peerID string) {
	if bridge, ok := b.pb.(plugin.PeerRelayBridge); ok {
		bridge.WakePeer(peerID)
	}
}

func isTextOnlySendSet(set SendSet) bool {
	if len(set.Parts) == 0 {
		return false
	}
	for _, p := range set.Parts {
		if p == nil || p.Desc.Kind != api.PartRepresentation {
			return false
		}
		mimeType := strings.ToLower(strings.TrimSpace(p.Desc.MIME))
		if semi := strings.IndexByte(mimeType, ';'); semi >= 0 {
			mimeType = strings.TrimSpace(mimeType[:semi])
		}
		if !strings.HasPrefix(mimeType, "text/") {
			return false
		}
	}
	return true
}

func deleteRelayTransfer(parent context.Context, cli *relayclient.Client, route store.RelayRoute, transferID string) {
	ctx, cancel := context.WithTimeout(parent, relayCleanupTimeout)
	defer cancel()
	_ = cli.DeleteTransferAsSender(ctx, route.MailboxID, route.DeliveryToken, transferID)
}

// A host may be waiting for a profile lock even after cancellation. Only
// credentials run in the worker. It cannot create or retry a transfer.
func (d *peerTarget) waitRelayAuth(ctx context.Context, rejected bool, authorize func(context.Context) bool) bool {
	b, old := d.b, d.s
	wake, unwatch := b.s.Relay.WatchPeerUp(old.Peer)
	defer unwatch()
	rt := b.s.rt
	if !rt.AdmitWorkers(1) {
		return false
	}
	authCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		defer rt.Workers.Done()
		done <- authorize(authCtx)
	}()
	// Check after subscribing so a connection published during setup wins too.
	for {
		var recheck <-chan time.Time
		if next, ok := b.ActiveSession(old.Peer); ok && next.Binding == old.Binding && next.BindingRevision == old.BindingRevision &&
			syncpolicy.OutboundP2P(b.syncSettings()) {
			if !rejected && b.sessionEvidence != nil && b.SendSessionPath(next.Peer, next.Connection) != rpc.LinkPathDirect {
				// A path can become direct without a new session. Recheck only
				// passive evidence until the session can take over.
				recheck = time.After(100 * time.Millisecond)
			} else if b.peerDeliveryAuthorized(next) {
				return false
			}
		}
		select {
		case <-wake:
		case <-recheck:
		case <-ctx.Done():
			return false
		case ok := <-done:
			return ok
		}
	}
}

func (b *PeerBackend) sendViaRelay(ctx context.Context, plan relayPlan, h DispatchReporter, queued time.Time) (fact Fact, err error) {
	span := b.s.Relay.Load().Quality(plan.route.RelayOrigin).Start()
	if !queued.IsZero() {
		span.Record("queue", "succeeded", plan.view.Set.Total, time.Since(queued))
	}
	defer func() {
		phase := "store"
		if fact.Route == api.RouteHybrid || plan.clip.Hedged || err == nil && fact.Receipt != api.ReceiptStageRelayStored {
			phase = "mixed"
		}
		result := relayclient.Result(err)
		if err != nil && ctx.Err() != nil {
			result = relayclient.Result(ctx.Err())
		}
		if fact.Receipt == api.ReceiptStageRemoteDiscarded {
			result = "discarded"
		}
		span.End(phase, result, plan.view.Set.Total)
	}()
	started := time.Now()
	s := b.s
	limit, canUseCompatibility, err := b.checkRelaySend(ctx, plan)
	if err != nil {
		return Fact{CanUseCompatibility: canUseCompatibility}, err
	}
	plan.effectiveMax = limit
	cli, _, ok := s.Relay.OutboundClient(relay.WithAuthWait(ctx, plan.waitAuth), plan.route, true)
	if !ok {
		return Fact{CanUseCompatibility: true}, fault.Retryable(fault.New(api.CodeUnavailable, "relay route or credential is unavailable"))
	}
	checked := time.Now()

	var cleanupPacked func()
	plan, cleanupPacked, err = s.packRelayImages(ctx, plan)
	if err != nil {
		return Fact{}, err
	}
	defer cleanupPacked()
	hdrBytes, err := relaycrypto.EncodePlaintextHeader(plan.clip)
	if err != nil {
		return Fact{}, err
	}
	bodyBytes := RelayBodySize(plan.clip)
	if bodyBytes > plan.effectiveMax {
		return Fact{CanUseCompatibility: true}, fault.New(api.CodeLimitExceeded, "content exceeds relay size limit")
	}
	plainTotal := int64(len(hdrBytes)) + bodyBytes
	chunkSize, totalChunks, err := relaycrypto.ChunkParams(plainTotal)
	if err != nil {
		return Fact{}, fault.New(api.CodeLimitExceeded, "content too large for relay chunking")
	}
	if plainTotal+int64(totalChunks)*relaycrypto.GCMTagSize > plan.effectiveMax {
		return Fact{CanUseCompatibility: true}, fault.New(api.CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	bodies, err := NewRelayChunkBodies(s.cs, s.recvDir(), plan.view.Set, chunkSize, totalChunks, plainTotal)
	if err != nil {
		return Fact{}, err
	}
	defer bodies.Close()
	env, prep, err := s.sealRelayPayload(ctx, cli.Origin(), plan, hdrBytes, chunkSize, totalChunks, bodies.Write)
	if err != nil {
		return Fact{}, err
	}
	prep.Queue, prep.Checks = started.Sub(queued), checked.Sub(started)
	if err := b.authorizeCatchupSend(ctx, plan.key.ID, plan.view); err != nil {
		return Fact{}, err
	}
	if _, ok := s.Relay.CurrentPeerRoute(plan.route); !ok {
		return Fact{CanUseCompatibility: true}, fault.Retryable(fault.New(api.CodeUnavailable, "relay route is unavailable"))
	}
	return b.uploadRelay(ctx, plan, h, cli, env, bodies, prep)
}

func (b *PeerBackend) uploadRelay(ctx context.Context, plan relayPlan, h DispatchReporter, cli *relayclient.Client, env relaycrypto.Envelope, bodies RelayBodies, prep *relayclient.CreatePreparation) (Fact, error) {
	totalChunks, totalCT := env.TotalChunks, env.TotalCiphertextBytes
	createCtx := relay.WithAuthWait(ctx, plan.waitAuth)
	createResp, err := relay.Create(createCtx, cli, plan.delivery(env), bodies, prep, plan.reservationCleanup, plan.clip.Hedged, isTextOnlySendSet(plan.view.Set))
	if errors.Is(err, relay.ErrReservation) {
		return Fact{}, fault.New(api.CodeInvalidState, err.Error())
	}
	if err != nil {
		var rejected *relayclient.Error
		denied := errors.As(err, &rejected) && (rejected.CredentialUnavailable() || rejected.Status == 413 || rejected.Status == 429)
		return Fact{CanUseCompatibility: denied}, err
	}
	if totalChunks == 1 && (createResp.UploadMode == "inline" || createResp.UploadMode == "direct") {
		return plan.stored(h), nil
	}
	upload := relay.NewUpload(cli, plan.delivery(env), createResp.UploadURLs)
	chunks := relay.NewChunks(totalChunks)
	if totalChunks == 1 {
		err = upload.Batch(chunks, nil).Run(ctx, bodies, nil)
		if err == nil {
			return plan.stored(h), nil
		}
		if plan.clip.Hedged {
			return Fact{PossibleCommit: chunks.MayBeStored()}, err
		}
		plan.abort(ctx, cli, env.TransferID, chunks)
		return Fact{}, err
	}
	// A handoff probe carries a real chunk. Cloud-only sends must never
	// install a peer bridge, including for HTTP failure recovery.
	var bridge plugin.PeerRelayHandoffBridge
	var wake <-chan struct{}
	if syncpolicy.OutboundP2P(b.syncSettings()) {
		bridge, _ = b.pb.(plugin.PeerRelayHandoffBridge)
		var unwatch func()
		wake, unwatch = b.s.Relay.WatchPeerUp(plan.key.ID)
		defer unwatch()
	}
	result, err := upload.Send(ctx, chunks, relay.Handoff{
		Peer: plan.key.ID, Bridge: bridge, Wake: wake, LargeFile: plan.view.Set.HasLargeFile(),
		MaxSwitches: HandoffMaxSwitches, MaxOfferRetries: HandoffMaxOfferRetries,
		Source: bodies,
		Report: func(p relay.Progress) {
			if p.Switching {
				h.Report(plan.key, Update{Route: api.RouteHybrid})
				return
			}
			total := plan.view.Set.Total
			sent := min(p.CiphertextBytes*total/max(totalCT, 1), total)
			var stage api.ReceiptStage
			if p.LocalWritten {
				sent, stage = total, api.ReceiptStageLocalWritten
			}
			h.Report(plan.key, Update{Receipt: stage, Progress: &api.TransferProgress{BytesSent: sent, TotalBytes: total, PartCount: len(plan.view.Set.Parts)}})
		},
	})
	route := api.RouteRelay
	if result.Hybrid {
		route = api.RouteHybrid
	}
	if err != nil && errors.Is(context.Cause(ctx), ErrSuperseded) && relaycrypto.CountBits(chunks.Snapshot().Committed, totalChunks) == totalChunks {
		return Fact{Receipt: api.ReceiptStageRelayStored, Route: route}, nil
	}
	if err != nil {
		if !result.AwaitExpiry {
			plan.abort(ctx, cli, env.TransferID, chunks)
		}
		return Fact{}, handoffFailure(err)
	}
	if result.Receipt == rpc.ReceiptRemoteDiscarded {
		deleteRelayTransfer(context.Background(), cli, plan.route, env.TransferID)
	}
	return Fact{Receipt: api.ReceiptStage(cmp.Or(result.Receipt, RelayStored)), Route: route}, nil
}

func (p relayPlan) stored(h DispatchReporter) Fact {
	total := p.view.Set.Total
	h.Report(p.key, Update{Progress: &api.TransferProgress{BytesSent: total, TotalBytes: total, PartCount: len(p.view.Set.Parts)}})
	return Fact{Receipt: api.ReceiptStageRelayStored, Route: api.RouteRelay}
}

func (p relayPlan) abort(ctx context.Context, cli *relayclient.Client, id string, chunks *relay.Chunks) {
	if !errors.Is(context.Cause(ctx), ErrSuperseded) || !chunks.MayBeStored() {
		deleteRelayTransfer(context.Background(), cli, p.route, id)
	}
}

func handoffFailure(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	case errors.Is(err, relay.ErrAckTimeout):
		return fault.New(api.CodeTimeout, relay.ErrAckTimeout.Error())
	case errors.Is(err, relay.ErrRecoveryUnavailable), errors.Is(err, relay.ErrRefused), errors.Is(err, relay.ErrDisconnected), errors.Is(err, relay.ErrEarlyAck), errors.Is(err, relay.ErrAck):
		return fault.New(api.CodeUnavailable, err.Error())
	default:
		return err
	}
}
