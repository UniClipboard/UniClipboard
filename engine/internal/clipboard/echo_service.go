package clipboard

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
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
