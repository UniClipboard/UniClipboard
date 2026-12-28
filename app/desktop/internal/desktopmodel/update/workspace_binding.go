package update

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// WorkspaceState is borrowed read-only on the serial owner.
type WorkspaceState struct {
	Status          desktopmodel.UpdateStatus
	Checking        bool
	ConfirmingAlpha bool
}

type Workspace struct {
	*WorkspaceState
	WorkspaceActions
}

type WorkspaceActions interface {
	Observe()
	External() bool
	CanEdit() bool
	AutoCheck(enabled bool)
	AutoDownload(enabled bool)
	Trigger() CheckResult
	Complete(owner string, supported bool, err error) CheckResult
	SelectChannel(channel string, save func(string, func()))
	ResolveAlpha(confirmed bool, save func(string, func()))
}
