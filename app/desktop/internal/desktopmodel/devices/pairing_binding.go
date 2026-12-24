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
	// One capability snapshot feeds the pairing controls, plugin icons and restart notice.
	Channels                       []desktopmodel.SyncChannel
	RestartPending                 bool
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
	UpdateChannels(saved *form.Snapshot, backends []localdata.SyncBackendInfo, plugins []localdata.PluginInfo)
	Close()
	ResetInvitation()
	Deadline(visible, ticket bool) time.Time
	Due(visible, ticket bool, now time.Time) InputKind
	ChangeBackend(id string, inviting bool) func(context.Context) func()
	Cancel() func(context.Context) func()
	Connect(input, candidateBackend string) Write
}

func (p *PairingState) Channel(id string) *desktopmodel.SyncChannel {
	for i := range p.Channels {
		if p.Channels[i].ID == id {
			return &p.Channels[i]
		}
	}
	return nil
}
