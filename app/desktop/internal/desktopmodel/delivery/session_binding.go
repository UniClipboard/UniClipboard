package delivery

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
)

type Session interface {
	Request()
	Deadline() time.Time
	Recover()
	Update()
	Record(id string, stored []localdata.HistoryTargetSync) (Record, bool)
	Transfer(id string) Transfer
	Sending() bool
	Retrying(item string, visible engineapi.RequestID) bool
	Send(peers []desktopmodel.Peer, id, target string, done func(Result))
	Retry(peers []desktopmodel.Peer, id, target, item string, stored []localdata.HistoryTargetSync, done func(Result))
	Cancel()
	SendFromPanel(peers []desktopmodel.Peer, id, target string, post func(context.Context, func()), done func(cuemodel.SendNotice, bool)) bool
	OwnsSend(id string) bool
	DetachPanel()
}
