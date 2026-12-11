package engine

import (
	"context"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/store"
)

// relayMailboxControl owns clients, subscriptions, and delivery profiles.
// The coordinator lock guards its fields. Profile persistence acquires
// profileMu first to serialize pending promotion and withdrawal.
type relayMailboxControl struct {
	profileMu       sync.Mutex
	active          bool
	origin          string
	accessKey       string
	maxBytes        int64
	client          *relayclient.Client
	mailboxID       string
	fleetEnabled    bool
	cancel          context.CancelFunc
	runCtx          context.Context
	clients         map[string]*relayclient.Client
	mailboxes       map[string]*relayMailbox
	unhealthy       map[string]time.Time
	fleetWake       chan struct{}
	pendingProfiles map[string]store.RelayRoute
	registered      map[string]bool // origin + ":" + tokenHash
}

// relayReceiveState owns assembly membership, cached outcomes, and scans.
// Its operations run with the coordinator lock held, unless explicitly noted.
type relayReceiveState struct {
	assemblies        map[string]*relayAssembly
	completed         map[string]relayAssemblyOutcome
	scanAfterAssembly string
	scanWake          chan struct{}
	scanTrigger       string
	deferred          map[string]time.Time
}

func (c *relayMailboxControl) matches(origin, accessKey string, fleet bool) bool {
	return c.active && c.client != nil && c.origin == origin && c.accessKey == accessKey && c.fleetEnabled == fleet
}

func (c *relayMailboxControl) updateLimit(maxBytes int64) bool {
	if c.maxBytes == maxBytes {
		return false
	}
	c.maxBytes = maxBytes
	clear(c.registered)
	return true
}

func (c *relayMailboxControl) quiesce() context.CancelFunc {
	cancel := c.cancel
	c.active, c.cancel = false, nil
	return cancel
}

func (c *relayMailboxControl) start(
	ctx context.Context, cancel context.CancelFunc, cli *relayclient.Client, mailboxID, accessKey string, maxBytes int64, fleet bool,
) {
	origin := cli.Origin()
	c.active = true
	c.origin, c.accessKey, c.maxBytes = origin, accessKey, maxBytes
	c.client, c.mailboxID = cli, mailboxID
	c.cancel, c.runCtx = cancel, ctx
	c.clients = map[string]*relayclient.Client{origin: cli}
	c.mailboxes = make(map[string]*relayMailbox)
	c.unhealthy = make(map[string]time.Time)
	c.pendingProfiles = make(map[string]store.RelayRoute)
	c.fleetEnabled = fleet
	c.registered = map[string]bool{}
}

func (c *relayMailboxControl) stop() context.CancelFunc {
	cancel := c.quiesce()
	c.client = nil
	c.origin, c.mailboxID = "", ""
	c.clients, c.mailboxes, c.pendingProfiles = nil, nil, nil
	return cancel
}

func (s *relayReceiveState) resetScan() {
	s.deferred = map[string]time.Time{}
	s.scanAfterAssembly = ""
	s.scanWake = make(chan struct{}, 1)
	s.scanTrigger = ""
}

func (s *relayReceiveState) assemblyCancels(senderID string) []context.CancelFunc {
	var cancels []context.CancelFunc
	for _, a := range s.assemblies {
		if (senderID == "" || a.senderID == senderID) && a.cancel != nil {
			cancels = append(cancels, a.cancel)
		}
	}
	return cancels
}

func (s *relayReceiveState) attachAssembly(key string, asm *relayAssembly) {
	s.assemblies[key] = asm
}

func (s *relayReceiveState) detachAssembly(key string, asm *relayAssembly, result relayAssemblyResult, announced bool) string {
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
	s.deferAssembly(key, until)
	delete(s.assemblies, key)
	trigger := s.scanAfterAssembly
	s.scanAfterAssembly = ""
	return trigger
}

func (s *relayReceiveState) deferAssembly(key string, until time.Time) {
	if len(s.deferred) >= maxCompletedAssemblies {
		var earliest string
		for k, deadline := range s.deferred {
			if earliest == "" || deadline.Before(s.deferred[earliest]) {
				earliest = k
			}
		}
		delete(s.deferred, earliest)
	}
	s.deferred[key] = until
}

func (s *relayReceiveState) recordOutcome(env relaycrypto.Envelope, result relayAssemblyResult) {
	key := asmKey(env.SenderID, env.TransferID)
	s.completed[key] = relayAssemblyOutcome{signature: env.Sig, expiresMs: env.ExpiresMs, result: result}
	if len(s.completed) > maxCompletedAssemblies {
		var oldestKey string
		var oldestExpiry int64
		for k, outcome := range s.completed {
			if oldestKey == "" || outcome.expiresMs < oldestExpiry {
				oldestKey, oldestExpiry = k, outcome.expiresMs
			}
		}
		if oldestKey != "" {
			delete(s.completed, oldestKey)
		}
	}
}

func (s *relayReceiveState) requestScan(trigger string) {
	if s.scanTrigger == "" || trigger == "manual" {
		s.scanTrigger = trigger
	}
	select {
	case s.scanWake <- struct{}{}:
	default:
	}
}

func (s *relayReceiveState) takeScan() string {
	trigger := s.scanTrigger
	s.scanTrigger = ""
	return trigger
}

func (s *relayReceiveState) deferScan(trigger string) {
	if s.scanAfterAssembly == "" || trigger == "manual" {
		s.scanAfterAssembly = trigger
	}
}

const maxOnlineRelaySends = 4

// acquireOnlineSend admits one online hedge or continuation and keeps its
// content alive until releaseOnlineSend. The coordinator owns the slot.
func (r *relayCoordinator) acquireOnlineSend(c *contentObj) bool {
	r.onlineMu.Lock()
	defer r.onlineMu.Unlock()
	if r.onlineSends >= maxOnlineRelaySends {
		return false
	}
	r.onlineSends++
	r.content.retain(c)
	return true
}

func (r *relayCoordinator) releaseOnlineSend(c *contentObj) {
	r.content.unref(c)
	r.onlineMu.Lock()
	r.onlineSends--
	r.onlineMu.Unlock()
}
