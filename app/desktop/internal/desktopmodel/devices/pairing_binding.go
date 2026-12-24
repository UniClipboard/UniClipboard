package devices

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/localdata"
)

// PairingState is borrowed read-only on the serial owner.
type PairingState struct {
	Backend                        string
	Join                           *Join
	Code                           string
	Expires                        time.Time
	Ticket                         string
	CodeAttempted, TicketAttempted bool
}

type Pairing struct {
	*PairingState
	PairingActions
}

type PairingActions interface {
	SyncChannels(saved *form.Snapshot, backends []localdata.SyncBackendInfo, plugins []localdata.PluginInfo) ([]desktopmodel.SyncChannel, bool)
	Close()
	ResetInvitation()
	Deadline(visible, ticket bool) time.Time
	Due(visible, ticket bool, now time.Time) InputKind
	ChangeBackend(id string, inviting bool) func(context.Context) func()
	Cancel() func(context.Context) func()
	Connect(input, candidateBackend string) Write
}
