package update

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// Workspace owns the About and device compatibility actions. The resident
// helper retains ownership of update preferences and install eligibility.
type Workspace struct {
	Read           func() desktopmodel.UpdateStatus
	Check          func()
	SetPreferences func(autoCheck, autoDownload *bool)

	Status          desktopmodel.UpdateStatus
	Checking        bool
	ConfirmingAlpha bool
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

type CheckResult uint8

const (
	NoNotice CheckResult = iota
	Manual
	Unsupported
	Failed
)

func (w *Workspace) Trigger() CheckResult {
	if w.Checking {
		return NoNotice
	}
	w.Observe()
	if w.External() {
		return Manual
	}
	if (!w.Status.Supported && w.Status.Owner != "") || w.Check == nil {
		return Unsupported
	}
	w.Checking = w.Status.Owner == ""
	w.Check()
	return NoNotice
}

func (w *Workspace) Complete(owner string, supported bool, err error) CheckResult {
	if !w.Checking {
		return NoNotice
	}
	w.Checking = false
	if err != nil || owner == "" {
		return Failed
	}
	if !appupdates.SelfManaged(owner) {
		return Manual
	}
	if !supported {
		return Unsupported
	}
	return NoNotice
}

func ConfiguredChannel(channel string) string {
	if channel == "alpha" {
		return channel
	}
	return "stable"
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

func ReleaseChannel(version, configured string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "-alpha"):
		return "alpha"
	case strings.Contains(lower, "-beta"):
		return "beta"
	case strings.Contains(lower, "-rc"):
		return "rc"
	case lower == "dev":
		if configured == "alpha" {
			return "alpha"
		}
		return "dev"
	case configured == "alpha":
		return "alpha"
	default:
		return "stable"
	}
}
