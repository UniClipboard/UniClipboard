package devices

import (
	"errors"

	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
)

// maxPendingDevices bounds the devices that proved an identity but that nobody
// approved. Anyone who can reach this device can make one, so the list is capped.
const maxPendingDevices = 64

var errTooManyPending = errors.New("too many unapproved devices")

func checkPendingDeviceLimit(st *store.Store) error {
	ds, err := st.Devices()
	if err != nil {
		return err
	}
	n := 0
	for _, d := range ds {
		if d.Trust == store.TrustPending {
			n++
		}
	}
	if n >= maxPendingDevices {
		return errTooManyPending
	}
	return nil
}

// recordPeer stores a device whose key a backend proved, and its path on the
// given instance. Nothing becomes trusted: a new device and its binding start
// pending, a revoked one goes back to pending.
func (auth *Authority[C]) recordPeer(id string, v peerbackend.Verified) (store.Device, store.Binding, error) {
	instance := auth.Instance
	prev, perr := auth.Store.Device(id)
	known := perr == nil
	if perr != nil && !errors.Is(perr, store.ErrDeviceNotFound) {
		return store.Device{}, store.Binding{}, perr
	}
	if !known || prev.Trust == store.TrustRevoked {
		if err := checkPendingDeviceLimit(auth.Store); err != nil {
			return store.Device{}, store.Binding{}, err
		}
	}
	name := v.Name
	if len(name) > 64 {
		name = ""
	}
	d, err := auth.Store.AddDevice(id, v.PublicKey, name)
	if err != nil {
		return store.Device{}, store.Binding{}, err
	}
	changed := !known || d.Revision != prev.Revision
	pb, pberr := auth.Store.InstanceBinding(id, instance)
	b, err := auth.Store.AddBinding(identifier(16), id, instance, v.Context)
	if err != nil {
		return store.Device{}, store.Binding{}, err
	}
	changed = changed || pberr != nil || pb.Revision != b.Revision
	endpoint := b.Endpoint
	if v.Addr != "" {
		endpoint = []byte(v.Addr)
	}
	ticket := b.Ticket || v.Ticket
	if string(endpoint) != string(b.Endpoint) || ticket != b.Ticket {
		if err := auth.Store.SetBindingEndpoint(b.ID, endpoint, ticket); err != nil {
			return store.Device{}, store.Binding{}, err
		}
		changed = changed || ticket != b.Ticket
	}
	if changed {
		auth.Changed(id)
	}
	b.Endpoint, b.Ticket = endpoint, ticket
	if known && prev.Trust == store.TrustRevoked {
		auth.Refresh()
	}
	return d, b, nil
}

// Allowed: trusted device with an authorized binding on that backend instance.
func Allowed(st *store.Store, instance, id string) (bool, error) {
	d, err := st.Device(id)
	if errors.Is(err, store.ErrDeviceNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	b, err := st.InstanceBinding(id, instance)
	if errors.Is(err, store.ErrBindingNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return Authorized(d, b), nil
}
