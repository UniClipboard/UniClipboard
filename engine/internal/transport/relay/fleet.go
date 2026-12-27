package relay

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

// Config describes one connection lifetime. An explicit URL disables discovery.
type Config struct {
	Observer       syncdiag.RelayObserver
	URL, AccessKey string
	Limit          int64
	Auth           api.RelayAuthProvider
	Client         *relayclient.Client
	Configure      func(*relayclient.Config)
	Owner          *identity.Identity
	Routes         *Routes
	Receiver       Receiver
	PushProfiles   func()
	Log            *slog.Logger
}

func (c Config) quality(origin string) syncdiag.Relay {
	return syncdiag.Relay{Observer: c.Observer, Node: relayclient.Node(origin, strings.TrimSpace(c.URL) == "")}
}

func (f *Fleet) Quality(origin string) syncdiag.Relay {
	if f == nil {
		return syncdiag.Relay{}
	}
	return f.cfg.quality(origin)
}

func (f *Fleet) ensure(ctx context.Context, origin string) bool {
	span := f.Quality(origin).Start()
	_, admitted := f.official.AccessKey(origin)
	ok := f.official.EnsureRelayOrigin(ctx, origin)
	result := "auth"
	if ok {
		result = "succeeded"
		if !admitted {
			f.wakeOrigin(origin)
		}
	} else if ctx.Err() != nil {
		result = relayclient.Result(ctx.Err())
	}
	span.End("credential", result, 0)
	return ok
}

// AuthWait lets one outbound delivery stop waiting for host credentials.
// Only credential preparation and refresh after a definite 401 may use it.
type AuthWait func(ctx context.Context, rejected bool, authorize func(context.Context) bool) bool

type authWaitKey struct{}

func WithAuthWait(ctx context.Context, wait AuthWait) context.Context {
	if wait == nil {
		return ctx
	}
	return context.WithValue(ctx, authWaitKey{}, wait)
}

func (c Config) dial(origin, key string) (*relayclient.Client, error) {
	cfg := relayclient.Config{BaseURL: origin, Logger: c.Log, AccessKey: key,
		SelfHosted: strings.TrimSpace(c.URL) != "" && origin != relayclient.DefaultURL,
	}
	if auth := c.Auth; auth != nil {
		cfg.AccessKey = ""
		cfg.AccessKeyProvider = func() (string, bool) { return auth.AccessKey(origin) }
		cfg.OnAuthFailure = func(ctx context.Context, rejected string) bool {
			if wait, ok := ctx.Value(authWaitKey{}).(AuthWait); ok {
				return wait(ctx, true, func(ctx context.Context) bool { return auth.OnUnauthorized(ctx, origin, rejected) })
			}
			return auth.OnUnauthorized(ctx, origin, rejected)
		}
	}
	if c.Configure != nil {
		c.Configure(&cfg)
	}
	cfg.Quality = c.quality(origin)
	return relayclient.New(cfg)
}

// Fleet owns one origin-bound client per destination. Only local mailboxes
// start a subscription. An outbound route alone must never trigger a listing.
type Fleet struct {
	cfg      Config
	official api.OfficialRelayAuthProvider
	Primary  *Mailbox
	wake     chan struct{}
	wg       sync.WaitGroup

	mu             sync.Mutex
	origins        map[string]*Mailbox
	scans          scans
	profileTimer   *time.Timer
	profileRetryAt time.Time
}

// Connect returns the current fleet when only the advertised limit changes.
// A new fleet stays idle until Start, so the owner can drain the previous run.
func Connect(ctx context.Context, cfg Config, current *Fleet) (*Fleet, bool, error) {
	target := strings.TrimSpace(cfg.URL)
	var official api.OfficialRelayAuthProvider
	cli := cfg.Client
	if target == "" && cli == nil {
		official, _ = cfg.Auth.(api.OfficialRelayAuthProvider)
		target = relayclient.DefaultURL
	}
	if cli != nil && target == "" {
		target = cli.Origin()
	}
	origin, err := relaycrypto.NormalizeRelayOrigin(target)
	if err != nil {
		return nil, false, err
	}
	if current != nil && current.Primary.Client.Origin() == origin &&
		current.cfg.AccessKey == cfg.AccessKey && (current.official != nil) == (official != nil) {
		changed := current.updateLimit(cfg.Limit)
		return current, changed, nil
	}
	if cli == nil || target != cli.Origin() {
		cli, err = cfg.dial(origin, cfg.AccessKey)
		if err != nil {
			return nil, false, err
		}
	}
	id, err := relaycrypto.DeriveMailboxID(cli.Origin(), cfg.Owner.Public())
	if err != nil {
		return nil, false, err
	}
	f := &Fleet{cfg: cfg, official: official, wake: make(chan struct{}, 1)}
	f.scans.wake = make(chan Trigger, 1)
	f.Primary = &Mailbox{Client: cli, fleet: f}
	f.origins = map[string]*Mailbox{cli.Origin(): f.Primary}
	f.Primary.listen(ctx, id)
	return f, true, nil
}

func (f *Fleet) updateLimit(limit int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cfg.Limit == limit {
		return false
	}
	f.cfg.Limit = limit
	for _, mb := range f.origins {
		for _, attempt := range mb.registrations {
			if attempt.cancel != nil {
				attempt.cancel()
			}
		}
		clear(mb.registrations)
	}
	return true
}

func (f *Fleet) LimitFor(cli *relayclient.Client) (int64, bool) {
	if f == nil {
		return 0, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	mb := f.origins[cli.Origin()]
	return f.cfg.Limit, mb != nil && mb.Client == cli
}

func (f *Fleet) Start(onDirectory func([]string, bool)) {
	f.wg.Go(f.Primary.subscribe)
	if f.official == nil {
		f.wg.Go(f.scan)
		return
	}
	f.wg.Go(func() { f.discover(onDirectory) })
}

func (f *Fleet) Close() {
	f.mu.Lock()
	f.Primary.cancel()
	f.mu.Unlock()
	f.wg.Wait()
	f.cfg.Routes.mu.Lock()
	clear(f.cfg.Routes.pending)
	f.cfg.Routes.mu.Unlock()
}

func (f *Fleet) Mailbox(origin string) *Mailbox {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if mb := f.origins[origin]; mb != nil && mb.Context != nil {
		return mb
	}
	return nil
}

func (f *Fleet) endpoint(origin string, listen bool) *Mailbox {
	f.mu.Lock()
	defer f.mu.Unlock()
	ctx := f.Primary.Context
	if ctx.Err() != nil {
		return nil
	}
	mb := f.origins[origin]
	if mb == nil {
		cli, err := f.cfg.dial(origin, "")
		if err != nil {
			return nil
		}
		mb = &Mailbox{Client: cli, fleet: f}
		f.origins[origin] = mb
	}
	if listen && mb.Context == nil {
		id, err := relaycrypto.DeriveMailboxID(origin, f.cfg.Owner.Public())
		if err != nil {
			return nil
		}
		mb.listen(ctx, id)
		f.wg.Go(mb.subscribe)
	}
	return mb
}

func (f *Fleet) Directory(ctx context.Context, refresh bool) (string, []string, bool) {
	if f == nil || f.official == nil {
		return "", nil, false
	}
	if !refresh {
		return f.official.RelayDirectory(ctx, false)
	}
	span := f.Quality("").Start()
	origin, trusted, ok := f.official.RelayDirectory(ctx, true)
	result := "succeeded"
	if ctx.Err() != nil {
		result = relayclient.Result(ctx.Err())
	} else if !ok || len(trusted) == 0 {
		result = "failed"
	}
	span.End("directory", result, 0)
	return origin, trusted, ok
}

func (f *Fleet) preferred(recommended string, trusted []string) string {
	f.mu.Lock()
	mb := f.origins[recommended]
	healthy := mb == nil || !time.Now().Before(mb.unhealthyUntil)
	f.mu.Unlock()
	if healthy && relayclient.ValidateOfficialPeerOrigin(recommended, trusted) == nil {
		return recommended
	}
	if slices.Contains(trusted, relayclient.DefaultURL) {
		return relayclient.DefaultURL
	}
	return ""
}

func (f *Fleet) discover(onDirectory func([]string, bool)) {
	ctx := f.Primary.Context
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	var previous string
	var known []string
	for initial := true; ctx.Err() == nil; initial = false {
		query, cancel := context.WithTimeout(ctx, 8*time.Second)
		recommended, trusted, official := f.Directory(query, true)
		preferred := f.preferred(recommended, trusted)
		if official {
			f.reconcile(query, preferred, trusted)
		}
		promoted := f.promote(trusted)
		cancel()
		changed := preferred != previous || !slices.Equal(trusted, known)
		previous, known = preferred, trusted
		if initial {
			// A single initial selection includes all remembered mailboxes.
			f.wg.Go(f.scan)
		}
		onDirectory(promoted, changed)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-f.wake:
		}
	}
}

func (f *Fleet) reconcile(ctx context.Context, preferred string, trusted []string) {
	mailboxes, err := f.cfg.Routes.Store.OfficialRelayMailboxes()
	if err != nil {
		return
	}
	if preferred != "" {
		mailboxes[preferred] = 0
	}
	for origin, deadline := range mailboxes {
		f.reconcileOrigin(ctx, origin, deadline, trusted)
	}
}

func (f *Fleet) reconcileOrigin(ctx context.Context, origin string, deadline int64, trusted []string) {
	allowed := relayclient.ValidateOfficialPeerOrigin(origin, trusted) == nil
	switch {
	case allowed && deadline != 0:
		_ = f.cfg.Routes.Store.RememberOfficialRelayMailbox(origin)
	case !allowed && trusted != nil && deadline == 0:
		var err error
		deadline, err = f.cfg.Routes.Store.RelayMailboxDrain(origin, time.Now().Add(relaycrypto.MaxTTL).UnixMilli())
		if err != nil {
			return
		}
	}
	if !allowed && deadline != 0 && time.Now().UnixMilli() >= deadline {
		f.mu.Lock()
		if mb := f.origins[origin]; mb != nil && mb != f.Primary {
			delete(f.origins, origin)
			if mb.cancel != nil {
				mb.cancel()
			}
		}
		f.mu.Unlock()
		return
	}
	if allowed {
		f.ensure(ctx, origin)
	} else if deadline != 0 && trusted != nil {
		_, admitted := f.official.AccessKey(origin)
		f.official.EnsureDrainingRelayOrigin(ctx, origin)
		if _, usable := f.official.AccessKey(origin); !admitted && usable {
			f.wakeOrigin(origin)
		}
	}
	if _, usable := f.official.AccessKey(origin); usable && ctx.Err() == nil {
		f.endpoint(origin, true)
	}
}

func (f *Fleet) ForEnvelope(env relaycrypto.Envelope) *Mailbox {
	if f == nil {
		return nil
	}
	mailboxes := f.listening()
	if len(mailboxes) == 1 {
		return mailboxes[0]
	}
	device, trusted := f.cfg.Routes.trusted(env.SenderID)
	if !trusted {
		return nil
	}
	for _, mb := range mailboxes {
		if _, err := mb.Client.VerifyEnvelope(env, f.cfg.Owner.DeviceID(), device.PublicKey, time.Now()); err == nil {
			return mb
		}
	}
	return nil
}
