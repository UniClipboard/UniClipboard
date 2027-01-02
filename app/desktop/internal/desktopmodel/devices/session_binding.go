package devices

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	LocalID, LocalName string
	Refreshing         bool
	RefreshingID       string
}

type Session struct {
	*SessionState
	SessionActions
	Pairing   Pairing
	Discovery Discovery
}

type SessionActions interface {
	Review(id string) desktopmodel.DeviceReview
	Decide(shown desktopmodel.DeviceReview, choice desktopmodel.PairingChoice, nearby bool) Write
	RearmLAN(id string, revision int64) Write
	Begin(request Write) func(context.Context) func() error
	Rename(id string, revision int64, name string) Write
	EditBinding(id string, revision int64, enabled *bool, policy *engineapi.BindingSyncPolicy) Write
	EditPolicies(changes []PolicyEdit) Write
	SetAll(id string, enabled bool) Write
	RenameChannel(id string, revision int64, name string) Write
	EnableChannel(id string, revision int64, enabled bool) Write
	AutoApply(id string, revision int64, enabled bool) Write
	Reconnect(id string, revision int64) Write
	Unpair(id string) Write
	RemoveBinding(deviceID, id string) Write
	RemoveChannel(id string) Write
	IgnoreCandidate(id string) func(context.Context) error
	Sheet() Sheet
	OpenPairing(preferred string, available []string)
	Inline(task, targetID string) string
	Invite(kind InputKind) Write
	Peers() []desktopmodel.Peer
	Channels() []desktopmodel.ExternalChannel
	Reviews() []desktopmodel.DeviceReview
	Peer(id string) (desktopmodel.Peer, bool)
	BindingOwner(id string) string
	Refresh(ctx context.Context, id string, post func(func()), done func(error))
}
