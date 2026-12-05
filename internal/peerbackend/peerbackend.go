// Package peerbackend holds the small types the engine's peer-session path
// shares: what a verified device looks like, what a receive admission is, and
// the sentinel errors pairing classifies. Backends themselves are plugins
// (plugin.PeerBackend); this package defines no backend interface.
package peerbackend

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/internal/clip"
)

// Standing is what the engine says about a verified device.
type Standing struct {
	DeviceID string
	Name     string // the user's name for it, else what it reports
	// Allowed: the device is trusted and its path through this backend is
	// authorized. Only allowed devices get a session.
	Allowed bool
	// SyncEnabled: the path may carry clips now (the user can pause it
	// without dropping the session).
	SyncEnabled bool
}

// Verified is a device that proved its identity on a connection.
type Verified struct {
	PublicKey []byte
	Name      string // self-reported; never evidence of anything
	Addr      string // its address as reported or dialed; a secret
	Context   []byte // the transport's context binding for Addr, empty if Addr is unusable
	Ticket    bool   // it proved it holds a live pairing ticket (grants nothing)
}

// Admission is the receiver's acceptance of one clip.
type Admission struct {
	// These are set only for a negotiated shared delivery.
	Complete      func(snap clip.Snapshot, dir string) string
	SharedContext context.Context
	MarkDiscard   func() bool
	Discard       func()
	Inbox         string
	Done          func(snap clip.Snapshot, dir string, ok bool)
	Fail          func(err error)
}

// Sentinel errors, so that callers can classify failures without matching text.
var (
	ErrNotRunning = errors.New("engine is not running")
	ErrSelf       = errors.New("that is this device itself")
	// ErrBadAddress means a transport rejected the text as an address.
	ErrBadAddress = errors.New("not a valid peer address")
	ErrProtocol   = errors.New("peer speaks another protocol version")
	// ErrIdentity: the device behind the address is not the one expected.
	ErrIdentity = errors.New("address belongs to a different device")
	// ErrBadProof: the peer could not prove the identity it claimed.
	ErrBadProof = errors.New("the device could not prove its identity")
	// ErrSessionClosed is the failure of a clip whose connection ended before
	// or while it was sent.
	ErrSessionClosed = errors.New("connection closed")
)

type relaySessionKey struct{}

// WithRelaySession binds Relay frames to the session that registered the
// delivery's ACK waiters.
func WithRelaySession(ctx context.Context, done <-chan struct{}) context.Context {
	return context.WithValue(ctx, relaySessionKey{}, done)
}

func RelaySessionEnd(ctx context.Context) <-chan struct{} {
	done, _ := ctx.Value(relaySessionKey{}).(<-chan struct{})
	return done
}
