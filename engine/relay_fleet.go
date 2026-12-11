package engine

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const (
	relayFleetPollInterval = 30 * time.Second
	relayFleetHealthRetry  = time.Minute
	relayFleetFailures     = 3
)

type relayMailbox struct {
	client        *relayclient.Client
	id            string
	ctx           context.Context
	cancel        context.CancelFunc
	initialScan   chan struct{}
	authWake      chan struct{}
	reconnectWake chan struct{}    // protected by relayCoordinator.mu
	deferredLive  map[string]int64 // envelope signature -> expiry, protected by relayCoordinator.mu
}

func (r *relayCoordinator) fleetAuth() OfficialRelayAuthProvider {
	if r.e.opts.relayClient != nil {
		return nil
	}
	fleet, _ := r.e.opts.RelayAuth.(OfficialRelayAuthProvider)
	return fleet
}

func (r *relayCoordinator) directory(ctx context.Context, refresh bool) (string, []string, bool) {
	r.mu.Lock()
	enabled := r.control.active && r.control.fleetEnabled
	r.mu.Unlock()
	if !enabled {
		return "", nil, false
	}
	return r.fleetAuth().RelayDirectory(ctx, refresh)
}

func relayRouteAllowed(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) bool {
	if route.MailboxID == "" || route.DeliveryToken == "" {
		return false
	}
	if !official {
		return primary.ValidatePeerOrigin(route.RelayOrigin) == nil
	}
	return (route.MultiOrigin || route.RelayOrigin == relayclient.DefaultURL) &&
		relayclient.ValidateOfficialPeerOrigin(route.RelayOrigin, trusted) == nil
}

func relayRouteCanRefresh(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) bool {
	if official && trusted == nil {
		// An expired directory can be refreshed before dialing a stored route.
		trusted = []string{route.RelayOrigin}
	}
	return relayRouteAllowed(primary, route, trusted, official)
}

func (r *relayCoordinator) outboundClient(ctx context.Context, route store.RelayRoute, refresh bool) (*relayclient.Client, int64, bool) {
	primary, _, limit, ok := r.snapshotClient()
	if !ok {
		return nil, 0, false
	}
	_, trusted, official := r.directory(ctx, refresh)
	validate := relayRouteCanRefresh
	if refresh {
		validate = relayRouteAllowed
	}
	if !validate(primary, route, trusted, official) {
		return nil, 0, false
	}
	if !official {
		return primary, limit, true
	}
	if refresh && !r.fleetAuth().EnsureRelayOrigin(ctx, route.RelayOrigin) {
		return nil, 0, false
	}
	client := r.clientForOrigin(route.RelayOrigin)
	if client == nil {
		return nil, 0, false
	}
	return client, limit, true
}

func (r *relayCoordinator) makeClient(origin, accessKey string) (*relayclient.Client, error) {
	cfg := relayclient.Config{BaseURL: origin, Logger: r.e.log, AccessKey: accessKey}
	if auth := r.e.opts.RelayAuth; auth != nil {
		cfg.AccessKey = ""
		cfg.AccessKeyProvider = func() (string, bool) { return auth.AccessKey(origin) }
		cfg.OnAuthFailure = func(ctx context.Context, rejected string) bool { return auth.OnUnauthorized(ctx, origin, rejected) }
	}
	if configure := r.e.opts.configureRelayClient; configure != nil {
		configure(&cfg)
	}
	return relayclient.New(cfg)
}

func (r *relayCoordinator) clientForOrigin(origin string) *relayclient.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.control.active {
		return nil
	}
	if cli := r.control.clients[origin]; cli != nil {
		return cli
	}
	cli, err := r.makeClient(origin, "")
	if err != nil {
		return nil
	}
	r.control.clients[origin] = cli
	return cli
}

func (r *relayCoordinator) startMailboxLocked(cli *relayclient.Client, id string) *relayMailbox {
	ctx, cancel := context.WithCancel(r.control.runCtx)
	mb := &relayMailbox{
		client: cli, id: id, ctx: ctx, cancel: cancel,
		initialScan: make(chan struct{}), authWake: make(chan struct{}, 1),
		deferredLive: make(map[string]int64),
	}
	r.control.mailboxes[cli.Origin()] = mb
	r.requestMailboxScanLocked("startup")
	r.wg.Go(func() { r.runLoop(mb) })
	return mb
}

func (r *relayCoordinator) ensureMailbox(cli *relayclient.Client) *relayMailbox {
	id, err := relaycrypto.DeriveMailboxID(cli.Origin(), r.e.ident.Public())
	if err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.control.active || r.control.clients[cli.Origin()] != cli {
		return nil
	}
	if mb := r.control.mailboxes[cli.Origin()]; mb != nil {
		return mb
	}
	return r.startMailboxLocked(cli, id)
}

func (r *relayCoordinator) wakeFleet() {
	select {
	case r.control.fleetWake <- struct{}{}:
	default:
	}
}

func (r *relayCoordinator) preferredRelayOrigin(recommended string, trusted []string) string {
	r.mu.Lock()
	unhealthy := time.Now().Before(r.control.unhealthy[recommended])
	r.mu.Unlock()
	if !unhealthy && relayclient.ValidateOfficialPeerOrigin(recommended, trusted) == nil {
		return recommended
	}
	if slices.Contains(trusted, relayclient.DefaultURL) {
		return relayclient.DefaultURL
	}
	return ""
}

func (r *relayCoordinator) runRelayFleet(ctx context.Context) {
	ticker := time.NewTicker(relayFleetPollInterval)
	defer ticker.Stop()
	var previousOrigin string
	var previousTrusted []string
	initial := true
	for ctx.Err() == nil {
		discoveryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		recommended, trusted, official := r.directory(discoveryCtx, true)
		preferred := r.preferredRelayOrigin(recommended, trusted)
		if official {
			r.reconcileFleetMailboxes(discoveryCtx, preferred, trusted)
		}
		if trusted != nil {
			r.applyPendingRelayProfiles(trusted)
		}
		cancel()
		if initial {
			// Include remembered regional mailboxes in the first catch-up choice.
			r.wg.Go(func() { r.runMailboxScan(ctx) })
			initial = false
		}
		if preferred != previousOrigin || !slices.Equal(trusted, previousTrusted) {
			previousOrigin, previousTrusted = preferred, trusted
			r.pushProfiles()
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-r.control.fleetWake:
		}
	}
}

func (r *relayCoordinator) reconcileFleetMailboxes(ctx context.Context, preferred string, trusted []string) {
	mailboxes, err := r.e.st.OfficialRelayMailboxes()
	if err != nil {
		return
	}
	if preferred != "" {
		mailboxes[preferred] = 0
	}
	for origin, deadline := range mailboxes {
		r.reconcileFleetMailbox(ctx, origin, deadline, trusted)
	}
}

func (r *relayCoordinator) reconcileFleetMailbox(ctx context.Context, origin string, deadline int64, trusted []string) {
	allowed := relayclient.ValidateOfficialPeerOrigin(origin, trusted) == nil
	switch {
	case allowed && deadline != 0:
		_ = r.e.st.RememberOfficialRelayMailbox(origin)
	case !allowed && trusted != nil && deadline == 0:
		var err error
		deadline, err = r.e.st.RelayMailboxDrain(origin, time.Now().Add(relaycrypto.MaxTTL).UnixMilli())
		if err != nil {
			return
		}
	}
	if !allowed && deadline != 0 && time.Now().UnixMilli() >= deadline {
		r.mu.Lock()
		if mb := r.control.mailboxes[origin]; mb != nil && mb.client != r.control.client {
			delete(r.control.mailboxes, origin)
			mb.cancel()
		}
		if r.control.origin != origin {
			delete(r.control.clients, origin)
		}
		r.mu.Unlock()
		return
	}
	if allowed {
		r.fleetAuth().EnsureRelayOrigin(ctx, origin)
	} else if deadline != 0 && trusted != nil {
		r.fleetAuth().EnsureDrainingRelayOrigin(ctx, origin)
	}
	if _, usable := r.e.opts.RelayAuth.AccessKey(origin); usable && ctx.Err() == nil {
		if cli := r.clientForOrigin(origin); cli != nil {
			r.ensureMailbox(cli)
		}
	}
}

func (r *relayCoordinator) mailboxForEnvelope(env relaycrypto.Envelope) *relayMailbox {
	r.mu.Lock()
	mailboxes := make([]*relayMailbox, 0, len(r.control.mailboxes))
	for _, mb := range r.control.mailboxes {
		mailboxes = append(mailboxes, mb)
	}
	r.mu.Unlock()
	if len(mailboxes) == 1 {
		return mailboxes[0]
	}
	device, err := r.e.st.Device(env.SenderID)
	if err != nil || device.Trust != store.TrustTrusted {
		return nil
	}
	for _, mb := range mailboxes {
		if _, err := relaycrypto.VerifyEnvelope(mb.client.Origin(), env, r.e.ident.DeviceID(), device.PublicKey, time.Now()); err == nil {
			return mb
		}
	}
	return nil
}

func relayProfilePayload(recipient string, prof plugin.RelayProfile) []byte {
	var payload []byte
	for _, field := range []string{recipient, prof.RelayOrigin, prof.MailboxID, prof.DeliveryToken} {
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(field)))
		payload = append(payload, field...)
	}
	payload = binary.BigEndian.AppendUint64(payload, uint64(prof.MaxBytes))
	return binary.BigEndian.AppendUint64(payload, prof.Epoch)
}

func (r *relayCoordinator) provideFleetRelayProfile(peerID string, multiOrigin bool) (plugin.RelayProfile, bool) {
	cli, mailboxID, limit, ok := r.snapshotClient()
	if !ok {
		return plugin.RelayProfile{}, false
	}
	r.mu.Lock()
	mb := r.control.mailboxes[cli.Origin()]
	r.mu.Unlock()
	if mb == nil {
		return plugin.RelayProfile{}, false
	}
	ctx, cancel := context.WithTimeout(mb.ctx, 8*time.Second)
	defer cancel()
	recommended, trusted, official := r.directory(ctx, true)
	if official {
		origin := relayclient.DefaultURL
		if multiOrigin {
			origin = r.preferredRelayOrigin(recommended, trusted)
		}
		if relayclient.ValidateOfficialPeerOrigin(origin, trusted) != nil || !r.fleetAuth().EnsureRelayOrigin(ctx, origin) {
			return plugin.RelayProfile{}, false
		}
		cli = r.clientForOrigin(origin)
		if cli == nil {
			return plugin.RelayProfile{}, false
		}
		mb := r.ensureMailbox(cli)
		if mb == nil {
			return plugin.RelayProfile{}, false
		}
		mailboxID = mb.id
	}
	profile, ok := r.registerRelayProfile(ctx, peerID, cli, mailboxID, limit)
	if ok && official && r.e.st.RememberOfficialRelayMailbox(cli.Origin()) != nil {
		return plugin.RelayProfile{}, false
	}
	if ok && multiOrigin {
		profile.Signature = base64.RawURLEncoding.EncodeToString(r.e.ident.SignRelayProfile(relayProfilePayload(peerID, profile)))
	}
	return profile, ok
}

func (r *relayCoordinator) onFleetRelayProfile(peerID string, prof plugin.RelayProfile, multiOrigin bool) {
	d, err := r.e.st.Device(peerID)
	if err != nil || d.Trust != store.TrustTrusted {
		return
	}
	if multiOrigin {
		signature, err := base64.RawURLEncoding.DecodeString(prof.Signature)
		if err != nil || !identity.VerifyRelayProfile(d.PublicKey, relayProfilePayload(r.e.ident.DeviceID(), prof), signature) {
			return
		}
	}
	r.storeRelayProfile(peerID, d.PublicKey, prof, multiOrigin)
}

func (r *relayCoordinator) applyPendingRelayProfiles(trusted []string) {
	r.control.profileMu.Lock()
	cli, _, _, active := r.snapshotClient()
	if !active {
		r.control.profileMu.Unlock()
		return
	}
	r.mu.Lock()
	pending := r.control.pendingProfiles
	r.control.pendingProfiles = make(map[string]store.RelayRoute)
	r.mu.Unlock()
	var changed []string
	for _, route := range pending {
		if relayRouteAllowed(cli, route, trusted, true) && r.savePeerRelayRoute(route) {
			changed = append(changed, route.DeviceID)
		}
	}
	r.control.profileMu.Unlock()
	for _, id := range changed {
		r.e.deviceChanged(id)
	}
}

func (r *relayCoordinator) savePeerRelayRoute(route store.RelayRoute) bool {
	device, err := r.e.st.Device(route.DeviceID)
	return err == nil && device.Trust == store.TrustTrusted && r.e.st.UpsertRelayRoute(route) == nil
}
