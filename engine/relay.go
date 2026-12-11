package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	relayUploadConcurrency    = 3
	relayCleanupTimeout       = 2 * time.Second
	relayChunkWaitPoll        = 400 * time.Millisecond
	relayAssemblyIdle         = 5 * time.Second
	relayReconnectMinBackoff  = 500 * time.Millisecond
	relayReconnectMaxBackoff  = 30 * time.Second
	handoffMinRemainingBytes  = 2 << 20 // 2 MiB (contract §5.1)
	handoffMinRemainingChunks = 2
	maxHandoffSwitches        = 3
	maxHandoffOfferRetries    = 2
	handoffOfferReplaceGrace  = 100 * time.Millisecond
	handoffClipAckTimeout     = 30 * time.Second
	handoffSwitchOverheadCap  = 50 * time.Millisecond
	maxCompletedAssemblies    = 256
)

var handoffProbeTimeout = 3 * time.Second

// relayCoordinator manages E2EE HTTP relay client lifecycle, per-peer delivery
// token registration, SSE mailbox subscription, inbound chunked assembly
// (shared across HTTP and Phase 2 P2P handoff), and outbound zero-wait relay
// uploads with Level 3 P2P handoff settlement and reverse fallback (0036).
type relayCoordinator struct {
	e *Engine

	mu           sync.Mutex
	active       bool
	origin       string
	accessKey    string
	maxBytes     int64
	client       *relayclient.Client
	mailboxID    string
	fleetEnabled bool

	cancel            context.CancelFunc
	runCtx            context.Context
	wg                sync.WaitGroup
	clients           map[string]*relayclient.Client
	mailboxes         map[string]*relayMailbox
	unhealthy         map[string]time.Time
	fleetWake         chan struct{}
	pendingProfiles   map[string]store.RelayRoute
	registered        map[string]bool // origin + ":" + tokenHash
	assemblies        map[string]*relayAssembly
	completed         map[string]relayAssemblyOutcome
	peerUpWake        map[string]map[chan struct{}]struct{}
	scanAfterAssembly bool
	deferred          map[string]time.Time
}

type relayAssembly struct {
	r            *relayCoordinator
	transferID   string
	origin       string
	senderID     string
	backendID    PluginID
	deliveryMode DeliveryMode
	ve           relaycrypto.VerifiedEnvelope
	cc           *relaycrypto.ChunkCipher

	opID   OperationID
	cancel context.CancelFunc
	relayReceiveCommit

	mu             sync.Mutex
	stageFile      *os.File // nil when TotalChunks == 1
	stagePath      string
	memSingle      []byte // used when TotalChunks == 1
	have           []byte // verified & written chunks
	haveCount      int
	plainBytes     int64
	p2pEvidence    relayPathEvidence
	relayEvidence  relayPathEvidence
	available      []byte // chunks known available on HTTP relay
	httpIndex      int
	cancelDownload context.CancelFunc
	downloadGrant  *relayclient.PresignedDownload // single-chunk live authorization, consumed once
	inlineChunk    []byte                         // bounded single-chunk live ciphertext staged for runAssembly, consumed once
	p2pUsed        bool
	p2pRecorded    bool
	relayAnnounced bool
	closed         bool
	chunkWake      chan struct{}
}

const unknownReceiveDuration time.Duration = -1

type relayPathEvidence struct {
	chunks        int
	bytes         int64
	duration      time.Duration
	transportPath string
}

func (p *relayPathEvidence) record(size int, duration time.Duration) {
	p.chunks++
	p.bytes += int64(size)
	if duration < 0 {
		p.duration = unknownReceiveDuration
	} else if p.duration >= 0 {
		p.duration += duration
	}
}

func (p *relayPathEvidence) recordTransportPath(path string) {
	if path == "" {
		return
	}
	if isKnownTransportPath(path) || p.transportPath == "" {
		p.transportPath = path
	}
}

func (p relayPathEvidence) auditPath() *AuditReceivePath {
	if p.chunks == 0 {
		return nil
	}
	path := &AuditReceivePath{Chunks: &p.chunks, Bytes: p.bytes, TransportPath: p.transportPath}
	if p.duration >= 0 {
		ms := p.duration.Milliseconds()
		path.DurationMs = &ms
	}
	return path
}

// auditTransfer is called with the assembly lock held after all chunks arrived.
func (a *relayAssembly) auditTransfer() *AuditReceiveTransfer {
	p2p, relay := a.p2pEvidence.auditPath(), a.relayEvidence.auditPath()
	var route TransportRoute
	switch {
	case p2p != nil && relay != nil:
		route = RouteHybrid
	case p2p != nil:
		route = RouteP2P
	case relay != nil:
		route = RouteRelay
	default:
		return nil
	}
	return &AuditReceiveTransfer{
		Route: string(route), DeliveryMode: string(a.deliveryMode), P2P: p2p, Relay: relay,
	}
}

type relayAssemblyResult uint8

const (
	relayAssemblyRetry relayAssemblyResult = iota
	relayAssemblyRetained
	relayAssemblyCommitted
	relayAssemblyYielded
	relayAssemblyRejected
	relayAssemblyDiscarded
)

type relayAssemblyOutcome struct {
	signature string
	expiresMs int64
	result    relayAssemblyResult
}

type relaySendResult struct {
	state               TargetState
	receiptStage        ReceiptStage
	route               TransportRoute
	possibleCommit      bool
	canUseCompatibility bool
}

func asmKey(senderID, transferID string) string { return senderID + ":" + transferID }

func newRelayCoordinator(e *Engine) *relayCoordinator {
	return &relayCoordinator{
		e:          e,
		registered: map[string]bool{},
		assemblies: map[string]*relayAssembly{},
		completed:  map[string]relayAssemblyOutcome{},
		peerUpWake: map[string]map[chan struct{}]struct{}{},
		fleetWake:  make(chan struct{}, 1),
	}
}

// NotifyRelayAuthChanged wakes the relay SSE/catch-up backoff loop immediately
// after host-managed relay credentials appear or change outside config.toml.
func (e *Engine) NotifyRelayAuthChanged() {
	if e == nil || e.relay == nil {
		return
	}
	r := e.relay
	r.mu.Lock()
	for _, mailbox := range r.mailboxes {
		select {
		case mailbox.authWake <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
	r.wakeFleet()
}

// RefreshRelay requests a mailbox scan and skips any active SSE reconnect
// delay. The request returns before network I/O and leaves open streams in use.
func (e *Engine) RefreshRelay(ctx context.Context) error {
	release, err := e.enter(ctx)
	if err != nil {
		return err
	}
	defer release()

	r := e.relay
	if r == nil {
		return nil
	}
	e.mu.Lock()
	ready := e.life == LifecycleRunning && e.runtime == RuntimeActive && e.netUp &&
		e.settings.Value.Sync.Enabled && e.settings.Value.Sync.Relay.Enabled
	e.mu.Unlock()
	if !ready {
		return nil
	}
	r.mu.Lock()
	if !r.active {
		r.mu.Unlock()
		return nil
	}
	for _, mb := range r.mailboxes {
		mb.wakeScan("manual")
		if mb.reconnectWake != nil {
			close(mb.reconnectWake)
			mb.reconnectWake = nil
		}
	}
	r.mu.Unlock()
	r.wakeFleet()
	return nil
}

func (r *relayCoordinator) effectiveConfig() (enabled bool, urlStr, accessKey string, maxBytes int64, fleet bool) {
	r.e.mu.Lock()
	up := r.e.netUp && r.e.life != LifecycleStopping && r.e.life != LifecycleStopped && r.e.life != LifecycleClosed
	s := r.e.settings.Value
	r.e.mu.Unlock()
	if !up || !s.Sync.Enabled || !s.Sync.Relay.Enabled {
		return false, "", "", 0, false
	}
	u := strings.TrimSpace(s.Sync.Relay.URL)
	fleet = u == "" && r.fleetAuth() != nil
	if u == "" && r.e.opts.relayClient != nil {
		u = r.e.opts.relayClient.Origin()
	}
	if u == "" {
		u = relayclient.DefaultURL
	}
	return true, u, s.Sync.Relay.AccessKey, relayMaxBytes(s.Sync.Relay), fleet
}

func relayMaxBytes(s RelaySyncSettings) int64 {
	if s.MaxBytes == 0 {
		return wire.DefaultRelayMaxBytes
	}
	return min(s.MaxBytes, int64(wire.HardRelayMaxBytes))
}

func (r *relayCoordinator) snapshotClient() (*relayclient.Client, string, int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active || r.client == nil {
		return nil, "", 0, false
	}
	return r.client, r.mailboxID, r.maxBytes, true
}

// reconcile aligns the coordinator with current Engine runtime/settings.
// Stopping waits for SSE and active downloads to finish (revocation/suspension barrier).
func (r *relayCoordinator) reconcile() {
	enabled, rawURL, accessKey, maxBytes, fleet := r.effectiveConfig()
	if !enabled {
		r.stop()
		return
	}
	var cli *relayclient.Client
	if r.e.opts.relayClient != nil && (rawURL == "" || rawURL == r.e.opts.relayClient.Origin()) {
		cli = r.e.opts.relayClient
	} else {
		target := strings.TrimSpace(rawURL)
		if target == "" {
			target = relayclient.DefaultURL
		}
		normOrigin, oerr := relaycrypto.NormalizeRelayOrigin(target)
		if oerr != nil {
			r.stop()
			return
		}
		var err error
		cli, err = r.makeClient(normOrigin, accessKey)
		if err != nil {
			r.stop()
			return
		}
	}
	origin := cli.Origin()
	mailboxID, err := relaycrypto.DeriveMailboxID(origin, r.e.ident.Public())
	if err != nil {
		r.stop()
		return
	}

	r.mu.Lock()
	same := r.active && r.origin == origin && r.accessKey == accessKey && r.client != nil && r.fleetEnabled == fleet
	if same {
		changedMax := r.maxBytes != maxBytes
		r.maxBytes = maxBytes
		if changedMax {
			clear(r.registered)
		}
		r.mu.Unlock()
		if changedMax {
			r.pushProfiles()
		}
		return
	}
	oldCancel := r.cancel
	r.active = false
	r.cancel = nil
	var asmCancels []context.CancelFunc
	for _, asm := range r.assemblies {
		asmCancels = append(asmCancels, asm.cancel)
	}
	r.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	for _, cancel := range asmCancels {
		cancel()
	}
	r.wg.Wait()

	r.e.mu.Lock()
	baseCtx := r.e.runCtx
	r.e.mu.Unlock()
	if baseCtx == nil {
		return
	}
	ctx, cancel := context.WithCancel(baseCtx)
	r.mu.Lock()
	r.active = true
	r.origin = origin
	r.accessKey = accessKey
	r.maxBytes = maxBytes
	r.client = cli
	r.mailboxID = mailboxID
	r.cancel = cancel
	r.runCtx = ctx
	r.clients = map[string]*relayclient.Client{origin: cli}
	r.mailboxes = make(map[string]*relayMailbox)
	r.unhealthy = make(map[string]time.Time)
	r.pendingProfiles = make(map[string]store.RelayRoute)
	r.fleetEnabled = fleet
	r.registered = map[string]bool{}
	r.deferred = map[string]time.Time{}
	r.scanAfterAssembly = false
	r.startMailboxLocked(cli, mailboxID)
	if fleet {
		r.wg.Go(func() { r.runRelayFleet(ctx) })
	}
	r.mu.Unlock()
	r.pushProfiles()
}

// stop cancels the SSE subscription and all active inbound relay assemblies and waits.
func (r *relayCoordinator) stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.active = false
	r.cancel = nil
	r.client = nil
	r.origin = ""
	r.mailboxID = ""
	r.clients = nil
	r.mailboxes = nil
	r.pendingProfiles = nil
	var asmCancels []context.CancelFunc
	for _, a := range r.assemblies {
		if a.cancel != nil {
			asmCancels = append(asmCancels, a.cancel)
		}
	}
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, c := range asmCancels {
		c()
	}
	r.wg.Wait()
}

func (r *relayCoordinator) pushProfiles() {
	r.e.mu.Lock()
	procs := append([]*peerProcBackend(nil), r.e.peerProcs...)
	r.e.mu.Unlock()
	for _, pp := range procs {
		if bridge, ok := pp.pb.(plugin.PeerRelayBridge); ok {
			bridge.PushRelayProfiles()
		}
	}
}

// provideRelayProfile builds/loads a per-peer delivery token for peerID and
// ensures its hash is registered on the relay server before advertising it.
func (r *relayCoordinator) provideRelayProfile(peerID string) (plugin.RelayProfile, bool) {
	return r.provideFleetRelayProfile(peerID, false)
}

func (r *relayCoordinator) registerRelayProfile(ctx context.Context, peerID string, cli *relayclient.Client, mailboxID string, maxBytes int64) (plugin.RelayProfile, bool) {
	d, err := r.e.st.Device(peerID)
	if err != nil || d.Trust != store.TrustTrusted {
		return plugin.RelayProfile{}, false
	}
	origin := cli.Origin()
	tok, err := r.e.st.RelayToken(peerID, origin)
	if errors.Is(err, store.ErrRelayTokenNotFound) {
		rawTok, gerr := relaycrypto.NewDeliveryToken()
		if gerr != nil {
			return plugin.RelayProfile{}, false
		}
		tok = store.RelayToken{
			DeviceID:      peerID,
			RelayOrigin:   origin,
			DeliveryToken: rawTok,
			TokenHash:     relaycrypto.TokenHash(rawTok),
			Epoch:         1,
			CreatedMs:     time.Now().UnixMilli(),
		}
		if uerr := r.e.st.UpsertRelayToken(tok); uerr != nil {
			return plugin.RelayProfile{}, false
		}
		tok, err = r.e.st.RelayToken(peerID, origin)
	}
	if err != nil || tok.DeliveryToken == "" {
		return plugin.RelayProfile{}, false
	}

	regKey := origin + ":" + tok.TokenHash
	r.mu.Lock()
	already := r.registered[regKey]
	r.mu.Unlock()
	if !already {
		if err := cli.RegisterSender(ctx, r.e.ident, mailboxID, tok.TokenHash, maxBytes); err != nil {
			r.e.logf(slog.LevelWarn, "relay sender registration failed")
			return plugin.RelayProfile{}, false
		}
		r.mu.Lock()
		if r.clients[origin] == cli {
			r.registered[regKey] = true
		}
		r.mu.Unlock()
	}

	return plugin.RelayProfile{
		RelayOrigin:   origin,
		MailboxID:     mailboxID,
		DeliveryToken: tok.DeliveryToken,
		MaxBytes:      maxBytes,
		Epoch:         tok.Epoch,
	}, true
}

// onPeerRelayProfile stores a validated relay route received from a trusted peer.
func (r *relayCoordinator) onPeerRelayProfile(peerID string, prof plugin.RelayProfile) {
	r.onFleetRelayProfile(peerID, prof, false)
}

func (r *relayCoordinator) storeRelayProfile(peerID string, peerKey []byte, prof plugin.RelayProfile, multiOrigin bool) {
	cli, _, _, ok := r.snapshotClient()
	if !ok {
		return
	}
	_, trusted, official := r.directory(context.Background(), false)
	normOrigin, err := relaycrypto.NormalizeRelayOrigin(prof.RelayOrigin)
	if err != nil || (official && normOrigin != prof.RelayOrigin) {
		return
	}
	mailboxID, err := relaycrypto.DeriveMailboxID(normOrigin, peerKey)
	if err != nil || mailboxID != prof.MailboxID {
		return
	}
	route := store.RelayRoute{
		DeviceID:         peerID,
		RelayOrigin:      normOrigin,
		MailboxID:        prof.MailboxID,
		DeliveryToken:    prof.DeliveryToken,
		MaxBytes:         prof.MaxBytes,
		Epoch:            prof.Epoch,
		UpdatedMs:        time.Now().UnixMilli(),
		MultiOrigin:      multiOrigin,
		OriginalImages:   prof.OriginalImages,
		OriginalImagesV2: prof.OriginalImagesV2,
	}
	if official && trusted == nil && relayRouteCanRefresh(cli, route, trusted, true) {
		r.mu.Lock()
		if r.active && r.client == cli {
			r.pendingProfiles[peerID] = route
		}
		r.mu.Unlock()
		r.wakeFleet()
		return
	}
	if !relayRouteAllowed(cli, route, trusted, official) {
		r.e.logf(slog.LevelWarn, "relay peer profile origin mismatch")
		return
	}
	r.savePeerRelayRoute(route)
}

// routeReady reports whether peerID has a valid stored relay route compatible
// with the current active relay origin.
func (r *relayCoordinator) routeReady(peerID string) bool {
	cli, _, _, ok := r.snapshotClient()
	if !ok {
		return false
	}
	route, err := r.e.st.RelayRoute(peerID)
	if err != nil {
		return false
	}
	_, trusted, official := r.directory(context.Background(), false)
	return relayRouteAllowed(cli, route, trusted, official)
}

// revokePeer cancels active inbound downloads from peerID, removes stored route
// and token, and best-effort revokes the sender token hash on the relay server.
func (r *relayCoordinator) revokePeer(deviceID string, dropToken bool) {
	r.mu.Lock()
	var cancels []context.CancelFunc
	for _, a := range r.assemblies {
		if a.senderID == deviceID && a.cancel != nil {
			cancels = append(cancels, a.cancel)
		}
	}
	r.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	if !dropToken {
		return
	}
	_ = r.e.st.DeleteRelayRoute(deviceID)
	tokens, err := r.e.st.DeleteRelayTokens(deviceID)
	if err != nil {
		return
	}
	revCtx, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
	defer cancel()
	for _, tok := range tokens {
		r.mu.Lock()
		mb := r.mailboxes[tok.RelayOrigin]
		delete(r.registered, tok.RelayOrigin+":"+tok.TokenHash)
		r.mu.Unlock()
		if mb != nil {
			_ = mb.client.RevokeSender(revCtx, r.e.ident, mb.id, tok.TokenHash)
		}
	}
}

// ---- inbound mailbox loop & chunked assembly ----

func (r *relayCoordinator) runLoop(mb *relayMailbox) {
	ctx, cli, mailboxID, origin := mb.ctx, mb.client, mb.id, mb.client.Origin()
	r.ensureRegisteredTokens(ctx, cli, mailboxID, origin)
	startupErr := r.pollPending(ctx, cli, mailboxID, origin, "startup")
	scanCtx, stopScan := context.WithCancel(ctx)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		r.runMailboxScan(scanCtx, mb, startupErr)
	}()
	defer func() {
		stopScan()
		<-scanDone
	}()

	var lastEventID string
	backoff := relayReconnectMinBackoff
	failures := 0
	for ctx.Err() == nil {
		connectedAt := time.Now()
		// SubscribeEvents logs the outcome before the reconnect loop continues.
		_ = cli.SubscribeEventsWithReady(ctx, r.e.ident, mailboxID, lastEventID, func() {
			mb.wakeScan("reconnect")
		}, func(ev relayclient.SSEEvent) error {
			if ev.ID != "" {
				lastEventID = ev.ID
			}
			r.handleSSEEvent(ctx, cli, mailboxID, origin, ev)
			return nil
		})
		if ctx.Err() != nil {
			return
		}
		reconnect := make(chan struct{})
		r.mu.Lock()
		mb.reconnectWake = reconnect
		if time.Since(connectedAt) > 10*time.Second {
			failures = 0
			backoff = relayReconnectMinBackoff
		} else {
			failures++
		}
		if failures >= relayFleetFailures && !time.Now().Before(r.unhealthy[origin]) && r.mailboxes[origin] == mb {
			r.unhealthy[origin] = time.Now().Add(relayFleetHealthRetry)
			r.wakeFleet()
		}
		r.mu.Unlock()
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
		case <-mb.authWake:
			backoff = relayReconnectMinBackoff
		case <-reconnect:
			backoff = relayReconnectMinBackoff
		case <-t.C:
			backoff = min(backoff*2, relayReconnectMaxBackoff)
		}
		t.Stop()
		r.mu.Lock()
		mb.reconnectWake = nil
		r.mu.Unlock()
		if ctx.Err() == nil {
			mb.wakeScan("reconnect")
		}
	}
}

func (r *relayCoordinator) wakeMailbox(trigger string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, mb := range r.mailboxes {
		mb.wakeScan(trigger)
	}
}

func (m *relayMailbox) wakeScan(trigger string) {
	select {
	case m.wake <- trigger:
	default:
	}
}

// The mailbox scan retries independently of the event stream. A healthy
// stream cannot replay an offline transfer when the initial scan failed.
func (r *relayCoordinator) runMailboxScan(ctx context.Context, mb *relayMailbox, scanErr error) {
	backoff := relayReconnectMinBackoff
	for ctx.Err() == nil {
		var retry <-chan time.Time
		var timer *time.Timer
		if scanErr != nil {
			timer = time.NewTimer(backoff)
			retry = timer.C
			backoff = min(backoff*2, relayReconnectMaxBackoff)
		} else {
			backoff = relayReconnectMinBackoff
		}
		trigger := "reconnect"
		select {
		case <-ctx.Done():
		case trigger = <-mb.wake:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() == nil {
			scanErr = r.pollPending(ctx, mb.client, mb.id, mb.client.Origin(), trigger)
		}
	}
}

func (r *relayCoordinator) ensureRegisteredTokens(ctx context.Context, cli *relayclient.Client, mailboxID, origin string) {
	toks, err := r.e.st.RelayTokens()
	if err != nil {
		return
	}
	_, _, maxBytes, _ := r.snapshotClient()
	for _, tok := range toks {
		if ctx.Err() != nil {
			return
		}
		if tok.RelayOrigin != origin {
			continue
		}
		d, derr := r.e.st.Device(tok.DeviceID)
		if derr != nil || d.Trust != store.TrustTrusted {
			continue
		}
		regCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		rerr := cli.RegisterSender(regCtx, r.e.ident, mailboxID, tok.TokenHash, maxBytes)
		cancel()
		if rerr == nil {
			r.mu.Lock()
			if r.clients[origin] == cli {
				r.registered[origin+":"+tok.TokenHash] = true
			}
			r.mu.Unlock()
		}
	}
}

func (r *relayCoordinator) pollPending(ctx context.Context, cli *relayclient.Client, mailboxID, origin, trigger string) error {
	triggerAttr := slog.String("relay_trigger", trigger)
	relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "started", nil, triggerAttr)
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	summaries, err := cli.ListTransfers(listCtx, r.e.ident, mailboxID)
	cancel()
	if err != nil {
		relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "", err, triggerAttr)
		return err
	}
	relayclient.LogReceiveStep(ctx, r.e.log, "mailbox_poll", "succeeded", nil,
		triggerAttr, slog.String("transfer_count", strconv.Itoa(len(summaries))))
	for _, sum := range summaries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		bm, berr := relaycrypto.DecodeBitmap(sum.AvailableBitmap, sum.Envelope.TotalChunks)
		if berr != nil {
			continue
		}
		key := asmKey(sum.Envelope.SenderID, sum.Envelope.TransferID)
		r.mu.Lock()
		active := r.assemblies[key]
		outcome := r.completed[key]
		if active != nil {
			if active.ve.Envelope.Sig == sum.Envelope.Sig {
				active.mu.Lock()
				active.mergeRelayAvailability(bm)
				active.mu.Unlock()
				active.wake()
			}
			r.mu.Unlock()
			continue
		}
		r.mu.Unlock()
		// Wait for live events or a handoff to advance incomplete uploads
		// without giving them priority over a ready mailbox entry.
		if relaycrypto.CountBits(bm, sum.Envelope.TotalChunks) != sum.Envelope.TotalChunks {
			now := time.Now()
			if outcome.expiresMs <= now.UnixMilli() {
				outcome, _ = r.loadAssemblyOutcome(sum.Envelope, now)
			}
			if outcome.signature != sum.Envelope.Sig || outcome.expiresMs <= now.UnixMilli() {
				continue
			}
		}
		r.admitAssembly(ctx, cli, mailboxID, origin, sum.Envelope, bm, nil, DeliveryCatchup)
	}
	return nil
}

func (r *relayCoordinator) handleSSEEvent(ctx context.Context, cli *relayclient.Client, mailboxID, origin string, ev relayclient.SSEEvent) {
	switch ev.Event {
	case "transfer_single_ready", "transfer_announced":
		if ev.Envelope == nil {
			relayclient.LogReceiveStep(ctx, r.e.log, ev.Event, "ignored", nil, slog.String("relay_code", "invalid_response"))
			return
		}
		relayclient.LogReceiveStep(ctx, r.e.log, ev.Event, "succeeded", nil)
		bm, err := relaycrypto.DecodeBitmap(ev.AvailableBitmap, ev.Envelope.TotalChunks)
		if err != nil {
			bm, _ = relaycrypto.NewBitmap(ev.Envelope.TotalChunks)
		}
		r.admitAssembly(ctx, cli, mailboxID, origin, *ev.Envelope, bm, ev.InlineChunk, DeliveryLive)
	case "chunk_ready":
		if ev.TransferID == "" {
			relayclient.LogReceiveStep(ctx, r.e.log, "chunk_ready", "ignored", nil, slog.String("relay_code", "invalid_response"))
			return
		}
		r.mu.Lock()
		var asm *relayAssembly
		for _, a := range r.assemblies {
			if a.transferID == ev.TransferID && a.origin == origin {
				asm = a
				break
			}
		}
		if asm == nil {
			r.mu.Unlock()
			// Announced before we connected; poll to pick up envelope.
			relayclient.LogReceiveStep(ctx, r.e.log, "chunk_ready", "catch_up", nil)
			r.wakeMailbox("reconnect")
			return
		}
		asm.mu.Lock()
		r.mu.Unlock()
		if ev.ChunkIndex == nil {
			relayclient.LogReceiveStep(ctx, r.e.log, "chunk_ready", "ignored", nil, slog.String("relay_code", "invalid_response"))
		} else if *ev.ChunkIndex == 0 {
			relayclient.LogReceiveStep(ctx, r.e.log, "chunk_ready", "succeeded", nil)
		}
		if ev.ChunkIndex != nil && *ev.ChunkIndex >= 0 && *ev.ChunkIndex < asm.ve.Envelope.TotalChunks {
			index := *ev.ChunkIndex
			asm.relayAnnounced = true
			relaycrypto.SetBit(asm.available, index)
			env := asm.ve.Envelope
			if grant := ev.DownloadGrant; grant != nil && env.TotalChunks == 1 && index == 0 &&
				grant.Size == env.TotalCiphertextBytes && !asm.closed && !asm.discarded.Load() &&
				!relaycrypto.HasBit(asm.have, index) && asm.httpIndex != index {
				asm.downloadGrant = grant
			}
		}
		asm.mu.Unlock()
		asm.wake()
	}
}

func (a *relayAssembly) wake() {
	select {
	case a.chunkWake <- struct{}{}:
	default:
	}
}

// mergeRelayAvailability is called with a.mu held.
func (a *relayAssembly) mergeRelayAvailability(bitmap []byte) {
	a.relayAnnounced = true
	for i := range min(len(a.available), len(bitmap)) {
		a.available[i] |= bitmap[i]
	}
}

func (r *relayCoordinator) handoffBridge(backendID PluginID) plugin.PeerRelayHandoffBridge {
	r.e.mu.Lock()
	procs := append([]*peerProcBackend(nil), r.e.peerProcs...)
	r.e.mu.Unlock()
	for _, pp := range procs {
		if backendID != "" && pp.id != backendID {
			continue
		}
		if hb, ok := pp.pb.(plugin.PeerRelayHandoffBridge); ok {
			return hb
		}
	}
	return nil
}

func (r *relayCoordinator) sendClipAck(backendID PluginID, peerID, transferID, status string) {
	if hb := r.handoffBridge(backendID); hb != nil {
		hb.SendRelayClipAck(peerID, transferID, status)
	}
}

func (r *relayCoordinator) watchPeerUp(peerID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	set := r.peerUpWake[peerID]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		r.peerUpWake[peerID] = set
	}
	set[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		if s := r.peerUpWake[peerID]; s != nil {
			delete(s, ch)
			if len(s) == 0 {
				delete(r.peerUpWake, peerID)
			}
		}
		r.mu.Unlock()
	}
}

func (r *relayCoordinator) onPeerConnected(peerID string, handoffCap, _ bool) {
	if !handoffCap || peerID == "" {
		return
	}
	r.mu.Lock()
	for ch := range r.peerUpWake[peerID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
}

func (r *relayCoordinator) assemblyOutcome(senderID, transferID string) relayAssemblyResult {
	key := asmKey(senderID, transferID)
	r.mu.Lock()
	outcome := r.completed[key]
	r.mu.Unlock()
	if outcome.expiresMs <= time.Now().UnixMilli() {
		return relayAssemblyRetry
	}
	return outcome.result
}

func (r *relayCoordinator) recordAssemblyOutcome(env relaycrypto.Envelope, result relayAssemblyResult) {
	key := asmKey(env.SenderID, env.TransferID)
	r.mu.Lock()
	r.completed[key] = relayAssemblyOutcome{signature: env.Sig, expiresMs: env.ExpiresMs, result: result}
	if len(r.completed) > maxCompletedAssemblies {
		var oldestKey string
		var oldestExpiry int64
		for k, outcome := range r.completed {
			if oldestKey == "" || outcome.expiresMs < oldestExpiry {
				oldestKey, oldestExpiry = k, outcome.expiresMs
			}
		}
		if oldestKey != "" {
			delete(r.completed, oldestKey)
		}
	}
	r.mu.Unlock()
}

// loadAssemblyOutcome is also used as a mailbox scan hint. The caller must
// verify the envelope and current authorization before using it as a result.
func (r *relayCoordinator) loadAssemblyOutcome(env relaycrypto.Envelope, now time.Time) (relayAssemblyOutcome, error) {
	receipt, err := r.e.st.LookupRelayReceipt(env.SenderID, env.TransferID, env.Sig, now.UnixMilli(), r.e.res.SyncDedupTTL.Milliseconds())
	outcome := relayAssemblyOutcome{signature: env.Sig, expiresMs: env.ExpiresMs}
	switch receipt {
	case store.RelayReceiptHistory:
		outcome.result = relayAssemblyCommitted
	case store.RelayReceiptTemporary:
		outcome.result = relayAssemblyRetained
	case store.RelayReceiptDiscarded:
		outcome.result = relayAssemblyDiscarded
	case store.RelayReceiptConflict:
		outcome.signature = ""
	default:
		return relayAssemblyOutcome{}, err
	}
	return outcome, err
}

// onHandoffOffer handles a Level 3 relay_handoff_offer received over an
// authenticated P2P session (contract §5.2).
func (r *relayCoordinator) onHandoffOffer(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck {
	reject := func(reason string) plugin.RelayHandoffAck {
		return plugin.RelayHandoffAck{TransferID: offer.TransferID, Accept: false, Reason: reason}
	}
	var env relaycrypto.Envelope
	if err := json.Unmarshal(offer.EnvelopeJSON, &env); err != nil {
		return reject("invalid_argument")
	}
	if env.TransferID != offer.TransferID || env.SenderID != peerID {
		return reject("invalid_argument")
	}
	mailbox := r.mailboxForEnvelope(env)
	if mailbox == nil {
		return reject("unavailable")
	}
	relayUploadedBM, err := relaycrypto.DecodeBitmap(offer.RelayUploadedBitmap, env.TotalChunks)
	if err != nil {
		relayUploadedBM, _ = relaycrypto.NewBitmap(env.TotalChunks)
	}
	asm, alreadyDone, rejReason := r.admitOrGetAssembly(mailbox.ctx, mailbox.client, mailbox.id, mailbox.client.Origin(), env, relayUploadedBM, true, nil, DeliveryLive)
	if alreadyDone {
		allOnes, _ := relaycrypto.NewBitmap(env.TotalChunks)
		allZeros, _ := relaycrypto.NewBitmap(env.TotalChunks)
		for i := 0; i < env.TotalChunks; i++ {
			relaycrypto.SetBit(allOnes, i)
		}
		if bid, allowed := r.e.authorizedPeerBackend(peerID); allowed {
			r.sendClipAck(bid, peerID, env.TransferID, wire.ClipAckReceived)
		}
		return plugin.RelayHandoffAck{
			TransferID:    env.TransferID,
			Accept:        true,
			HaveBitmap:    relaycrypto.EncodeBitmap(allOnes),
			WantP2PBitmap: relaycrypto.EncodeBitmap(allZeros),
		}
	}
	if asm == nil {
		if rejReason == "" {
			rejReason = "policy"
		}
		return reject(rejReason)
	}

	asm.mu.Lock()
	if asm.discarded.Load() {
		asm.mu.Unlock()
		return reject("discarded")
	}
	asm.p2pUsed = true
	haveCopy := append([]byte(nil), asm.have...)
	wantBM, _ := relaycrypto.NewBitmap(env.TotalChunks)
	for i := 0; i < env.TotalChunks; i++ {
		if relaycrypto.HasBit(asm.have, i) {
			continue
		}
		// Any chunk not yet on relay MUST be requested via P2P. Chunks already
		// uploaded to relay stay eligible for concurrent HTTP download so a
		// failed or abandoned P2P probe never stalls HTTP assembly (0040).
		if !relaycrypto.HasBit(relayUploadedBM, i) {
			relaycrypto.SetBit(wantBM, i)
		}
	}
	asm.mu.Unlock()
	asm.wake()

	return plugin.RelayHandoffAck{
		TransferID:    env.TransferID,
		Accept:        true,
		HaveBitmap:    relaycrypto.EncodeBitmap(haveCopy),
		WantP2PBitmap: relaycrypto.EncodeBitmap(wantBM),
	}
}

// onHandoffChunk ingests one encrypted chunk pushed over P2P into the shared
// TransferAssembly (idempotent with HTTP downloads) and returns the verified
// single-chunk acknowledgment for CapRelayChunkAck peers (0040).
func (r *relayCoordinator) onHandoffChunk(peerID, transferID string, index int, ciphertext []byte, readDuration time.Duration) plugin.RelayChunkAck {
	r.mu.Lock()
	asm := r.assemblies[asmKey(peerID, transferID)]
	r.mu.Unlock()
	if asm == nil {
		status := wire.RelayChunkAckRejected
		switch r.assemblyOutcome(peerID, transferID) {
		case relayAssemblyCommitted, relayAssemblyRetained:
			status = wire.RelayChunkAckCompleted
		case relayAssemblyDiscarded:
			status = wire.RelayChunkAckDiscarded
		}
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     status,
		}
	}
	if asm.discarded.Load() {
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     wire.RelayChunkAckDiscarded,
		}
	}
	accepted, allDone, haveBM, err := asm.writeChunkWithBitmap(index, ciphertext, true, readDuration)
	if errors.Is(err, errReceiveDiscarded) {
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     wire.RelayChunkAckDiscarded,
		}
	}
	if err != nil {
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     wire.RelayChunkAckRejected,
		}
	}
	encodedHave := relaycrypto.EncodeBitmap(haveBM)
	if accepted {
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     wire.RelayChunkAckRecorded,
			HaveBitmap: encodedHave,
		}
	}
	if allDone {
		return plugin.RelayChunkAck{
			TransferID: transferID,
			Index:      index,
			Status:     wire.RelayChunkAckCompleted,
			HaveBitmap: encodedHave,
		}
	}
	return plugin.RelayChunkAck{
		TransferID: transferID,
		Index:      index,
		Status:     wire.RelayChunkAckDuplicate,
		HaveBitmap: encodedHave,
	}
}

func (a *relayAssembly) writeRelayChunk(idx int, ct []byte, readDuration time.Duration) error {
	_, _, _, err := a.writeChunkWithBitmap(idx, ct, false, readDuration)
	return err
}

func (a *relayAssembly) writeChunkWithBitmap(idx int, ct []byte, viaP2P bool, readDuration time.Duration) (accepted, allDone bool, haveCopy []byte, err error) {
	if a.discarded.Load() {
		return false, false, nil, errReceiveDiscarded
	}
	env := a.ve.Envelope
	if idx < 0 || idx >= env.TotalChunks {
		return false, false, nil, newErr(CodeInvalidArgument, "chunk index out of range")
	}
	a.mu.Lock()
	if a.closed || relaycrypto.HasBit(a.have, idx) {
		done := a.haveCount == env.TotalChunks
		haveCopy = append([]byte(nil), a.have...)
		a.mu.Unlock()
		return false, done, haveCopy, nil
	}
	a.mu.Unlock()

	pt, oerr := a.cc.OpenChunk(idx, ct, a.ve.ChunkHashes[idx])
	if oerr != nil {
		return false, false, nil, oerr
	}
	stride := int64(env.ChunkSize + relaycrypto.GCMTagSize)
	want := min(stride, env.TotalCiphertextBytes-int64(idx)*stride) - relaycrypto.GCMTagSize
	if int64(len(pt)) != want {
		return false, false, nil, newErr(CodeInvalidArgument, "chunk size differs from the signed envelope")
	}

	a.mu.Lock()
	if a.closed || a.discarded.Load() || relaycrypto.HasBit(a.have, idx) {
		done := a.haveCount == env.TotalChunks
		haveCopy = append([]byte(nil), a.have...)
		a.mu.Unlock()
		if a.discarded.Load() {
			return false, false, nil, errReceiveDiscarded
		}
		return false, done, haveCopy, nil
	}
	if a.stageFile != nil {
		off := int64(idx) * int64(env.ChunkSize)
		if _, werr := a.stageFile.WriteAt(pt, off); werr != nil {
			a.mu.Unlock()
			return false, false, nil, werr
		}
	} else {
		a.memSingle = append([]byte(nil), pt...)
	}
	relaycrypto.SetBit(a.have, idx)
	if a.auditGen != 0 {
		evidence := &a.relayEvidence
		if viaP2P {
			evidence = &a.p2pEvidence
			evidence.recordTransportPath(a.r.e.peerTransportPath("", a.senderID))
		}
		evidence.record(len(ct), readDuration)
	}
	if viaP2P {
		a.p2pRecorded = true
		if a.httpIndex == idx {
			a.cancelDownload()
		}
	}
	a.haveCount++
	a.plainBytes += int64(len(pt))
	opID := a.opID
	plainBytes := a.plainBytes
	done := a.haveCount == env.TotalChunks
	haveCopy = append([]byte(nil), a.have...)
	a.mu.Unlock()

	a.r.e.updateReceiveProgress(opID, plainBytes, idx)
	a.wake()
	return true, done, haveCopy, nil
}

func (r *relayCoordinator) admitAssembly(parentCtx context.Context, cli *relayclient.Client, mailboxID, origin string, env relaycrypto.Envelope, initialBM, inlineCT []byte, deliveryMode DeliveryMode) {
	_, _, reason := r.admitOrGetAssembly(parentCtx, cli, mailboxID, origin, env, initialBM, false, inlineCT, deliveryMode)
	switch reason {
	case "duplicate":
		relayclient.LogReceiveStep(parentCtx, r.e.log, "assembly_admit", "duplicate", nil)
	case "":
		relayclient.LogReceiveStep(parentCtx, r.e.log, "assembly_admit", "accepted", nil)
	default:
		relayclient.LogReceiveStep(parentCtx, r.e.log, "assembly_admit", "rejected", nil, slog.String("relay_code", reason))
	}
}

func (r *relayCoordinator) admitOrGetAssembly(
	parentCtx context.Context,
	cli *relayclient.Client,
	mailboxID, origin string,
	env relaycrypto.Envelope,
	initialBM []byte,
	fromP2P bool,
	inlineCT []byte,
	deliveryMode DeliveryMode,
) (asm *relayAssembly, alreadyDone bool, rejectReason string) {
	// Step 1: Validate sender trust and authorization before any decryption or disk I/O.
	d, err := r.e.st.Device(env.SenderID)
	if err != nil || d.Trust != store.TrustTrusted {
		return nil, false, "permission_denied"
	}
	backendID, allowed := r.e.authorizedPeerBackend(env.SenderID)
	if !allowed {
		return nil, false, "policy"
	}
	ve, err := relaycrypto.VerifyEnvelope(origin, env, r.e.ident.DeviceID(), d.PublicKey, time.Now())
	if err != nil {
		return nil, false, "invalid_argument"
	}
	stride := int64(env.ChunkSize + relaycrypto.GCMTagSize)
	lastCiphertextBytes := env.TotalCiphertextBytes - int64(env.TotalChunks-1)*stride
	if lastCiphertextBytes <= relaycrypto.GCMTagSize || lastCiphertextBytes > stride {
		return nil, false, "invalid_argument"
	}
	relayAnnounced := !fromP2P || relaycrypto.CountBits(initialBM, env.TotalChunks) != 0
	r.e.mu.Lock()
	settings := r.e.settings.Value.Sync
	r.e.mu.Unlock()
	if !settings.Enabled || !settings.Relay.Enabled {
		return nil, false, "policy"
	}
	// Ciphertext includes GCM tag per chunk; reject oversized envelopes up front.
	if env.TotalCiphertextBytes > relayMaxBytes(settings.Relay) {
		if !fromP2P {
			r.bestEffortDeleteOwner(cli, mailboxID, env.TransferID)
		}
		return nil, false, "limit_exceeded"
	}
	cek, err := relaycrypto.OpenCEK(r.e.ident, origin, ve)
	if err != nil {
		return nil, false, "invalid_argument"
	}
	cc, err := relaycrypto.NewChunkCipher(cek, env.TransferID, env.SenderID, env.RecipientID, env.TotalChunks)
	if err != nil {
		return nil, false, "invalid_argument"
	}

	key := asmKey(env.SenderID, env.TransferID)
	r.mu.Lock()
	mb := r.mailboxes[origin]
	if !r.active || mb == nil || mb.client != cli || parentCtx.Err() != nil {
		r.mu.Unlock()
		return nil, false, "unavailable"
	}
	existing := r.assemblies[key]
	now := time.Now()
	outcome := r.completed[key]
	if existing == nil && outcome.expiresMs <= now.UnixMilli() {
		// Never expose a persisted result while an assembly can still roll
		// back its history transaction.
		outcome, err = r.loadAssemblyOutcome(env, now)
		if err != nil {
			r.mu.Unlock()
			return nil, false, "unavailable"
		}
	}
	if outcome.expiresMs > now.UnixMilli() {
		if outcome.signature != env.Sig {
			r.mu.Unlock()
			return nil, false, "invalid_argument"
		}
		if fromP2P {
			r.mu.Unlock()
			if outcome.result == relayAssemblyDiscarded {
				return nil, false, "discarded"
			}
			return nil, true, ""
		}
		if existing == nil {
			clean := !now.Before(r.deferred[key])
			if clean {
				r.deferRelayAssembly(key, now.Add(relayCleanupTimeout+relayReconnectMinBackoff))
			}
			r.mu.Unlock()
			if clean {
				r.cleanRelayAssembly(cli, mailboxID, env.TransferID, outcome.result)
			}
			return nil, false, "duplicate"
		}
	}
	if existing != nil {
		if existing.ve.Envelope.Sig != env.Sig {
			r.mu.Unlock()
			return nil, false, "invalid_argument"
		}
		existing.mu.Lock()
		if relayAnnounced {
			existing.mergeRelayAvailability(initialBM)
		}
		if fromP2P {
			existing.p2pUsed = true
		}
		if len(inlineCT) > 0 && len(inlineCT) <= relaycrypto.MaxInlineMaxBytes && env.TotalChunks == 1 &&
			!existing.closed && !existing.discarded.Load() &&
			!relaycrypto.HasBit(existing.have, 0) && existing.inlineChunk == nil {
			existing.inlineChunk = append([]byte(nil), inlineCT...)
		}
		existing.mu.Unlock()
		r.mu.Unlock()
		existing.wake()
		return existing, false, ""
	}
	if !fromP2P && now.Before(r.deferred[key]) {
		r.mu.Unlock()
		return nil, false, "duplicate"
	}
	if len(r.assemblies) != 0 {
		if relayAnnounced {
			r.scanAfterAssembly = true
			for _, assembly := range r.assemblies {
				assembly.wake()
			}
		}
		r.mu.Unlock()
		return nil, false, "resource_exhausted"
	}

	var stageFile *os.File
	var stagePath string
	if env.TotalChunks > 1 {
		if err := os.MkdirAll(r.e.recvDir(), 0o700); err != nil {
			r.mu.Unlock()
			return nil, false, "unavailable"
		}
		f, ferr := os.CreateTemp(r.e.recvDir(), "relay-*")
		if ferr != nil {
			r.mu.Unlock()
			return nil, false, "unavailable"
		}
		stageFile = f
		stagePath = f.Name()
	}

	haveBM, _ := relaycrypto.NewBitmap(env.TotalChunks)
	availBM := append([]byte(nil), initialBM...)
	if len(availBM) < len(haveBM) {
		availBM, _ = relaycrypto.NewBitmap(env.TotalChunks)
	}

	asmCtx, asmCancel := context.WithCancel(parentCtx)
	if exp := time.UnixMilli(env.ExpiresMs); !exp.IsZero() {
		var dlCancel context.CancelFunc
		asmCtx, dlCancel = context.WithDeadline(asmCtx, exp)
		origCancel := asmCancel
		asmCancel = func() {
			dlCancel()
			origCancel()
		}
	}

	var stagedInline []byte
	if len(inlineCT) > 0 && len(inlineCT) <= relaycrypto.MaxInlineMaxBytes && env.TotalChunks == 1 {
		stagedInline = append([]byte(nil), inlineCT...)
	}

	asm = &relayAssembly{
		origin:         origin,
		r:              r,
		transferID:     env.TransferID,
		senderID:       env.SenderID,
		backendID:      backendID,
		deliveryMode:   deliveryMode,
		ve:             ve,
		cc:             cc,
		cancel:         asmCancel,
		stageFile:      stageFile,
		stagePath:      stagePath,
		have:           haveBM,
		available:      availBM,
		httpIndex:      -1,
		inlineChunk:    stagedInline,
		p2pUsed:        fromP2P,
		relayAnnounced: relayAnnounced,
		chunkWake:      make(chan struct{}, 1),
	}
	asm.relayReceiveCommit = relayReceiveCommit{signature: env.Sig, auditGen: r.e.auditGeneration()}
	r.assemblies[key] = asm
	r.wg.Add(1)
	r.mu.Unlock()

	estPlain := max(env.TotalCiphertextBytes-int64(env.TotalChunks)*relaycrypto.GCMTagSize, 0)
	opID := r.e.startReceiveOp(ReceiveOperation{
		BackendID:   backendID,
		PeerID:      DeviceID(env.SenderID),
		State:       ReceiveReceiving,
		ContentKind: "unknown",
		Progress: ReceiveProgress{
			TotalBytes: estPlain,
			PartCount:  env.TotalChunks,
		},
	}, func() {
		asm.discarded.Store(true)
		r.recordAssemblyOutcome(env, relayAssemblyDiscarded)
		r.e.discardHedge(hedgeIdentity{asm.senderID, asm.transferID}, asm.backendID)
		asm.mu.Lock()
		usedP2P := asm.p2pUsed
		asm.mu.Unlock()
		if usedP2P {
			key := store.RelayDiscardKey(env.SenderID, env.TransferID, env.Sig)
			dedup := r.e.dedupRecord(key)
			dedup.RelaySignature = env.Sig
			if err := r.e.st.PutDedup(dedup); err != nil {
				r.e.logPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backendID), "unknown", CodeInternal)
			}
			r.sendClipAck(backendID, env.SenderID, env.TransferID, wire.ClipAckDiscarded)
		}
		asmCancel()
	})
	asm.mu.Lock()
	asm.opID = opID
	asm.mu.Unlock()
	r.e.receiveDiscardGuard(opID, asm.markDiscard)

	go func() {
		defer r.wg.Done()
		result := r.runAssembly(asmCtx, asm, cli, mailboxID)
		asmCancel()
		if r.releaseAssembly(key, asm, result) {
			r.cleanRelayAssembly(cli, mailboxID, env.TransferID, result)
		}
	}()
	return asm, false, ""
}

func (r *relayCoordinator) releaseAssembly(key string, asm *relayAssembly, result relayAssemblyResult) (announced bool) {
	asm.mu.Lock()
	asm.closed = true
	asm.inlineChunk = nil
	asm.memSingle = nil
	asm.downloadGrant = nil
	sf, sp := asm.stageFile, asm.stagePath
	asm.stageFile = nil
	asm.mu.Unlock()
	if sf != nil {
		_ = sf.Close()
	}
	if sp != "" {
		_ = os.Remove(sp)
	}
	r.mu.Lock()
	asm.mu.Lock()
	announced = asm.relayAnnounced
	asm.mu.Unlock()
	now := time.Now()
	until := now.Add(relayReconnectMinBackoff)
	switch result {
	case relayAssemblyRetained:
		until = time.UnixMilli(asm.ve.Envelope.ExpiresMs)
	case relayAssemblyCommitted, relayAssemblyDiscarded:
		// A scan can run while the first acknowledgment is in flight.
		until = now
		if announced {
			until = now.Add(relayCleanupTimeout + relayReconnectMinBackoff)
		}
	case relayAssemblyYielded:
		until = now
	}
	r.deferRelayAssembly(key, until)
	delete(r.assemblies, key)
	scan := r.scanAfterAssembly
	r.scanAfterAssembly = false
	r.mu.Unlock()
	if scan {
		r.wakeMailbox("reconnect")
	}
	return announced
}

// deferRelayAssembly is called with r.mu held.
func (r *relayCoordinator) deferRelayAssembly(key string, until time.Time) {
	if len(r.deferred) >= maxCompletedAssemblies {
		var earliest string
		for k, deadline := range r.deferred {
			if earliest == "" || deadline.Before(r.deferred[earliest]) {
				earliest = k
			}
		}
		delete(r.deferred, earliest)
	}
	r.deferred[key] = until
}

func (r *relayCoordinator) runAssembly(
	ctx context.Context,
	asm *relayAssembly,
	cli *relayclient.Client,
	mailboxID string,
) (result relayAssemblyResult) {
	env := asm.ve.Envelope
	maxChunkCT := int64(env.ChunkSize) + relaycrypto.GCMTagSize
	firstDownload := true
	progressAt := time.Now()
	lastHaveCount := 0

	for {
		if asm.discarded.Load() {
			return r.handleAssemblyAbort(asm, errReceiveDiscarded)
		}
		asm.mu.Lock()
		allDone := asm.haveCount == env.TotalChunks
		var inlineCT []byte
		nextHTTP := -1
		var grant *relayclient.PresignedDownload
		var downloadCtx context.Context
		if !allDone {
			if !relaycrypto.HasBit(asm.have, 0) && len(asm.inlineChunk) > 0 {
				inlineCT = asm.inlineChunk
				asm.inlineChunk = nil
			} else {
				for i := 0; i < env.TotalChunks; i++ {
					if !relaycrypto.HasBit(asm.have, i) && relaycrypto.HasBit(asm.available, i) {
						nextHTTP = i
						asm.httpIndex = i
						downloadCtx, asm.cancelDownload = context.WithCancel(ctx)
						grant, asm.downloadGrant = asm.downloadGrant, nil
						break
					}
				}
			}
		}
		usedP2P := asm.p2pUsed
		relayAnnounced := asm.relayAnnounced
		recordedP2P := asm.p2pRecorded
		haveCount := asm.haveCount
		asm.mu.Unlock()
		if haveCount != lastHaveCount {
			lastHaveCount = haveCount
			progressAt = time.Now()
		}

		if allDone {
			break
		}
		if len(inlineCT) > 0 {
			werr := asm.writeRelayChunk(0, inlineCT, unknownReceiveDuration)
			relayclient.LogReceiveStep(ctx, r.e.log, "download_inline", "", werr)
			if werr != nil && (asm.discarded.Load() || ctx.Err() != nil || errors.Is(werr, errReceiveDiscarded)) {
				return r.handleAssemblyAbort(asm, werr)
			}
			continue
		}
		if nextHTTP >= 0 {
			if firstDownload {
				relayclient.LogReceiveStep(ctx, r.e.log, "download_chunk", "started", nil)
			}
			var ct []byte
			var derr error
			var duration time.Duration
			if grant != nil {
				started := time.Now()
				ct, derr = cli.DownloadGrantedChunk(downloadCtx, grant, maxChunkCT)
				if derr == nil {
					derr = asm.writeRelayChunk(nextHTTP, ct, time.Since(started))
				}
				relayclient.LogReceiveStep(ctx, r.e.log, "download_inline", "", derr)
			}
			wroteInline := grant != nil && derr == nil
			if grant == nil || !wroteInline && downloadCtx.Err() == nil && !asm.discarded.Load() {
				started := time.Now()
				ct, derr = cli.DownloadChunk(downloadCtx, r.e.ident, mailboxID, env.TransferID, nextHTTP, maxChunkCT)
				duration = time.Since(started)
			}
			if firstDownload || derr != nil {
				relayclient.LogReceiveStep(ctx, r.e.log, "download_chunk", "", derr)
				firstDownload = false
			}
			asm.mu.Lock()
			asm.cancelDownload()
			asm.cancelDownload, asm.httpIndex = nil, -1
			usedP2PNow := asm.p2pUsed
			alreadyHave := relaycrypto.HasBit(asm.have, nextHTTP)
			if derr != nil && usedP2PNow {
				// Relay may disappear during P2P recovery. Retry only after
				// a fresh event or poll instead of spinning on the old bit.
				relaycrypto.ClearBit(asm.available, nextHTTP)
			}
			asm.mu.Unlock()
			if derr != nil {
				if asm.discarded.Load() || ctx.Err() != nil {
					return r.handleAssemblyAbort(asm, derr)
				}
				// If P2P handoff delivered it concurrently or is active, continue loop.
				if alreadyHave || usedP2PNow {
					continue
				}
				return r.handleAssemblyAbort(asm, derr)
			}
			if !wroteInline {
				if werr := asm.writeRelayChunk(nextHTTP, ct, duration); werr != nil {
					return r.handleAssemblyAbort(asm, werr)
				}
			}
			continue
		}

		// Yield an idle slot to a waiting transfer only if doing so
		// cannot lose any chunks the sender may have omitted from Relay.
		var idleWait time.Duration
		if !recordedP2P {
			r.mu.Lock()
			anotherWaiting := r.scanAfterAssembly
			r.mu.Unlock()
			if anotherWaiting {
				idleWait = relayAssemblyIdle - time.Since(progressAt)
				if idleWait <= 0 {
					asm.mu.Lock()
					yield := !asm.p2pRecorded && asm.haveCount == haveCount
					if yield {
						asm.closed = true
					}
					asm.mu.Unlock()
					if yield {
						r.e.finishReceiveOp(asm.opID, ReceiveFailed, newErr(CodeUnavailable, "waiting for relay upload"))
						return relayAssemblyYielded
					}
					continue
				}
			}
		}
		// Without a Relay announcement, a local idle timer can wake
		// the assembly but it cannot cause a mailbox query.
		var tick <-chan time.Time
		var timer *time.Timer
		if relayAnnounced {
			timer = time.NewTimer(relayChunkWaitPoll)
		} else if idleWait > 0 {
			timer = time.NewTimer(idleWait)
		}
		if timer != nil {
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return r.handleAssemblyAbort(asm, ctx.Err())
		case <-asm.chunkWake:
			if timer != nil {
				timer.Stop()
			}
		case <-tick:
			if !relayAnnounced {
				continue
			}
			listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			sums, err := cli.ListTransfers(listCtx, r.e.ident, mailboxID)
			cancel()
			if err == nil {
				found := false
				for _, sum := range sums {
					if sum.Envelope.TransferID != env.TransferID || sum.Envelope.SenderID != env.SenderID ||
						sum.Envelope.Sig != env.Sig {
						continue
					}
					found = true
					if bm, berr := relaycrypto.DecodeBitmap(sum.AvailableBitmap, env.TotalChunks); berr == nil {
						asm.mu.Lock()
						asm.mergeRelayAvailability(bm)
						asm.mu.Unlock()
					}
				}
				if !found && !usedP2P {
					return r.handleAssemblyAbort(asm, newErr(CodeNotFound, "relay transfer no longer available"))
				}
			}
		}
	}

	if asm.discarded.Load() {
		return r.handleAssemblyAbort(asm, errReceiveDiscarded)
	}

	r.e.mu.Lock()
	startDone := r.e.startDone
	starting := r.e.life == LifecycleStarting
	r.e.mu.Unlock()
	if starting {
		select {
		case <-startDone:
		case <-ctx.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return r.handleAssemblyAbort(asm, err)
	}

	asm.mu.Lock()
	asm.closed = true
	asm.downloadGrant = nil
	p2pUsed := asm.p2pUsed
	auditTransfer := asm.auditTransfer()
	plainTotal := asm.plainBytes
	sf := asm.stageFile
	single := asm.memSingle
	asm.mu.Unlock()

	var plainReader io.Reader
	if sf != nil {
		if _, serr := sf.Seek(0, io.SeekStart); serr != nil {
			r.e.finishReceiveOp(asm.opID, ReceiveFailed, serr)
			if p2pUsed {
				r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
			}
			return
		}
		plainReader = io.LimitReader(sf, plainTotal)
	} else {
		plainReader = bytes.NewReader(single)
	}

	clipMsg, herr := relaycrypto.ReadPlaintextHeader(plainReader)
	if herr != nil || clipMsg.ID != env.TransferID || clipMsg.Origin != env.SenderID {
		r.e.finishReceiveOp(asm.opID, ReceiveFailed, newErr(CodeInvalidArgument, "malformed relay clip header"))
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		return relayAssemblyRejected
	}

	// Build rpc.ClipPart list for shared limit & admission checks.
	rpcParts := make([]rpc.ClipPart, len(clipMsg.Parts))
	recvParts := make([]receivePart, len(clipMsg.Parts))
	var declaredTotal int64
	for i, p := range clipMsg.Parts {
		declaredTotal += p.Size
		cp := rpc.ClipPart{Index: i, Size: rpc.U64(p.Size)}
		if p.Kind == "file" {
			cp.Kind, cp.Name = "file", p.Name
		} else {
			cp.Kind, cp.MIME = "representation", p.Name
		}
		rpcParts[i] = cp
		recvParts[i] = receivePart{file: p.Kind == "file", mime: cp.MIME, size: p.Size}
	}
	if err := checkClipLimits(rpcParts, r.e); err != nil {
		return r.discardRelayAssembly(asm)
	}
	// Re-check peer authorization immediately before admission.
	if _, ok := r.e.authorizedPeerBackend(env.SenderID); !ok {
		return r.discardRelayAssembly(asm)
	}
	var hedgeView string
	if clipMsg.Hedged {
		if !clipMsg.HedgeEligible() || env.TotalChunks != 1 {
			r.e.finishReceiveOp(asm.opID, ReceiveFailed, newErr(CodeInvalidArgument, "invalid hedged delivery"))
			return relayAssemblyRejected
		}
		hedgeView = clipMsg.HedgeView()
	}
	adm, admission := r.e.admitReceiveWithResult(receiveRequest{
		ctx:               ctx,
		hedgeView:         hedgeView,
		hedgeRoute:        hedgeReceiveRelay,
		relay:             &asm.relayReceiveCommit,
		deliveryMode:      asm.deliveryMode,
		catchupID:         clipMsg.ReconnectCandidate,
		auditTransfer:     auditTransfer,
		sendSeq:           clipMsg.SendSeq,
		sendIntent:        clipMsg.SendIntent,
		sourceApplication: clipMsg.SourceApplication,
		traceParent:       clipMsg.TraceParent,
		backend:           asm.backendID,
		source:            DeviceID(env.SenderID),
		origin:            clipMsg.Origin,
		transfer:          clipMsg.ID,
		view:              clipMsg.Hash,
		total:             declaredTotal,
		parts:             recvParts,
	})
	switch admission {
	case receiveAdmitted:
	case receiveExplicitlyDiscarded, receiveConflictingView, receiveSuperseded, receiveLogicalDuplicate:
		return r.discardRelayAssembly(asm)
	case receiveAlreadyCommittedHistory:
		r.recordAssemblyOutcome(env, relayAssemblyCommitted)
		r.e.finishReceiveOp(asm.opID, ReceiveCommitted, nil)
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckReceived)
		}
		return relayAssemblyCommitted
	case receiveAlreadyProcessed:
		r.recordAssemblyOutcome(env, relayAssemblyRetained)
		r.e.finishReceiveOp(asm.opID, ReceiveDiscarded, nil)
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckReceived)
		}
		return relayAssemblyRetained
	default:
		return r.handleAssemblyAbort(asm, newErr(CodeUnavailable, "relay receive admission did not complete"))
	}

	r.e.receiveDiscardGuard(asm.opID, adm.MarkDiscard)
	body := &receiveBodyReader{r: ctxReader{ctx, plainReader}, discarded: &asm.discarded}
	snap, dir, rerr := wire.ReadClipBody(body, &clipMsg, r.e.recvDir())
	if asm.discarded.Load() || errors.Is(rerr, errReceiveDiscarded) {
		if adm.Discard != nil {
			adm.Discard()
		}
		adm.Fail(errReceiveDiscarded)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		return r.discardRelayAssembly(asm)
	}
	invalidHash := rerr == nil && snap.Hash() != clipMsg.Hash
	if invalidHash {
		rerr = newErr(CodeInvalidState, "relay clip hash mismatch")
	}
	if rerr != nil {
		adm.Fail(rerr)
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		r.e.finishReceiveOp(asm.opID, ReceiveFailed, rerr)
		if p2pUsed {
			r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckFailed)
		}
		if invalidHash {
			return relayAssemblyRejected
		}
		return
	}

	committed := adm.finish(snap, dir, true, nil)
	switch committed {
	case receiveExplicitlyDiscarded:
		return r.discardRelayAssembly(asm)
	case receiveCommittedHistory, receiveCommittedTemporary, receiveAlreadyCommittedHistory, receiveAlreadyProcessed:
		if hedgeView != "" {
			r.e.sendHedgeNotice(asm.backendID, hedgeIdentity{env.SenderID, env.TransferID}, hedgeView, "committed")
		}
	default:
		if asm.discarded.Load() {
			return r.discardRelayAssembly(asm)
		}
		return r.handleAssemblyAbort(asm, newErr(CodeUnavailable, "relay receive did not commit"))
	}
	result = relayAssemblyRetained
	if committed == receiveCommittedHistory || committed == receiveAlreadyCommittedHistory {
		result = relayAssemblyCommitted
	}
	r.recordAssemblyOutcome(env, result)
	r.e.finishReceiveOp(asm.opID, ReceiveCommitted, nil)
	if p2pUsed {
		r.sendClipAck(asm.backendID, env.SenderID, env.TransferID, wire.ClipAckReceived)
	}
	return result
}

func (r *relayCoordinator) discardRelayAssembly(asm *relayAssembly) relayAssemblyResult {
	asm.discarded.Store(true)
	r.recordAssemblyOutcome(asm.ve.Envelope, relayAssemblyDiscarded)
	r.e.finishReceiveOp(asm.opID, ReceiveDiscarded, nil)
	asm.mu.Lock()
	usedP2P := asm.p2pUsed
	asm.mu.Unlock()
	if usedP2P {
		r.sendClipAck(asm.backendID, asm.senderID, asm.transferID, wire.ClipAckDiscarded)
	}
	return relayAssemblyDiscarded
}

func (r *relayCoordinator) handleAssemblyAbort(asm *relayAssembly, err error) relayAssemblyResult {
	if asm.discarded.Load() {
		return r.discardRelayAssembly(asm)
	}
	asm.mu.Lock()
	usedP2P := asm.p2pUsed
	asm.mu.Unlock()
	r.e.finishReceiveOp(asm.opID, ReceiveFailed, err)
	if usedP2P {
		r.sendClipAck(asm.backendID, asm.senderID, asm.transferID, wire.ClipAckFailed)
	}
	return relayAssemblyRetry
}

func (r *relayCoordinator) cleanRelayAssembly(cli *relayclient.Client, mailboxID, transferID string, result relayAssemblyResult) {
	switch result {
	case relayAssemblyCommitted:
		r.bestEffortAck(cli, mailboxID, transferID)
	case relayAssemblyRejected, relayAssemblyDiscarded:
		r.bestEffortDeleteOwner(cli, mailboxID, transferID)
	}
}

func (r *relayCoordinator) bestEffortAck(cli *relayclient.Client, mailboxID, transferID string) {
	c, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
	defer cancel()
	_ = cli.AckTransfer(c, r.e.ident, mailboxID, transferID)
}

func (r *relayCoordinator) bestEffortDeleteOwner(cli *relayclient.Client, mailboxID, transferID string) {
	c, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
	defer cancel()
	_ = cli.DeleteTransferAsOwner(c, r.e.ident, mailboxID, transferID)
}

// authorizedPeerBackend returns the authorized peer backend ID for trusted senderID.
func (e *Engine) authorizedPeerBackend(senderID string) (PluginID, bool) {
	e.mu.Lock()
	procs := append([]*peerProcBackend(nil), e.peerProcs...)
	e.mu.Unlock()
	for _, pp := range procs {
		ok, err := e.allowedPeerOn(string(pp.id), senderID)
		if err == nil && ok && pp.syncEnabled(senderID) {
			return pp.id, true
		}
	}
	return "", false
}

// ---- outbound zero-wait relay fallback ----

type relayPlan struct {
	reservationCleanup func(func())
	peerID             string
	peerPK             []byte
	route              store.RelayRoute
	effectiveMax       int64
	key                targetKey
	view               backendView
	clip               wire.Clip
	packedImages       map[int]io.ReadCloser
	rejection          *Error
}

// planRelayFallbacks finds authorized, sync-enabled offline peers of backend b
// that have a compatible relay route and fit within the relay size cap.
func (b *peerProcBackend) planRelayFallbacks(v backendView, liveSet map[string]bool) ([]relayPlan, *Error) {
	e := b.e
	if e.relay == nil {
		return nil, nil
	}
	cli, _, localMaxBytes, ok := e.relay.snapshotClient()
	if !ok {
		return nil, nil
	}
	_, trusted, official := e.relay.directory(context.Background(), false)
	ds, err := e.st.Devices()
	if err != nil {
		return nil, nil
	}
	files := hasFiles(v.set.c)
	var plans []relayPlan
	var sizeErr *Error
	for _, d := range ds {
		if d.Trust != store.TrustTrusted || liveSet[d.ID] {
			continue
		}
		if len(v.devices) > 0 && !slices.Contains(v.devices, DeviceID(d.ID)) {
			continue
		}
		bd, berr := e.st.InstanceBinding(d.ID, string(b.id))
		if berr != nil || bd.State != store.BindingAuthorized || !bd.SyncEnabled {
			continue
		}
		route, rerr := e.st.RelayRoute(d.ID)
		if rerr != nil || !relayRouteCanRefresh(cli, route, trusted, official) {
			continue
		}
		pv := v
		if !v.manual {
			effPol := applyBindingSendPolicy(v.backendPolicy, fromStoreBindingPolicy(bd.Policy))
			var peerSet sendSet
			if !files || effPol.Files {
				peerSet = buildBackendSendSet(v.set.c, effPol, b.id == BackendTailcat)
			}
			if len(peerSet.parts) == 0 {
				if v.filtered != nil {
					*v.filtered = true
				}
				continue
			}
			pv.set = peerSet
		}
		effMax := localMaxBytes
		if route.MaxBytes > 0 && route.MaxBytes < effMax {
			effMax = route.MaxBytes
		}
		var rejection *Error
		if containsOriginalImage(pv.set) && !route.OriginalImages {
			rejection = unsupportedOriginalImage()
		}
		if containsV2OriginalImage(pv.set) && !route.OriginalImagesV2 {
			rejection = unsupportedOriginalImage()
		}
		if rejection == nil && pv.set.total > effMax && !hasTIFF(pv.set) {
			if v.manual {
				sizeErr = newErr(CodeLimitExceeded, "content exceeds relay size limit while peer is offline")
			}
			continue
		}
		plans = append(plans, relayPlan{
			peerID:       d.ID,
			peerPK:       append([]byte(nil), d.PublicKey...),
			route:        route,
			effectiveMax: effMax,
			key:          targetKey{backend: b.id, kind: TargetDevice, id: d.ID},
			view:         pv,
			clip:         b.wireClipOf(pv),
			rejection:    rejection,
		})
	}
	if len(plans) == 0 && sizeErr != nil {
		return nil, sizeErr
	}
	return plans, nil
}

func (b *peerProcBackend) wireClipOf(v backendView) wire.Clip {
	c := wire.Clip{
		SourceApplication:  v.set.c.source.Clone(),
		T:                  "clip",
		ID:                 v.id,
		Origin:             b.e.ident.DeviceID(),
		TS:                 max(v.tsMs, 0),
		Hash:               v.set.hash,
		ReconnectCandidate: v.reconnectCatchup.id,
	}
	if v.sendSeq != 0 {
		c.SendSeq, c.SendIntent = v.sendSeq, v.sendIntent()
	}
	for _, p := range v.set.parts {
		pm := wire.PartMeta{Size: p.desc.Size}
		if p.desc.Kind == PartFile {
			pm.Kind, pm.Name = "file", p.desc.Name
		} else if clip.IsOriginalImage(p.desc.MIME) {
			pm.Kind, pm.Name = "image", p.desc.MIME
		} else {
			pm.Kind, pm.Name = "fmt", p.desc.MIME
		}
		c.Parts = append(c.Parts, pm)
	}
	return c
}

func (b *peerProcBackend) wakePeer(peerID string) {
	if bridge, ok := b.pb.(plugin.PeerRelayBridge); ok {
		bridge.WakePeer(peerID)
	}
}

func isTextOnlySendSet(set sendSet) bool {
	if len(set.parts) == 0 {
		return false
	}
	for _, p := range set.parts {
		if p == nil || p.desc.Kind != PartRepresentation {
			return false
		}
		mimeType := strings.ToLower(strings.TrimSpace(p.desc.MIME))
		if semi := strings.IndexByte(mimeType, ';'); semi >= 0 {
			mimeType = strings.TrimSpace(mimeType[:semi])
		}
		if !strings.HasPrefix(mimeType, "text/") {
			return false
		}
	}
	return true
}

func (b *peerProcBackend) sendViaRelay(ctx context.Context, plan relayPlan, h backendHost, queued time.Time) (relaySendResult, error) {
	started := time.Now()
	e := b.e
	if plan.rejection != nil {
		return relaySendResult{canUseCompatibility: true}, plan.rejection
	}
	if err := ctx.Err(); err != nil {
		return relaySendResult{}, ctxErr(err)
	}
	// Re-verify authorization, sync switches and limits before opening parts.
	allowed, err := e.allowedPeerOn(string(b.id), plan.peerID)
	if err != nil || !allowed || !b.syncEnabled(plan.peerID) {
		return relaySendResult{}, newErr(CodePermissionDenied, "peer is no longer authorized")
	}
	e.mu.Lock()
	rerr := e.needRunningLocked()
	syncSettings, lim := e.settings.Value.Sync, e.settings.Value.Limits
	e.mu.Unlock()
	if rerr != nil {
		return relaySendResult{}, rerr
	}
	if !syncSettings.Enabled || !syncSettings.Relay.Enabled {
		return relaySendResult{canUseCompatibility: syncSettings.Enabled}, newErr(CodeSyncDisabled, "sync is paused")
	}
	if err := b.authorizeCatchupSend(ctx, plan.peerID, plan.view); err != nil {
		return relaySendResult{}, err
	}
	policy := e.policyOf(b.id)
	if !plan.view.manual {
		policy = applyBindingSendPolicy(policy, b.bindingPolicy(plan.peerID))
	}
	for _, part := range plan.view.set.parts {
		if !syncAllowsPart(part, policy) {
			return relaySendResult{}, newErr(CodeSyncDisabled, "local sync policy did not allow this transfer")
		}
	}
	if lerr := checkLimits(plan.view.set, lim); lerr != nil {
		return relaySendResult{}, lerr
	}
	if crossNetworkFilesTooLarge(plan.view.set.parts, syncSettings.CrossNetworkFileMaxBytes) {
		return relaySendResult{}, crossNetworkFileLimitError()
	}
	plan.effectiveMax = min(plan.effectiveMax, relayMaxBytes(syncSettings.Relay))
	cli, _, ok := e.relay.outboundClient(ctx, plan.route, true)
	if !ok {
		return relaySendResult{canUseCompatibility: true}, retryable(newErr(CodeUnavailable, "relay route or credential is unavailable"))
	}
	checked := time.Now()

	var cleanupPacked func()
	plan, cleanupPacked, err = e.packRelayImages(ctx, plan)
	if err != nil {
		return relaySendResult{}, err
	}
	defer cleanupPacked()
	hdrBytes, err := relaycrypto.EncodePlaintextHeader(plan.clip)
	if err != nil {
		return relaySendResult{}, err
	}
	bodyBytes := relayBodySize(plan.clip)
	if bodyBytes > plan.effectiveMax {
		return relaySendResult{canUseCompatibility: true}, newErr(CodeLimitExceeded, "content exceeds relay size limit")
	}
	plainTotal := int64(len(hdrBytes)) + bodyBytes
	chunkSize, totalChunks, err := relaycrypto.ChunkParams(plainTotal)
	if err != nil {
		return relaySendResult{}, newErr(CodeLimitExceeded, "content too large for relay chunking")
	}
	if plainTotal+int64(totalChunks)*relaycrypto.GCMTagSize > plan.effectiveMax {
		return relaySendResult{canUseCompatibility: true}, newErr(CodeLimitExceeded, "encrypted payload exceeds relay limit")
	}
	bodies, err := e.relayChunkBodies(plan, chunkSize, totalChunks, plainTotal)
	if err != nil {
		return relaySendResult{}, err
	}
	defer bodies.close()
	env, prep, err := e.sealRelayPayload(ctx, cli.Origin(), plan, hdrBytes, chunkSize, totalChunks, bodies.write)
	if err != nil {
		return relaySendResult{}, err
	}
	totalCT := env.TotalCiphertextBytes
	sendChunk := func(ctx context.Context, bridge plugin.PeerRelayHandoffBridge, index int) error {
		chunk, err := bodies.read(index)
		if err != nil {
			return err
		}
		return bridge.SendRelayChunk(ctx, plan.peerID, plan.clip.ID, index, chunk)
	}
	prep.Queue, prep.Checks = started.Sub(queued), checked.Sub(started)
	if err := b.authorizeCatchupSend(ctx, plan.peerID, plan.view); err != nil {
		return relaySendResult{}, err
	}
	var createResp relayclient.CreateTransferResponse
	if plan.clip.Hedged {
		if totalChunks != 1 || plan.reservationCleanup == nil {
			return relaySendResult{}, newErr(CodeInvalidState, "invalid reserved Relay plan")
		}
		plan.reservationCleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
			defer cancel()
			_ = cli.CancelReservedTransfer(c, plan.route.MailboxID, plan.route.DeliveryToken, env.TransferID)
		})
		createResp, err = cli.CreateReservedTransfer(ctx, plan.route.MailboxID, plan.route.DeliveryToken, env, prep)
		var rejection *relayclient.Error
		if errors.As(err, &rejection) && rejection.Status >= 400 && rejection.Status < 500 && rejection.Status != 409 {
			plan.reservationCleanup(nil)
		}
	} else if inlineMax, known := cli.InlineMaxBytes(); totalChunks == 1 && isTextOnlySendSet(plan.view.set) &&
		known && inlineMax > 0 && totalCT <= inlineMax {
		createResp, err = cli.CreateTransferInline(ctx, plan.route.MailboxID, plan.route.DeliveryToken, env, bodies.memory[0], prep)
	} else if directMax, known := cli.DirectMaxBytes(); totalChunks == 1 &&
		known && directMax > 0 && totalCT <= directMax {
		var chunk []byte
		chunk, err = bodies.read(0)
		if err == nil {
			createResp, err = cli.CreateTransferDirect(ctx, plan.route.MailboxID, plan.route.DeliveryToken, env, chunk, prep)
		}
	} else {
		createResp, err = cli.CreateTransfer(ctx, plan.route.MailboxID, plan.route.DeliveryToken, env, prep)
	}
	if err != nil {
		var rejected *relayclient.Error
		denied := errors.As(err, &rejected) && (rejected.Status == 413 || rejected.Status == 429)
		return relaySendResult{canUseCompatibility: denied}, err
	}
	if totalChunks == 1 && (createResp.UploadMode == "inline" || createResp.UploadMode == "direct") {
		h.ReportProgress(plan.key, "", TransferProgress{BytesSent: plan.view.set.total, TotalBytes: plan.view.set.total, PartCount: len(plan.view.set.parts)})
		return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: RouteRelay}, nil
	}
	inlineGrants := make(map[int]relayclient.ChunkUploadGrant, len(createResp.UploadURLs))
	for _, g := range createResp.UploadURLs {
		inlineGrants[g.Index] = g
	}
	grantFor := func(idx int) *relayclient.ChunkUploadGrant {
		g, ok := inlineGrants[idx]
		if !ok {
			return nil
		}
		return &g
	}

	var stateMu sync.Mutex
	commitAttempted, _ := relaycrypto.NewBitmap(totalChunks)
	uploadChunk := func(uploadCtx context.Context, idx int) error {
		chunk, err := bodies.read(idx)
		if err != nil {
			return err
		}
		if err := cli.PutChunk(uploadCtx, plan.route.MailboxID, plan.route.DeliveryToken, plan.clip.ID, idx, chunk, grantFor(idx)); err != nil {
			return err
		}
		if err := uploadCtx.Err(); err != nil {
			return err
		}
		stateMu.Lock()
		relaycrypto.SetBit(commitAttempted, idx)
		stateMu.Unlock()
		return cli.CommitChunk(uploadCtx, plan.route.MailboxID, plan.route.DeliveryToken, plan.clip.ID, idx)
	}
	mayBeCommitted := func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		return relaycrypto.CountBits(commitAttempted, totalChunks) == totalChunks
	}
	deleteTransfer := func() {
		delCtx, cancel := context.WithTimeout(context.Background(), relayCleanupTimeout)
		_ = cli.DeleteTransferAsSender(delCtx, plan.route.MailboxID, plan.route.DeliveryToken, plan.clip.ID)
		cancel()
	}
	deleteOnAbort := func() {
		// The legacy DELETE can erase an already committed transfer. Once every
		// commit may have reached Relay, leave an uncertain result to the mailbox TTL.
		if context.Cause(ctx) != errPeerSendSuperseded || !mayBeCommitted() {
			deleteTransfer()
		}
	}

	// Single-chunk path (≤ 2 MiB): direct PUT chunk 0 + commit.
	if totalChunks == 1 {
		if err := uploadChunk(ctx, 0); err != nil {
			if plan.clip.Hedged {
				return relaySendResult{possibleCommit: mayBeCommitted()}, err
			}
			deleteOnAbort()
			return relaySendResult{}, err
		}
		h.ReportProgress(plan.key, "", TransferProgress{BytesSent: plan.view.set.total, TotalBytes: plan.view.set.total, PartCount: len(plan.view.set.parts)})
		return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: RouteRelay}, nil
	}

	httpUploaded, _ := relaycrypto.NewBitmap(totalChunks)
	remoteHave, _ := relaycrypto.NewBitmap(totalChunks)
	var (
		maxReportedPlain int64
		usedHybrid       bool
		switches         int
	)
	routeOf := func() TransportRoute {
		if usedHybrid {
			return RouteHybrid
		}
		return RouteRelay
	}
	remainingLocked := func() ([]int, int64) {
		var idx []int
		var remBytes int64
		for i := 0; i < totalChunks; i++ {
			if !relaycrypto.HasBit(httpUploaded, i) && !relaycrypto.HasBit(remoteHave, i) {
				idx = append(idx, i)
				remBytes += bodies.size(i)
			}
		}
		return idx, remBytes
	}
	reportProgress := func(p2pSent []byte) {
		stateMu.Lock()
		var doneCT int64
		for i := 0; i < totalChunks; i++ {
			if relaycrypto.HasBit(httpUploaded, i) || relaycrypto.HasBit(remoteHave, i) || relaycrypto.HasBit(p2pSent, i) {
				doneCT += bodies.size(i)
			}
		}
		approxPlain := min((doneCT*plan.view.set.total)/max(totalCT, 1), plan.view.set.total)
		if approxPlain > maxReportedPlain {
			maxReportedPlain = approxPlain
		}
		val := maxReportedPlain
		stateMu.Unlock()
		h.ReportProgress(plan.key, "", TransferProgress{
			BytesSent:  val,
			TotalBytes: plan.view.set.total,
			PartCount:  len(plan.view.set.parts),
		})
	}

	hb, _ := b.pb.(plugin.PeerRelayHandoffBridge)
	largeFile := plan.view.set.hasLargeFile()
	supportsHandoffContents := func() bool {
		return !largeFile || b.peerSupportsLargeFiles(plan.peerID)
	}
	canElectiveProbe := func(remCount int, remBytes int64) bool {
		if hb == nil || switches >= maxHandoffSwitches {
			return false
		}
		if remCount < handoffMinRemainingChunks || remBytes < handoffMinRemainingBytes {
			return false
		}
		connected, handoffCap, _, chunkAckCap := hb.PeerHandoffCaps(plan.peerID)
		return connected && handoffCap && chunkAckCap && supportsHandoffContents()
	}
	canRecoveryHandoff := func() bool {
		if hb == nil || switches >= maxHandoffSwitches {
			return false
		}
		connected, handoffCap, _, _ := hb.PeerHandoffCaps(plan.peerID)
		return connected && handoffCap && supportsHandoffContents()
	}

	mergeRemoteHaveLocked := func(bmStr string) {
		if bmStr == "" {
			return
		}
		haveBM, derr := relaycrypto.DecodeBitmap(bmStr, totalChunks)
		if derr != nil {
			return
		}
		for i := 0; i < totalChunks; i++ {
			if relaycrypto.HasBit(haveBM, i) {
				relaycrypto.SetBit(remoteHave, i)
			}
		}
	}

	wakeCh, unwake := e.relay.watchPeerUp(plan.peerID)
	defer unwake()

	envJSON, err := json.Marshal(env)
	if err != nil {
		deleteOnAbort()
		return relaySendResult{}, err
	}

	type qualifiedHandoff struct {
		offerAck        plugin.RelayHandoffAck
		ackCh           <-chan string
		sessDone        <-chan struct{}
		cleanupAck      func()
		hasAck          bool
		chunkAckCh      <-chan plugin.RelayChunkAck
		chunkSessDone   <-chan struct{}
		cleanupChunkAck func()
		hasChunkAck     bool
	}
	const (
		probeNone = iota
		probeQualified
		probeDiscarded
		probeCompleted
	)

	var (
		offerRetries           int
		probeAttempted         bool
		relayFailedRecovery    bool
		p2pSessionReplaceRetry bool
		pendingHandoff         *qualifiedHandoff
		httpInflight           = make(map[int]bool)
		httpLastProgressAt     time.Time
		httpBatchStart         time.Time
	)

	waitForLiveHandoffSession := func(waitCtx context.Context, requireChunkAck bool) bool {
		ready := func() bool {
			if hb == nil {
				return false
			}
			conn, hCap, _, cCap := hb.PeerHandoffCaps(plan.peerID)
			return conn && hCap && (!requireChunkAck || cCap) && supportsHandoffContents()
		}
		if ready() {
			return true
		}
		grace := time.NewTimer(handoffOfferReplaceGrace)
		defer grace.Stop()
		for {
			if ready() {
				return true
			}
			select {
			case <-wakeCh:
				if ready() {
					return true
				}
			case <-waitCtx.Done():
				return false
			case <-grace.C:
				return ready()
			}
		}
	}

	drainChunkAcks := func(ch <-chan plugin.RelayChunkAck) {
		if ch == nil {
			return
		}
		for {
			select {
			case ack := <-ch:
				if ack.HaveBitmap != "" {
					stateMu.Lock()
					mergeRemoteHaveLocked(ack.HaveBitmap)
					stateMu.Unlock()
				}
			default:
				return
			}
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			if pendingHandoff != nil {
				pendingHandoff.cleanupChunkAck()
				pendingHandoff.cleanupAck()
				pendingHandoff = nil
			}
			if context.Cause(ctx) == errPeerSendSuperseded {
				stateMu.Lock()
				stored := relaycrypto.CountBits(httpUploaded, totalChunks) == totalChunks
				stateMu.Unlock()
				if stored {
					return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: routeOf()}, nil
				}
			}
			deleteOnAbort()
			return relaySendResult{}, ctxErr(err)
		}
		stateMu.Lock()
		remIdx, _ := remainingLocked()
		uploadedCopy := append([]byte(nil), httpUploaded...)
		stateMu.Unlock()

		if len(remIdx) == 0 && pendingHandoff == nil {
			return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRelayStored, route: routeOf()}, nil
		}

		// Branch A: Execute P2P handoff settlement either after a qualified 0040
		// single-chunk probe, on a live session replacement mid-handoff, or as
		// bounded recovery from a terminal Relay failure.
		if pendingHandoff != nil || relayFailedRecovery || p2pSessionReplaceRetry {
			var (
				offerAck        plugin.RelayHandoffAck
				ackCh           <-chan string
				sessDone        <-chan struct{}
				cleanupAck      func()
				hasAck          bool
				chunkAckCh      <-chan plugin.RelayChunkAck
				cleanupChunkAck = func() {}
				fromRecovery    = relayFailedRecovery
			)
			relayFailedRecovery = false
			p2pSessionReplaceRetry = false

			if pendingHandoff != nil {
				qh := pendingHandoff
				pendingHandoff = nil
				offerAck = qh.offerAck
				ackCh = qh.ackCh
				sessDone = qh.sessDone
				cleanupAck = qh.cleanupAck
				hasAck = qh.hasAck
				chunkAckCh = qh.chunkAckCh
				cleanupChunkAck = qh.cleanupChunkAck
			} else if canRecoveryHandoff() {
				ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
				var oerr error
				offerAck, oerr = hb.SendRelayHandoffOffer(ctx, plan.peerID, plugin.RelayHandoffOffer{
					TransferID:          plan.clip.ID,
					EnvelopeJSON:        envJSON,
					RelayUploadedBitmap: relaycrypto.EncodeBitmap(uploadedCopy),
				})
				if oerr != nil {
					cleanupAck()
					var rpcErr *rpc.Error
					if fromRecovery && ctx.Err() == nil && offerRetries < maxHandoffOfferRetries && errors.As(oerr, &rpcErr) && rpcErr.Code == rpc.CodeUnavailable {
						offerRetries++
						if waitForLiveHandoffSession(ctx, false) {
							relayFailedRecovery = true
							continue
						}
					}
					if ctx.Err() != nil {
						deleteOnAbort()
						return relaySendResult{}, ctxErr(ctx.Err())
					}
					if !fromRecovery {
						continue
					}
					deleteOnAbort()
					return relaySendResult{}, oerr
				}
				if !offerAck.Accept {
					cleanupAck()
					switch offerAck.Reason {
					case "discarded", "policy", "limit_exceeded", "permission_denied":
						deleteTransfer()
						return relaySendResult{state: TargetDiscarded, receiptStage: ReceiptStageRemoteDiscarded, route: RouteHybrid}, nil
					case "resource_exhausted":
						if fromRecovery && offerRetries < maxHandoffOfferRetries {
							offerRetries++
							timer := time.NewTimer(time.Duration(offerRetries) * relayReconnectMinBackoff)
							select {
							case <-ctx.Done():
								timer.Stop()
								deleteOnAbort()
								return relaySendResult{}, ctxErr(ctx.Err())
							case <-timer.C:
								relayFailedRecovery = true
								continue
							}
						}
					}
					if !fromRecovery {
						continue
					}
					deleteOnAbort()
					return relaySendResult{}, newErr(CodeUnavailable, "peer rejected recovery handoff")
				}
				if !hasAck {
					ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
				}
				if ch, _, cclean, ok := hb.RegisterRelayChunkAckWaiter(plan.peerID, plan.clip.ID); ok {
					chunkAckCh = ch
					cleanupChunkAck = cclean
				}
			} else {
				if !fromRecovery {
					continue
				}
				deleteOnAbort()
				return relaySendResult{}, newErr(CodeUnavailable, "relay failed and p2p recovery unavailable")
			}

			switches++
			usedHybrid = true
			h.ReportRoute(plan.key, RouteHybrid)

			stateMu.Lock()
			mergeRemoteHaveLocked(offerAck.HaveBitmap)
			stateMu.Unlock()
			drainChunkAcks(chunkAckCh)

			p2pSent, _ := relaycrypto.NewBitmap(totalChunks)
			reportProgress(p2pSent)

			var wantList []int
			if offerAck.WantP2PBitmap != "" {
				if wantBM, derr := relaycrypto.DecodeBitmap(offerAck.WantP2PBitmap, totalChunks); derr == nil {
					stateMu.Lock()
					for i := 0; i < totalChunks; i++ {
						if relaycrypto.HasBit(wantBM, i) && !relaycrypto.HasBit(remoteHave, i) && !relaycrypto.HasBit(httpUploaded, i) {
							wantList = append(wantList, i)
						}
					}
					stateMu.Unlock()
				}
			}

			checkEarlyAck := func() (done bool, res relaySendResult, rerr error) {
				if !hasAck {
					return false, relaySendResult{}, nil
				}
				select {
				case status := <-ackCh:
					switch status {
					case wire.ClipAckReceived:
						return true, relaySendResult{state: TargetSent, receiptStage: ReceiptStageRemoteReceived, route: RouteHybrid}, nil
					case wire.ClipAckDiscarded:
						deleteTransfer()
						return true, relaySendResult{state: TargetDiscarded, receiptStage: ReceiptStageRemoteDiscarded, route: RouteHybrid}, nil
					default:
						return true, relaySendResult{}, newErr(CodeUnavailable, "peer failed to receive handoff transfer")
					}
				default:
					return false, relaySendResult{}, nil
				}
			}

			p2pBroken := false
			for _, idx := range wantList {
				drainChunkAcks(chunkAckCh)
				stateMu.Lock()
				alreadyHave := relaycrypto.HasBit(remoteHave, idx)
				stateMu.Unlock()
				if alreadyHave {
					continue
				}
				if done, res, rerr := checkEarlyAck(); done {
					cleanupChunkAck()
					cleanupAck()
					return res, rerr
				}
				if cerr := sendChunk(ctx, hb, idx); cerr != nil {
					drainChunkAcks(chunkAckCh)
					if done, res, rerr := checkEarlyAck(); done {
						cleanupChunkAck()
						cleanupAck()
						return res, rerr
					}
					cleanupChunkAck()
					cleanupAck()
					if ctx.Err() != nil {
						deleteOnAbort()
						return relaySendResult{}, ctxErr(ctx.Err())
					}
					if fromRecovery {
						deleteOnAbort()
						return relaySendResult{}, cerr
					}
					// Reverse fallback: P2P dropped mid-handoff; resume HTTP for all chunks not in (httpUploaded ∪ remoteHave).
					p2pBroken = true
					break
				}
				relaycrypto.SetBit(p2pSent, idx)
				reportProgress(p2pSent)
			}
			if p2pBroken {
				if switches < maxHandoffSwitches && waitForLiveHandoffSession(ctx, false) {
					p2pSessionReplaceRetry = true
				}
				continue
			}

			// Defensive check: upload any chunk not covered by httpUploaded ∪ remoteHave ∪ p2pSent.
			var uncovered []int
			stateMu.Lock()
			for i := 0; i < totalChunks; i++ {
				if !relaycrypto.HasBit(httpUploaded, i) && !relaycrypto.HasBit(remoteHave, i) && !relaycrypto.HasBit(p2pSent, i) {
					uncovered = append(uncovered, i)
				}
			}
			stateMu.Unlock()
			for _, idx := range uncovered {
				if uerr := uploadChunk(ctx, idx); uerr != nil {
					cleanupChunkAck()
					cleanupAck()
					deleteOnAbort()
					return relaySendResult{}, uerr
				}
				stateMu.Lock()
				relaycrypto.SetBit(httpUploaded, idx)
				stateMu.Unlock()
				reportProgress(p2pSent)
			}

			if !hasAck {
				cleanupChunkAck()
				cleanupAck()
				return relaySendResult{state: TargetSent, receiptStage: ReceiptStageLocalWritten, route: RouteHybrid}, nil
			}

			h.ReportProgress(plan.key, ReceiptStageLocalWritten, TransferProgress{
				BytesSent:  plan.view.set.total,
				TotalBytes: plan.view.set.total,
				PartCount:  len(plan.view.set.parts),
			})
			ackTimer := time.NewTimer(handoffClipAckTimeout)
			select {
			case status := <-ackCh:
				ackTimer.Stop()
				cleanupChunkAck()
				cleanupAck()
				switch status {
				case wire.ClipAckReceived:
					return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRemoteReceived, route: RouteHybrid}, nil
				case wire.ClipAckDiscarded:
					deleteTransfer()
					return relaySendResult{state: TargetDiscarded, receiptStage: ReceiptStageRemoteDiscarded, route: RouteHybrid}, nil
				default:
					return relaySendResult{}, newErr(CodeUnavailable, "peer failed to commit handoff transfer")
				}
			case <-sessDone:
				ackTimer.Stop()
				drainChunkAcks(chunkAckCh)
				if done, res, rerr := checkEarlyAck(); done {
					cleanupChunkAck()
					cleanupAck()
					return res, rerr
				}
				cleanupChunkAck()
				cleanupAck()
				if fromRecovery {
					deleteOnAbort()
					return relaySendResult{}, newErr(CodeUnavailable, "peer disconnected during recovery handoff")
				}
				if switches < maxHandoffSwitches && waitForLiveHandoffSession(ctx, false) {
					p2pSessionReplaceRetry = true
				}
				continue
			case <-ctx.Done():
				ackTimer.Stop()
				cleanupChunkAck()
				cleanupAck()
				deleteOnAbort()
				return relaySendResult{}, ctxErr(ctx.Err())
			case <-ackTimer.C:
				cleanupChunkAck()
				cleanupAck()
				return relaySendResult{}, newErr(CodeTimeout, "timed out waiting for peer handoff confirmation")
			}
		}

		// Branch B: Concurrent HTTP chunk upload batch. Establishing a P2P session
		// runs at most one bounded single-chunk probe concurrently without
		// interrupting active HTTP uploads unless verified P2P progress predicts
		// a shorter completion time (0040).
		httpCtx, httpCancel := context.WithCancel(ctx)
		probeParent, stopProbe := context.WithCancel(ctx)
		var (
			probeCancelledHTTP atomic.Bool
			probeMu            sync.Mutex
			probeOutcome       = probeNone
			probeQualifiedHO   *qualifiedHandoff
			probeWG            sync.WaitGroup
		)

		workers := min(relayUploadConcurrency, len(remIdx))
		stateMu.Lock()
		if httpBatchStart.IsZero() {
			httpBatchStart = time.Now()
			httpLastProgressAt = httpBatchStart
		}
		stateMu.Unlock()

		if hb != nil && !probeAttempted && switches < maxHandoffSwitches {
			probeWG.Add(1)
			go func() {
				defer probeWG.Done()
				// Wait until P2P is connected with CapRelayHandoff + CapRelayChunkAck
				// while the active HTTP batch keeps running.
				for {
					stateMu.Lock()
					rIdx, rBytes := remainingLocked()
					stateMu.Unlock()
					if canElectiveProbe(len(rIdx), rBytes) {
						break
					}
					select {
					case <-httpCtx.Done():
						return
					case <-wakeCh:
					}
				}
				probeAttempted = true

				probeCtx, probeCancel := context.WithTimeout(probeParent, handoffProbeTimeout)
				defer probeCancel()

				waitForReplacement := func(waitCtx context.Context) bool {
					if conn, hCap, _, cCap := hb.PeerHandoffCaps(plan.peerID); conn && hCap && cCap && supportsHandoffContents() {
						return true
					}
					grace := time.NewTimer(handoffOfferReplaceGrace)
					defer grace.Stop()
					for {
						if conn, hCap, _, cCap := hb.PeerHandoffCaps(plan.peerID); conn && hCap && cCap && supportsHandoffContents() {
							return true
						}
						select {
						case <-wakeCh:
							if conn, hCap, _, cCap := hb.PeerHandoffCaps(plan.peerID); conn && hCap && cCap && supportsHandoffContents() {
								return true
							}
						case <-waitCtx.Done():
							return false
						case <-grace.C:
							conn, hCap, _, cCap := hb.PeerHandoffCaps(plan.peerID)
							return conn && hCap && cCap && supportsHandoffContents()
						}
					}
				}

				// Send relay_handoff_offer and probe 1 chunk (with bounded retry on
				// simultaneous-dial session replacement).
			probeSessionLoop:
				for {
					var (
						offerAck   plugin.RelayHandoffAck
						ackCh      <-chan string
						sessDone   <-chan struct{}
						cleanupAck func()
						hasAck     bool
						gotOffer   bool
					)
					for {
						select {
						case <-wakeCh:
						default:
						}
						stateMu.Lock()
						uCopy := append([]byte(nil), httpUploaded...)
						stateMu.Unlock()
						ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
						oAck, oerr := hb.SendRelayHandoffOffer(probeCtx, plan.peerID, plugin.RelayHandoffOffer{
							TransferID:          plan.clip.ID,
							EnvelopeJSON:        envJSON,
							RelayUploadedBitmap: relaycrypto.EncodeBitmap(uCopy),
						})
						if oerr != nil {
							cleanupAck()
							if probeCtx.Err() != nil {
								return
							}
							if offerRetries < maxHandoffOfferRetries {
								offerRetries++
								if waitForReplacement(probeCtx) {
									continue
								}
							}
							return
						}
						offerAck = oAck
						gotOffer = true
						break
					}
					if !gotOffer {
						return
					}

					if !offerAck.Accept {
						cleanupAck()
						switch offerAck.Reason {
						case "discarded", "policy", "limit_exceeded", "permission_denied":
							probeMu.Lock()
							probeOutcome = probeDiscarded
							probeMu.Unlock()
							probeCancelledHTTP.Store(true)
							httpCancel()
						}
						return
					}

					// Re-bind clip_ack waiter if the session was replaced during offer.
					if hasAck {
						select {
						case <-sessDone:
							select {
							case status := <-ackCh:
								cleanupAck()
								probeMu.Lock()
								switch status {
								case wire.ClipAckReceived:
									probeOutcome = probeCompleted
								case wire.ClipAckDiscarded:
									probeOutcome = probeDiscarded
								}
								probeMu.Unlock()
								if probeOutcome != probeNone {
									probeCancelledHTTP.Store(true)
									httpCancel()
								}
								return
							default:
								cleanupAck()
								ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
							}
						default:
						}
					} else {
						ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
					}

					stateMu.Lock()
					mergeRemoteHaveLocked(offerAck.HaveBitmap)
					allDoneOnPeer := true
					for i := 0; i < totalChunks; i++ {
						if !relaycrypto.HasBit(remoteHave, i) {
							allDoneOnPeer = false
							break
						}
					}
					stateMu.Unlock()
					if allDoneOnPeer {
						cleanupAck()
						probeMu.Lock()
						probeOutcome = probeCompleted
						probeMu.Unlock()
						probeCancelledHTTP.Store(true)
						httpCancel()
						return
					}

					wantBM, derr := relaycrypto.DecodeBitmap(offerAck.WantP2PBitmap, totalChunks)
					if derr != nil {
						cleanupAck()
						return
					}
					// Select 1 missing chunk for the bounded probe across the priority
					// tiers (not yet uploaded or in-flight, not yet uploaded, any remaining),
					// preferring the largest ciphertext chunk in each tier and breaking ties
					// by highest index.
					probeIdx := -1
					fallbackNotUploaded := -1
					fallbackAny := -1
					stateMu.Lock()
					for i := totalChunks - 1; i >= 0; i-- {
						if !relaycrypto.HasBit(wantBM, i) || relaycrypto.HasBit(remoteHave, i) {
							continue
						}
						if fallbackAny < 0 || bodies.size(i) > bodies.size(fallbackAny) {
							fallbackAny = i
						}
						if relaycrypto.HasBit(httpUploaded, i) {
							continue
						}
						if fallbackNotUploaded < 0 || bodies.size(i) > bodies.size(fallbackNotUploaded) {
							fallbackNotUploaded = i
						}
						if !httpInflight[i] && (probeIdx < 0 || bodies.size(i) > bodies.size(probeIdx)) {
							probeIdx = i
						}
					}
					stateMu.Unlock()
					if probeIdx < 0 {
						probeIdx = fallbackNotUploaded
					}
					if probeIdx < 0 {
						probeIdx = fallbackAny
					}
					if probeIdx < 0 {
						cleanupAck()
						return
					}

					var (
						chunkAckCh      <-chan plugin.RelayChunkAck
						chunkSessDone   <-chan struct{}
						cleanupChunkAck func()
						hasChunkAck     bool
						probeStart      time.Time
					)
					for {
						chunkAckCh, chunkSessDone, cleanupChunkAck, hasChunkAck = hb.RegisterRelayChunkAckWaiter(plan.peerID, plan.clip.ID)
						if !hasChunkAck {
							if offerRetries < maxHandoffOfferRetries && waitForReplacement(probeCtx) {
								offerRetries++
								cleanupAck()
								ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
								continue
							}
							cleanupAck()
							return
						}

						probeStart = time.Now()
						if cerr := sendChunk(probeCtx, hb, probeIdx); cerr != nil {
							cleanupChunkAck()
							if probeCtx.Err() == nil && offerRetries < maxHandoffOfferRetries && waitForReplacement(probeCtx) {
								offerRetries++
								cleanupAck()
								ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
								continue
							}
							cleanupAck()
							return
						}
						break
					}

					// Wait for the receiver's verified relay_chunk_ack within the bounded probe deadline.
					for {
						select {
						case cack := <-chunkAckCh:
							if cack.HaveBitmap != "" {
								stateMu.Lock()
								mergeRemoteHaveLocked(cack.HaveBitmap)
								stateMu.Unlock()
							}
							if cack.Status == wire.RelayChunkAckCompleted {
								cleanupChunkAck()
								cleanupAck()
								probeMu.Lock()
								probeOutcome = probeCompleted
								probeMu.Unlock()
								probeCancelledHTTP.Store(true)
								httpCancel()
								return
							}
							if cack.Status == wire.RelayChunkAckDiscarded {
								cleanupChunkAck()
								cleanupAck()
								probeMu.Lock()
								probeOutcome = probeDiscarded
								probeMu.Unlock()
								probeCancelledHTTP.Store(true)
								httpCancel()
								return
							}
							if cack.Index != probeIdx {
								continue
							}
							if cack.Status != wire.RelayChunkAckRecorded {
								// Relay delivered first ("duplicate") or receiver rejected: abandon probe and keep Relay.
								cleanupChunkAck()
								cleanupAck()
								return
							}
							probeDur := time.Since(probeStart)
							probeRecordedAt := time.Now()
							stateMu.Lock()
							relaycrypto.SetBit(remoteHave, probeIdx)
							usedHybrid = true
							stateMu.Unlock()
							reportProgress(nil)

							evalSwitch := func() bool {
								stateMu.Lock()
								rIdx, rBytes := remainingLocked()
								inflightCnt := len(httpInflight)
								lastProg := httpLastProgressAt
								batchStart := httpBatchStart
								var relayRecvChunks int
								var relayRecvBytes int64
								for i := 0; i < totalChunks; i++ {
									if i != probeIdx && relaycrypto.HasBit(remoteHave, i) {
										relayRecvChunks++
										relayRecvBytes += bodies.size(i)
									}
								}
								stateMu.Unlock()
								return shouldSwitchToP2P(
									probeDur,
									bodies.size(probeIdx),
									len(rIdx),
									rBytes,
									batchStart,
									lastProg,
									relayRecvChunks,
									relayRecvBytes,
									inflightCnt,
									workers,
								)
							}

							if evalSwitch() {
								probeMu.Lock()
								probeOutcome = probeQualified
								probeQualifiedHO = &qualifiedHandoff{
									offerAck:        offerAck,
									ackCh:           ackCh,
									sessDone:        sessDone,
									cleanupAck:      cleanupAck,
									hasAck:          hasAck,
									chunkAckCh:      chunkAckCh,
									chunkSessDone:   chunkSessDone,
									cleanupChunkAck: cleanupChunkAck,
									hasChunkAck:     hasChunkAck,
								}
								probeMu.Unlock()
								probeCancelledHTTP.Store(true)
								httpCancel()
								return
							}

							// Relay was competitive at probe completion. Keep Relay running and
							// re-evaluate using this single verified probe only while it remains
							// fresh and the same P2P session stays alive (zero extra probes).
							recheckTick := time.NewTicker(25 * time.Millisecond)
							freshTimer := time.NewTimer(handoffProbeTimeout - time.Since(probeRecordedAt))
							defer recheckTick.Stop()
							defer freshTimer.Stop()
							for {
								select {
								case <-httpCtx.Done():
									cleanupChunkAck()
									cleanupAck()
									return
								case <-chunkSessDone:
									cleanupChunkAck()
									cleanupAck()
									if httpCtx.Err() != nil || !waitForReplacement(httpCtx) {
										return
									}
									ackCh, sessDone, cleanupAck, hasAck = hb.RegisterRelayClipAckWaiter(plan.peerID, plan.clip.ID)
									chunkAckCh, chunkSessDone, cleanupChunkAck, hasChunkAck = hb.RegisterRelayChunkAckWaiter(plan.peerID, plan.clip.ID)
									if !hasChunkAck {
										cleanupAck()
										return
									}
								case <-freshTimer.C:
									cleanupChunkAck()
									cleanupAck()
									return
								case <-recheckTick.C:
									if evalSwitch() {
										probeMu.Lock()
										probeOutcome = probeQualified
										probeQualifiedHO = &qualifiedHandoff{
											offerAck:        offerAck,
											ackCh:           ackCh,
											sessDone:        sessDone,
											cleanupAck:      cleanupAck,
											hasAck:          hasAck,
											chunkAckCh:      chunkAckCh,
											chunkSessDone:   chunkSessDone,
											cleanupChunkAck: cleanupChunkAck,
											hasChunkAck:     hasChunkAck,
										}
										probeMu.Unlock()
										probeCancelledHTTP.Store(true)
										httpCancel()
										return
									}
								}
							}
						case <-chunkSessDone:
							cleanupChunkAck()
							cleanupAck()
							if probeCtx.Err() == nil && offerRetries < maxHandoffOfferRetries && waitForReplacement(probeCtx) {
								offerRetries++
								continue probeSessionLoop
							}
							return
						case <-probeCtx.Done():
							cleanupChunkAck()
							cleanupAck()
							return
						}
					}
				}
			}()
		}

		tasks := make(chan int, len(remIdx))
		for _, idx := range remIdx {
			tasks <- idx
		}
		close(tasks)

		var (
			wg       sync.WaitGroup
			errMu    sync.Mutex
			firstErr error
		)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range tasks {
					if httpCtx.Err() != nil {
						return
					}
					stateMu.Lock()
					if relaycrypto.HasBit(remoteHave, idx) || relaycrypto.HasBit(httpUploaded, idx) {
						stateMu.Unlock()
						continue
					}
					httpInflight[idx] = true
					stateMu.Unlock()

					uerr := uploadChunk(httpCtx, idx)

					stateMu.Lock()
					delete(httpInflight, idx)
					if uerr == nil {
						relaycrypto.SetBit(httpUploaded, idx)
						httpLastProgressAt = time.Now()
					}
					stateMu.Unlock()

					if uerr != nil {
						if probeCancelledHTTP.Load() && ctx.Err() == nil {
							return
						}
						errMu.Lock()
						if firstErr == nil {
							firstErr = uerr
						}
						errMu.Unlock()
						httpCancel()
						return
					}
					reportProgress(nil)
				}
			}()
		}
		wg.Wait()
		httpCancel()
		if firstErr == nil {
			stopProbe()
		}
		// On HTTP failure, the active probe can finish within its own budget
		// before recovery reuses the session and the receiver's confirmed chunks.
		probeWG.Wait()
		stopProbe()

		probeMu.Lock()
		pOutcome := probeOutcome
		pHO := probeQualifiedHO
		probeMu.Unlock()

		switch pOutcome {
		case probeDiscarded:
			deleteTransfer()
			return relaySendResult{state: TargetDiscarded, receiptStage: ReceiptStageRemoteDiscarded, route: RouteHybrid}, nil
		case probeCompleted:
			return relaySendResult{state: TargetSent, receiptStage: ReceiptStageRemoteReceived, route: RouteHybrid}, nil
		case probeQualified:
			pendingHandoff = pHO
			continue
		}

		if firstErr != nil {
			if ctx.Err() == nil && canRecoveryHandoff() {
				relayFailedRecovery = true
				continue
			}
			deleteOnAbort()
			return relaySendResult{}, firstErr
		}
		// Re-loop to verify all chunks are covered and return cleanly.
	}
}

// shouldSwitchToP2P compares verified single-chunk P2P probe timing against
// receiver-verified Relay progress and active stall duration, returning true
// only when remaining chunks have a shorter estimated completion time over P2P (0040).
func shouldSwitchToP2P(
	probeDur time.Duration,
	probeBytes int64,
	remChunks int,
	remBytes int64,
	httpBatchStart time.Time,
	httpLastProgressAt time.Time,
	relayRecvChunks int,
	relayRecvBytes int64,
	httpInflightCount int,
	httpWorkers int,
) bool {
	if remChunks < handoffMinRemainingChunks || remBytes < handoffMinRemainingBytes || probeBytes <= 0 {
		return false
	}
	if probeDur < 100*time.Microsecond {
		probeDur = 100 * time.Microsecond
	}
	switchOverhead := probeDur
	if switchOverhead > handoffSwitchOverheadCap {
		switchOverhead = handoffSwitchOverheadCap
	}
	p2pBps := float64(probeBytes) / probeDur.Seconds()
	p2pETA := time.Duration(float64(remBytes)/p2pBps*float64(time.Second)) + switchOverhead

	now := time.Now()
	httpElapsed := now.Sub(httpBatchStart)
	if httpElapsed < 100*time.Microsecond {
		httpElapsed = 100 * time.Microsecond
	}
	workers := max(1, httpWorkers)

	var relayETA time.Duration
	if relayRecvBytes > 0 && relayRecvChunks > 0 {
		relayBps := float64(relayRecvBytes) / httpElapsed.Seconds()
		relayETA = time.Duration(float64(remBytes) / relayBps * float64(time.Second))
		sinceLast := now.Sub(httpLastProgressAt)
		if httpInflightCount > 0 && sinceLast > probeDur {
			stallETA := time.Duration(float64(sinceLast) * float64(remChunks) / float64(workers))
			if stallETA > relayETA {
				relayETA = stallETA
			}
		}
	} else {
		if httpElapsed < probeDur {
			return false
		}
		relayETA = time.Duration(float64(httpElapsed) * float64(remChunks) / float64(workers))
	}
	return p2pETA < relayETA
}

// encodeJSONForTest keeps json import used cleanly if needed in future extensions.
var _ = json.Marshal
