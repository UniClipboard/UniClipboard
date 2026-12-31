package panel

import "context"

// PanelKey is one key press routed to a panel that does not hold keyboard focus.
// Name is a command such as "enter". Text holds typed characters.
type PanelKey struct {
	Name, Text string
	Shift      bool
}

// Quick Panel placement modes.
const (
	PositionCenter = "center"
	PositionCursor = "cursor"
	PositionCaret  = "caret"
)

// System exposes the outcome of a native action for this opening.
// Process identity and the captured foreground window stay in the host.
type System interface {
	Open()
	IsBusy() bool
	PasteAvailable() bool
	TargetLabel() string
	FailureMessage() string
	HiddenFailureMessage() string
	PendingPortalConsent() bool
	CancelPortalOperation()
	Dismiss(bool)
	Cancel()
	Start(string, bool, bool, bool) error
	StartPasteReopen(string) error
	RequiresCopyOnly(context.Context) bool
	StartLocalOnly(string, bool, bool, bool, func(bool)) error
}
