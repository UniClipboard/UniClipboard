package update

import (
	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
)

// Workspace owns the About and device compatibility actions. The resident
// helper retains ownership of update preferences and install eligibility.
type Workspace struct {
	port.WorkspaceState
	Read           func() desktopmodel.UpdateStatus
	Check          func()
	SetPreferences func(autoCheck, autoDownload *bool)
}

func (w *Workspace) Observe() {
	if w.Read == nil {
		w.Status = desktopmodel.UpdateStatus{Owner: "direct"}
	} else {
		w.Status = w.Read()
	}
}

func (w *Workspace) External() bool {
	return w.Status.Owner != "" && !appupdates.SelfManaged(w.Status.Owner)
}

func (w *Workspace) CanEdit() bool {
	return w.Status.Supported && !w.External() && w.SetPreferences != nil
}

func (w *Workspace) AutoCheck(enabled bool) {
	if w.CanEdit() {
		w.SetPreferences(&enabled, nil)
	}
}

func (w *Workspace) AutoDownload(enabled bool) {
	if w.CanEdit() && w.Status.AutoCheckUpdate {
		w.SetPreferences(nil, &enabled)
	}
}

func (w *Workspace) Trigger() port.CheckResult {
	if w.Checking {
		return port.NoNotice
	}
	w.Observe()
	if w.External() {
		return port.Manual
	}
	if (!w.Status.Supported && w.Status.Owner != "") || w.Check == nil {
		return port.Unsupported
	}
	w.Checking = w.Status.Owner == ""
	w.Check()
	return port.NoNotice
}

func (w *Workspace) Complete(owner string, supported bool, err error) port.CheckResult {
	if !w.Checking {
		return port.NoNotice
	}
	w.Checking = false
	if err != nil || owner == "" {
		return port.Failed
	}
	if !appupdates.SelfManaged(owner) {
		return port.Manual
	}
	if !supported {
		return port.Unsupported
	}
	return port.NoNotice
}

// SelectChannel keeps the current setting until the user confirms Alpha.
func (w *Workspace) SelectChannel(channel string, save func(string, func())) {
	w.ConfirmingAlpha = channel == "alpha"
	if channel == "stable" {
		save(channel, nil)
	}
}

func (w *Workspace) ResolveAlpha(confirmed bool, save func(string, func())) {
	if !w.ConfirmingAlpha {
		return
	}
	w.ConfirmingAlpha = false
	if !confirmed {
		return
	}
	var after func()
	if w.Status.Supported || w.Status.Owner == "" {
		after = w.Check
	}
	save("alpha", after)
}

func (w *Workspace) Bind() port.Workspace {
	return port.Workspace{WorkspaceState: &w.WorkspaceState, WorkspaceActions: w}
}

func (w *Workspace) Configure(read func() desktopmodel.UpdateStatus, check func(), setPrefs func(autoCheck, autoDownload *bool)) {
	w.Read, w.Check, w.SetPreferences = read, check, setPrefs
}
