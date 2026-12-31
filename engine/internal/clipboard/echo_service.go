package clipboard

import (
	"crypto/sha256"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/internal/store"
)

func trustedClipboardPeer(d store.Device) bool {
	return d.Trust == store.TrustTrusted
}

func (s *PeerState) TrustedRevision(peer string) (int64, bool) {
	d, err := s.st.Device(peer)
	return d.Revision, err == nil && trustedClipboardPeer(d)
}

// EchoFromPeer computes the echo-suppression fingerprint for a remote receive.
func (s *PeerState) EchoFromPeer(c *content.Object, peer api.DeviceID, ephemeral bool) Receipt {
	if ephemeral || peer == "" {
		return Receipt{}
	}
	r := textFingerprint(c)
	if !r.valid {
		return Receipt{}
	}
	revision, ok := s.TrustedRevision(string(peer))
	if !ok {
		return Receipt{}
	}
	r.peer, r.revision = string(peer), revision
	return r
}

// Both sides already computed this key while persisting immutable content.
// Deferred files and unverified payloads cannot supply a key.
func binaryFingerprint(it *store.HistoryItem) Receipt {
	if (it.Kind != "image" && it.Kind != "files") || len(it.ContentKey) != sha256.Size {
		return Receipt{}
	}
	return Receipt{valid: true, key: fingerprint{binary: true, exact: [sha256.Size]byte(it.ContentKey)}}
}

func (r *Receipt) BindBinary(it *store.HistoryItem, peer api.DeviceID, backend api.PluginID, revision uint64) {
	if r.valid {
		return
	}
	if b := binaryFingerprint(it); b.valid {
		b.peer, b.backend, b.bindingRevision = string(peer), backend, revision
		*r = b
	}
}

func (s *PeerState) trustedReceipt(r *Receipt) bool {
	if r.backend != "" {
		b, revision, ok := devices.TrustedBinding(s.st, r.peer, string(r.backend))
		return ok && b.SyncEnabled && revision == r.bindingRevision
	}
	revision, trusted := s.TrustedRevision(r.peer)
	return trusted && revision == r.revision
}

// Staging can finish after another observation or receipt. A superseded
// observation cannot claim a receipt, nor can one that arrived later match.
func (s *Service) handoffMatcher(record *Record) func(*store.HistoryItem) bool {
	at := time.Now()
	return func(it *store.HistoryItem) bool {
		local := binaryFingerprint(it)
		if !local.valid {
			return false
		}
		local.committedAt = at
		s.rt.Lock()
		defer s.rt.Unlock()
		if s.state.latest != record || s.matchingPeerLocked(local, record.pending.copyID != "") == nil {
			return false
		}
		record.local, record.capture = local, &Capture{}
		s.state.claimReceipts(record)
		return true
	}
}
