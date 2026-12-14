package devices

import (
	"time"

	"github.com/uniclipboard/unic/internal/store"
)

// The trust revision binds a session to both the peer and the local binding.
// Pausing sync does not revoke trust.
func Revision(peer store.Device, binding store.Binding) uint64 {
	return uint64(peer.Revision + binding.AuthRevision)
}

func Authorized(peer store.Device, binding store.Binding) bool {
	return peer.Trust == store.TrustTrusted && binding.State == store.BindingAuthorized
}

// Re-read authority at each trust boundary, including in-flight work.
func TrustedBinding(st *store.Store, peer, instance string) (store.Binding, uint64, bool) {
	d, err := st.Device(peer)
	if err != nil || d.Trust != store.TrustTrusted {
		return store.Binding{}, 0, false
	}
	b, err := st.InstanceBinding(peer, instance)
	if err != nil || !Authorized(d, b) {
		return store.Binding{}, 0, false
	}
	return b, Revision(d, b), true
}

const (
	VouchTTL    = 7 * 24 * time.Hour
	RequestTTL  = 24 * time.Hour
	PairTimeout = 45 * time.Second
)

// The store returns the newest vouch first per device and backend.
func CandidateAddress(rows []store.Candidate, device, instance string) []byte {
	for _, r := range rows {
		if r.DeviceID == device && r.InstanceID == instance {
			return r.Address
		}
	}
	return nil
}

type retry struct {
	next  time.Time
	delay time.Duration
}

// Retries holds one in-memory backoff per requested device. The durable
// request, not the timer, determines whether dialing is still allowed.
type Retries map[string]retry

func (r *Retries) Take(device string, now time.Time) bool {
	w := (*r)[device]
	if now.Before(w.next) {
		return false
	}
	if *r == nil {
		*r = make(Retries)
	}
	delay := max(time.Minute, w.delay)
	(*r)[device] = retry{next: now.Add(delay), delay: min(2*delay, 15*time.Minute)}
	return true
}
