package usecase

import (
	"context"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
)

// The peer backend supplies authority and the existing receive pipeline.
// Connections, pending replies and transfers belong to the transport.
type lanCoordinator struct {
	*peerProcBackend
	bridge *lan.Transport
}

func newLANCoordinator(b *peerProcBackend, bridge lan.Bridge) *lanCoordinator {
	l := &lanCoordinator{peerProcBackend: b}
	l.bridge = lan.New(bridge, l, l, l.admitWork, &b.e.lifetime.Workers)
	return l
}

func (l *lanCoordinator) admitWork(lifetime context.Context) (context.Context, context.CancelFunc) {
	e := l.e
	if !e.lifetime.AdmitWorkers(1) {
		return nil, nil
	}
	e.lifetime.Lock()
	runtime := e.lifetime.Transfers()
	e.lifetime.Unlock()
	if runtime == nil {
		e.lifetime.Workers.Done()
		return nil, nil
	}
	return submissionContext(runtime, lifetime)
}

func (e *Node) stopLANBinding(backend, peer string, inboundOnly, revoked bool) {
	for _, b := range e.peerProcs {
		if b.lan != nil && string(b.id) == backend {
			b.lan.bridge.StopPeer(peer, inboundOnly, revoked)
		}
	}
}

func (e *Node) lanEnabledLocked() bool {
	settings := e.settings.Sync
	return e.lifetime.Phase() == LifecycleRunning && e.lifetime.NetworkUp() && settings.Enabled && settings.LanDirect.Enabled
}

func (e *Node) reconcileLAN(networkChanged bool) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	enabled := e.lanEnabledLocked()
	for _, b := range e.peerProcs {
		if b.lan != nil {
			b.lan.bridge.Reconcile(enabled, networkChanged)
		}
	}
}

func (l *lanCoordinator) Sessions() map[string]string {
	sessions := make(map[string]string)
	for _, s := range l.LiveTargets() {
		sessions[s.Peer] = s.Connection
	}
	return sessions
}

func (l *lanCoordinator) Introduction(peer, session string, revision uint64) string {
	if s, _ := l.Snapshot(session); s.Connection != "" && s.Peer == peer && s.Trust == revision {
		return s.Binding
	}
	return ""
}

func (l *lanCoordinator) Trusted(peer string) (lan.Binding, bool) {
	binding, revision, ok := l.TrustedBinding(peer)
	return lan.Binding{ID: binding.ID, Revision: revision}, ok && binding.SyncEnabled
}

func (l *lanCoordinator) FilePolicy(peer string, inbound bool) lan.Failure {
	l.e.lifetime.Lock()
	defer l.e.lifetime.Unlock()
	return l.filePolicyLocked(peer, inbound)
}

func (l *lanCoordinator) filePolicyLocked(peer string, inbound bool) lan.Failure {
	if !l.e.lanEnabledLocked() {
		return lan.SyncDisabled
	}
	b, err := l.e.st.InstanceBinding(peer, string(l.id))
	if err != nil || !b.SyncEnabled {
		return lan.SyncDisabled
	}
	rules := syncpolicy.Rules(l.e.policyLocked(l.id))
	if inbound {
		rules = rules.Restrict(syncpolicy.Receive, b.Policy)
	}
	if !rules.Files {
		return lan.FilesDisabled
	}
	return ""
}
