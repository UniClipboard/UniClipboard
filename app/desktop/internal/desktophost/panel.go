package desktophost

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

// PanelHoldTrigger distinguishes polled holds locally. IPC still reports a hotkey.
const PanelHoldTrigger = "hold"

type PanelAction string

const (
	PanelOpen      PanelAction = "open"
	PanelToggle    PanelAction = "toggle"
	PanelKeepFocus PanelAction = "toggle-keep-focus"
	PanelFavorites PanelAction = "favorites"
	PanelDrop      PanelAction = "drop"
)

// PanelActivation is ephemeral. Never write it to a file or a log.
type PanelActivation struct {
	Opening         string            `json:"opening,omitempty"`
	Target          quickpanel.Target `json:"target"`
	Error           string            `json:"error,omitempty"`
	Favorites       bool              `json:"favorites,omitempty"`
	Action          PanelAction       `json:"action,omitempty"`
	Trigger         string            `json:"trigger,omitempty"`
	Warmth          string            `json:"warmth,omitempty"`
	PreIPCNs        int64             `json:"pre_ipc_ns,omitempty"`
	TargetCaptureNs int64             `json:"target_capture_ns,omitempty"`
	ProcessLaunchNs int64             `json:"process_launch_ns,omitempty"`
}

func WithPanelRetirementRetry(ctx context.Context, attempt func() error) error {
	for {
		err := attempt()
		if !errors.Is(err, desktopprocess.ErrRetiring) && !errors.Is(err, desktopprocess.ErrUnavailable) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func ActivateQuickPanel(ctx context.Context, dir string, action PanelAction, trigger string, startedAt time.Time, capture func() PanelActivation, launch func(context.Context) (desktopprocess.Info, error)) error {
	return WithPanelRetirementRetry(ctx, func() error {
		return activateQuickPanelOnce(ctx, dir, action, trigger, startedAt, capture, launch)
	})
}

func activateQuickPanelOnce(ctx context.Context, dir string, action PanelAction, trigger string, startedAt time.Time, capture func() PanelActivation, launch func(context.Context) (desktopprocess.Info, error)) error {
	// Drop never captures a paste target or authorizes a foreground change,
	// even if the clipboard window is already open.
	if action == PanelDrop {
		if _, err := launch(ctx); err != nil {
			return err
		}
		command := "open-drop"
		if trigger == PanelHoldTrigger {
			command = "open-drop-held"
		}
		return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, command, nil, nil)
	}
	var state RoleStatus
	statusErr := desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "status", nil, &state)
	if errors.Is(statusErr, desktopprocess.ErrRetiring) {
		return statusErr
	}
	if statusErr == nil && state.Visible {
		switch action {
		case PanelFavorites:
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "favorites", nil, nil)
		case PanelToggle, PanelKeepFocus:
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "close", nil, nil)
		default:
			if info, perr := desktopprocess.Probe(ctx, dir, desktopprocess.QuickPanel); perr == nil {
				quickpanel.AllowForeground(info.PID)
			}
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "focus", nil, nil)
		}
	}
	captureStart := time.Now()
	activation := capturePanelActivation(ctx, dir, capture)
	activation.Action = action
	activation.Favorites = action == PanelFavorites
	activation.Trigger = trigger
	if trigger == PanelHoldTrigger {
		activation.Trigger = "hotkey"
	}
	activation.TargetCaptureNs = time.Since(captureStart).Nanoseconds()
	launchStart := time.Now()
	info, err := launch(ctx)
	if err != nil {
		return err
	}
	if statusErr == nil && state.Ready && state.PanelPID == info.PID {
		activation.Warmth = "warm"
	} else {
		activation.Warmth = "cold"
		activation.ProcessLaunchNs = time.Since(launchStart).Nanoseconds()
	}
	if trigger == PanelHoldTrigger && (action == PanelToggle || action == PanelFavorites) {
		quickpanel.AllowHoldForeground(info.PID, activation.Target)
	} else {
		quickpanel.AllowForeground(info.PID)
	}
	activation.PreIPCNs = time.Since(startedAt).Nanoseconds()
	return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "activate", activation, nil)
}

func capturePanelActivation(ctx context.Context, dir string, capture func() PanelActivation) PanelActivation {
	unavailable := PanelActivation{Error: "target"}
	if capture == nil {
		return unavailable
	}
	activation := capture()
	if pid := activation.Target.PID; pid != 0 {
		if pid == os.Getpid() {
			return unavailable
		}
		for _, role := range []desktopprocess.Role{desktopprocess.Helper, desktopprocess.GUI, desktopprocess.QuickPanel} {
			if info, err := desktopprocess.Probe(ctx, dir, role); err == nil && info.PID == pid {
				return unavailable
			}
		}
		return activation
	}
	if activation.Target.ID != 0 {
		// Wayland targets carry no external PID. Reject auto-paste if our GUI
		// holds focus or if a live GUI's focus state cannot be confirmed.
		var guiState RoleStatus
		err := desktopprocess.Call(ctx, dir, desktopprocess.GUI, "status", nil, &guiState)
		if guiState.Focused || (err != nil && !errors.Is(err, desktopprocess.ErrUnavailable)) {
			return unavailable
		}
	}
	return activation
}
