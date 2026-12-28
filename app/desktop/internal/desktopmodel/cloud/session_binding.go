package cloud

import (
	"context"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	Operation      Operation
	BusySince      time.Time
	Failed         Operation
	Err            error
	Usage          Usage
	UsageLoading   bool
	UsageFailed    bool
	UsageFetchedAt time.Time
}

type Session struct {
	*SessionState
	SessionActions
}

type SessionActions interface {
	OfficialReady(relay model.Relay) bool
	Toggle(relay *model.Relay, enabled bool) Operation
	ChangeOrigin(relay *model.Relay, draft string) error
	AccessKey(raw string) (model.Edit, KeyIssue)
	Busy() bool
	SignedIn() bool
	ReauthRequired() bool
	Label() string
	HasCredential() bool
	ActiveCredential() bool
	Cancel()
	Start(parent context.Context, host Host, op Operation)
	UsageLoaded() bool
	StopUsage()
	Observe(parent context.Context, host Host, refresh bool)
	UsageURL() string
	Quota() Quota
	Indicator(relay model.Relay) Level
}
