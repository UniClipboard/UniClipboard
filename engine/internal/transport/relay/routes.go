package relay

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// Routes orders promotion of authenticated profiles with withdrawal, even
// while a credential hold has stopped all subscriptions.
type Routes struct {
	Store   *store.Store
	mu      sync.Mutex
	pending map[string]store.RelayRoute
}

// Admission distinguishes an expired directory from an authoritative denial.
// Only the former may be refreshed during planning or held for promotion.
type Admission uint8

const (
	Denied Admission = iota
	NeedsDirectory
	Allowed
)

func CheckRoute(primary *relayclient.Client, route store.RelayRoute, trusted []string, official bool) Admission {
	switch {
	case route.MailboxID == "" || route.DeliveryToken == "":
		return Denied
	case !official:
		if primary.ValidatePeerOrigin(route.RelayOrigin) == nil {
			return Allowed
		}
	case !route.MultiOrigin && route.RelayOrigin != relayclient.DefaultURL:
		return Denied
	case trusted == nil && relayclient.CanonicalOfficialOrigin(route.RelayOrigin):
		return NeedsDirectory
	case relayclient.ValidateOfficialPeerOrigin(route.RelayOrigin, trusted) == nil:
		return Allowed
	}
	return Denied
}

func (f *Fleet) Outbound(ctx context.Context, route store.RelayRoute, refresh bool) (*relayclient.Client, int64, bool) {
	if f == nil {
		return nil, 0, false
	}
	_, trusted, official := f.Directory(ctx, refresh)
	cli := f.Primary.Client
	admission := CheckRoute(cli, route, trusted, official)
	if admission == Denied || refresh && admission == NeedsDirectory {
		return nil, 0, false
	}
	if official {
		if refresh && !f.ensure(ctx, route.RelayOrigin) {
			return nil, 0, false
		}
		mb := f.endpoint(route.RelayOrigin, false)
		if mb == nil {
			return nil, 0, false
		}
		cli = mb.Client
	}
	limit, ok := f.LimitFor(cli)
	return cli, limit, ok
}

func (f *Fleet) Ready(peerID string) bool {
	if f == nil {
		return false
	}
	route, err := f.cfg.Routes.Store.RelayRoute(peerID)
	if err != nil {
		return false
	}
	_, trusted, official := f.Directory(context.Background(), false)
	return CheckRoute(f.Primary.Client, route, trusted, official) == Allowed
}

func profilePayload(recipient string, prof plugin.RelayProfile) []byte {
	var payload []byte
	for _, field := range []string{recipient, prof.RelayOrigin, prof.MailboxID, prof.DeliveryToken} {
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(field)))
		payload = append(payload, field...)
	}
	payload = binary.BigEndian.AppendUint64(payload, uint64(prof.MaxBytes))
	return binary.BigEndian.AppendUint64(payload, prof.Epoch)
}

func (r *Routes) trusted(peerID string) (store.Device, bool) {
	d, err := r.Store.Device(peerID)
	return d, err == nil && d.Trust == store.TrustTrusted
}

func (r *Routes) save(route store.RelayRoute) bool {
	_, trusted := r.trusted(route.DeviceID)
	return trusted && r.Store.UpsertRelayRoute(route) == nil
}

// Accept verifies the original signed bytes before normalization. A pending
// profile has already passed authentication but still lacks a directory.
func (f *Fleet) Accept(peerID string, prof plugin.RelayProfile, multi bool) (saved, mismatch bool) {
	if f == nil {
		return false, false
	}
	r := f.cfg.Routes
	device, ok := r.trusted(peerID)
	if !ok {
		return false, false
	}
	if multi {
		signature, err := base64.RawURLEncoding.DecodeString(prof.Signature)
		if err != nil || !identity.VerifyRelayProfile(device.PublicKey, profilePayload(f.cfg.Owner.DeviceID(), prof), signature) {
			return false, false
		}
	}
	_, trusted, official := f.Directory(context.Background(), false)
	origin, err := relaycrypto.NormalizeRelayOrigin(prof.RelayOrigin)
	if err != nil || official && origin != prof.RelayOrigin {
		return false, false
	}
	mailbox, err := relaycrypto.DeriveMailboxID(origin, device.PublicKey)
	if err != nil || mailbox != prof.MailboxID {
		return false, false
	}
	route := store.RelayRoute{
		DeviceID: peerID, RelayOrigin: origin, MailboxID: mailbox,
		DeliveryToken: prof.DeliveryToken, MaxBytes: prof.MaxBytes, Epoch: prof.Epoch,
		UpdatedMs: time.Now().UnixMilli(), MultiOrigin: multi, Shared: prof.Shared,
		OriginalImages: prof.OriginalImages, OriginalImagesV2: prof.OriginalImagesV2,
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f.Primary.Context.Err() != nil {
		return false, false
	}
	switch CheckRoute(f.Primary.Client, route, trusted, official) {
	case NeedsDirectory:
		if r.pending == nil {
			r.pending = make(map[string]store.RelayRoute)
		}
		r.pending[peerID] = route
		signal(f.wake)
		return false, false
	case Allowed:
		delete(r.pending, peerID)
		return r.save(route), false
	default:
		return false, true
	}
}

func (f *Fleet) promote(trusted []string) []string {
	r := f.cfg.Routes
	r.mu.Lock()
	defer r.mu.Unlock()
	if trusted == nil || f.Primary.Context.Err() != nil {
		return nil
	}
	var changed []string
	for id, route := range r.pending {
		if CheckRoute(f.Primary.Client, route, trusted, true) == Allowed && r.save(route) {
			changed = append(changed, id)
		}
	}
	clear(r.pending)
	return changed
}

func (r *Routes) Withdraw(peerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.withdrawLocked(peerID)
}

func (r *Routes) withdrawLocked(peerID string) bool {
	delete(r.pending, peerID)
	deleted, err := r.Store.DeleteRelayRoute(peerID)
	return err == nil && deleted
}

func (r *Routes) token(peer, origin string) (store.RelayToken, error) {
	tok, err := r.Store.RelayToken(peer, origin)
	if !errors.Is(err, store.ErrRelayTokenNotFound) {
		return tok, err
	}
	raw, err := relaycrypto.NewDeliveryToken()
	if err != nil {
		return tok, err
	}
	err = r.Store.UpsertRelayToken(store.RelayToken{
		DeviceID: peer, RelayOrigin: origin, DeliveryToken: raw,
		TokenHash: relaycrypto.TokenHash(raw), Epoch: 1,
	})
	if err != nil {
		return tok, err
	}
	// A concurrent insertion can win. Only advertise the persisted token.
	return r.Store.RelayToken(peer, origin)
}

type senderRegistration struct {
	done           chan struct{}
	cancel         context.CancelFunc
	err            error
	retryAt        time.Time
	backoff        retrySchedule
	profileWaiters int
	profilePending bool
	lateSuccess    bool
}

func (f *Fleet) deferProfiles(until time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ctx := f.Primary.Context
	if f.cfg.PushProfiles == nil || ctx.Err() != nil {
		return
	}
	if f.profileTimer != nil {
		if until.Before(f.profileRetryAt) {
			f.profileRetryAt = until
			f.profileTimer.Reset(time.Until(until))
		}
		return
	}
	timer := time.NewTimer(time.Until(until))
	f.profileTimer = timer
	f.profileRetryAt = until
	f.wg.Go(func() {
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		f.mu.Lock()
		f.profileTimer = nil
		f.mu.Unlock()
		if ctx.Err() == nil {
			f.cfg.PushProfiles()
		}
	})
}

// Startup recovery and live profile exchange use the same registration cache.
// A late response cannot populate a replacement mailbox or a different limit.
func (mb *Mailbox) startRegistration(hash string, limit int64, forProfile bool) *senderRegistration {
	f := mb.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cfg.Limit != limit || mb.Context.Err() != nil {
		return nil
	}
	attempt := mb.registrations[hash]
	if attempt == nil || !attempt.retryAt.IsZero() && !time.Now().Before(attempt.retryAt) {
		request, cancel := context.WithTimeout(mb.Context, 8*time.Second)
		previous := attempt
		attempt = &senderRegistration{done: make(chan struct{}), cancel: cancel}
		if previous != nil {
			attempt.backoff = previous.backoff
		}
		version := mb.authVersion
		mb.registrations[hash] = attempt
		f.wg.Go(func() {
			defer cancel()
			err := mb.Client.RegisterSender(request, f.cfg.Owner, mb.ID, hash, limit)
			mb.finishRegistration(hash, version, attempt, err)
		})
	}
	if forProfile && attempt.cancel != nil {
		attempt.profileWaiters++
		attempt.profilePending = true
	}
	return attempt
}

func (mb *Mailbox) admitSender(peerID string, limit int64, saved *store.RelayToken) (store.RelayToken, *senderRegistration) {
	routes := mb.fleet.cfg.Routes
	routes.mu.Lock()
	defer routes.mu.Unlock()
	if _, ok := routes.trusted(peerID); !ok {
		return store.RelayToken{}, nil
	}
	origin := mb.Client.Origin()
	var token store.RelayToken
	var err error
	if saved == nil {
		token, err = routes.token(peerID, origin)
	} else {
		token, err = routes.Store.RelayToken(peerID, origin)
		if token.TokenHash != saved.TokenHash {
			return store.RelayToken{}, nil
		}
	}
	if err != nil || token.DeliveryToken == "" {
		return store.RelayToken{}, nil
	}
	return token, mb.startRegistration(token.TokenHash, limit, saved == nil)
}

func (mb *Mailbox) waitRegistration(ctx context.Context, attempt *senderRegistration) error {
	if attempt == nil {
		return context.Canceled
	}
	f := mb.fleet
	select {
	case <-ctx.Done():
		f.mu.Lock()
		pending := attempt.cancel != nil
		if pending {
			attempt.profileWaiters--
		}
		f.mu.Unlock()
		if pending {
			return ctx.Err()
		}
	case <-attempt.done:
	}
	if !attempt.retryAt.IsZero() {
		f.deferProfiles(attempt.retryAt)
	}
	return attempt.err
}

func (mb *Mailbox) finishRegistration(hash string, version uint64, attempt *senderRegistration, err error) {
	f := mb.fleet
	f.mu.Lock()
	attempt.cancel = nil
	switch {
	case mb.registrations[hash] != attempt || mb.Context.Err() != nil:
		attempt.lateSuccess = err == nil
		err = context.Canceled
	case errors.Is(err, context.Canceled):
		delete(mb.registrations, hash)
	case err != nil:
		attempt.retryAt = time.Now().Add(attempt.backoff.next(retryFloor(err), maxMailboxBackoff))
		if mb.authVersion != version {
			delete(mb.registrations, hash)
		}
	}
	attempt.err = err
	wake := attempt.profilePending && attempt.profileWaiters == 0
	close(attempt.done)
	f.mu.Unlock()
	if wake && err == nil {
		f.deferProfiles(time.Now())
	} else if wake && !attempt.retryAt.IsZero() {
		f.deferProfiles(attempt.retryAt)
	}
}

func (mb *Mailbox) restoreSenders() {
	r := mb.fleet.cfg.Routes
	tokens, err := r.Store.RelayTokens()
	if err != nil {
		return
	}
	limit, _ := mb.fleet.LimitFor(mb.Client)
	for _, tok := range tokens {
		if mb.Context.Err() != nil {
			return
		}
		if tok.RelayOrigin != mb.Client.Origin() {
			continue
		}
		_, attempt := mb.admitSender(tok.DeviceID, limit, &tok)
		if attempt == nil {
			continue
		}
		select {
		case <-mb.Context.Done():
			return
		case <-attempt.done:
		case <-time.After(5 * time.Second):
		}
	}
}

func (f *Fleet) Profile(peerID string, multi bool) (plugin.RelayProfile, bool, error) {
	if f == nil {
		return plugin.RelayProfile{}, false, nil
	}
	ctx, cancel := context.WithTimeout(f.Primary.Context, 8*time.Second)
	defer cancel()
	mb := f.Primary
	recommended, trusted, official := f.Directory(ctx, true)
	if official {
		origin := relayclient.DefaultURL
		if multi {
			origin = f.preferred(recommended, trusted)
		}
		if relayclient.ValidateOfficialPeerOrigin(origin, trusted) != nil || !f.ensure(ctx, origin) {
			return plugin.RelayProfile{}, false, nil
		}
		mb = f.endpoint(origin, true)
		if mb == nil {
			return plugin.RelayProfile{}, false, nil
		}
	}
	limit, _ := f.LimitFor(mb.Client)
	if err := ctx.Err(); err != nil {
		return plugin.RelayProfile{}, false, err
	}
	tok, attempt := mb.admitSender(peerID, limit, nil)
	if tok.DeliveryToken == "" {
		return plugin.RelayProfile{}, false, nil
	}
	if err := mb.waitRegistration(ctx, attempt); err != nil {
		return plugin.RelayProfile{}, false, err
	}
	origin := mb.Client.Origin()
	current, err := f.cfg.Routes.Store.RelayToken(peerID, origin)
	if err != nil || current.TokenHash != tok.TokenHash {
		return plugin.RelayProfile{}, false, nil
	}
	if official && f.cfg.Routes.Store.RememberOfficialRelayMailbox(origin) != nil {
		return plugin.RelayProfile{}, false, nil
	}
	profile := plugin.RelayProfile{
		RelayOrigin: origin, MailboxID: mb.ID, DeliveryToken: tok.DeliveryToken,
		MaxBytes: limit, Epoch: tok.Epoch,
	}
	if multi {
		profile.Signature = base64.RawURLEncoding.EncodeToString(f.cfg.Owner.SignRelayProfile(profilePayload(peerID, profile)))
	}
	return profile, true, nil
}

func (mb *Mailbox) cancelRegistration(hash string) *senderRegistration {
	mb.fleet.mu.Lock()
	defer mb.fleet.mu.Unlock()
	attempt := mb.registrations[hash]
	delete(mb.registrations, hash)
	if attempt == nil || attempt.cancel == nil {
		return nil
	}
	attempt.cancel()
	return attempt
}

func (r *Routes) Revoke(f *Fleet, peerID string) {
	r.mu.Lock()
	r.withdrawLocked(peerID)
	tokens, err := r.Store.DeleteRelayTokens(peerID)
	r.mu.Unlock()
	if err != nil || len(tokens) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), CleanupTimeout)
	defer cancel()
	var cleanup sync.WaitGroup
	for _, tok := range tokens {
		mb := f.Mailbox(tok.RelayOrigin)
		if mb == nil {
			continue
		}
		attempt := mb.cancelRegistration(tok.TokenHash)
		revoke := func() {
			_ = mb.Client.RevokeSender(ctx, f.cfg.Owner, mb.ID, tok.TokenHash)
		}
		cleanup.Go(revoke)
		if attempt == nil {
			continue
		}
		cleanup.Go(func() {
			select {
			case <-ctx.Done():
			case <-attempt.done:
				if attempt.lateSuccess && ctx.Err() == nil {
					revoke()
				}
			}
		})
	}
	cleanup.Wait()
}
