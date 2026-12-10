package main

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

type globalCommand struct {
	first, second string
	run           func()
}

type globalShortcutsResult struct {
	EffectiveQuickPanel string
	Conflicts           []shortcutConflict
}

// The tray owns the OS registrations. All methods run on the main thread.
type globalShortcuts struct {
	ctx      context.Context
	register func(context.Context, string, func()) (func(), error)
	commands []globalCommand
	keys     map[string]func()
	leader   string
	deadline time.Time
}

type plannedGlobalBinding struct {
	actionID string
	raw      string
	first    string
	second   string
	parseErr error
}

func planGlobalBindings(desktop config.Desktop) ([]plannedGlobalBinding, []string) {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	wantedSet := map[string]bool{}
	addKey := func(k string) {
		if k == "" || wantedSet[k] {
			return
		}
		wantedSet[k] = true
		wantedOrder = append(wantedOrder, k)
	}

	panelPreset := desktop.QuickPanelShortcutForPlatform()
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.Scope != desktopkeys.Global {
			continue
		}
		values := desktopkeys.Bindings(desktop.Shortcuts, action)
		if _, ok := desktop.Shortcuts[action.ID]; !ok && action.ID == desktopkeys.TogglePanel && panelPreset != "" {
			values = []string{panelPreset}
		}
		for _, value := range values {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				planned = append(planned, plannedGlobalBinding{actionID: action.ID, raw: value, parseErr: err})
				continue
			}
			first, second, _ := strings.Cut(desktopkeys.Physical(normalized), " ")
			planned = append(planned, plannedGlobalBinding{
				actionID: action.ID,
				raw:      value,
				first:    first,
				second:   second,
			})
			addKey(first)
			addKey(second)
		}
	}
	return planned, wantedOrder
}

func (g *globalShortcuts) apply(desktop config.Desktop, paused bool, handlers map[string]func()) globalShortcutsResult {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	if !paused {
		planned, wantedOrder = planGlobalBindings(desktop)
	}

	regFn := g.register
	if regFn == nil {
		regFn = registerGlobalKey
	}

	// Register each key independently so a single conflicting global shortcut
	// (e.g. another app holding Floating Stack's shortcut) does not roll back
	// or break unrelated global shortcuts such as Open Quick Panel.
	nextKeys := make(map[string]func(), len(wantedOrder))
	failedKeys := map[string]bool{}
	for _, key := range wantedOrder {
		if unregister := g.keys[key]; unregister != nil {
			nextKeys[key] = unregister
			continue
		}
		k := key
		unregister, err := regFn(g.ctx, k, func() { g.press(k) })
		if err != nil {
			failedKeys[k] = true
			continue
		}
		nextKeys[k] = unregister
	}
	for key, unregister := range g.keys {
		if _, keep := nextKeys[key]; !keep {
			unregister()
		}
	}

	var (
		commands   []globalCommand
		conflicts  []shortcutConflict
		panelAlive []string
	)
	for _, b := range planned {
		if b.parseErr != nil || failedKeys[b.first] || (b.second != "" && failedKeys[b.second]) {
			conflicts = append(conflicts, shortcutConflict{ActionID: b.actionID, Binding: b.raw})
			continue
		}
		commands = append(commands, globalCommand{b.first, b.second, handlers[b.actionID]})
		if b.actionID == desktopkeys.TogglePanel {
			panelAlive = append(panelAlive, b.raw)
		}
	}

	g.keys, g.commands, g.leader = nextKeys, commands, ""
	return globalShortcutsResult{
		EffectiveQuickPanel: strings.Join(panelAlive, " / "),
		Conflicts:           conflicts,
	}
}

func appendWinVConflict(conflicts []shortcutConflict, desktop config.Desktop) []shortcutConflict {
	panelPreset := desktop.QuickPanelShortcutForPlatform()
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.Scope != desktopkeys.Global {
			continue
		}
		values := desktopkeys.Bindings(desktop.Shortcuts, action)
		if _, ok := desktop.Shortcuts[action.ID]; !ok && action.ID == desktopkeys.TogglePanel && panelPreset != "" {
			values = []string{panelPreset}
		}
		for _, value := range values {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(desktopkeys.Physical(normalized), " ")
			if first != "super+v" && second != "super+v" {
				continue
			}
			already := false
			for _, c := range conflicts {
				if c.ActionID == action.ID && c.Binding == value {
					already = true
					break
				}
			}
			if !already {
				conflicts = append(conflicts, shortcutConflict{ActionID: action.ID, Binding: value})
			}
		}
	}
	return conflicts
}

func registerGlobalKey(ctx context.Context, key string, press func()) (func(), error) {
	if runtime.GOOS == "windows" && key == "super+v" {
		finish := observability.StartupPhase(ctx, "win_v_register")
		unregister, err := quickpanel.RegisterWinV(func() {
			observability.StartupStatus(ctx, "win_v_received", "succeeded", "")
		}, func() {
			observability.StartupStatus(ctx, "win_v_dispatched", "succeeded", "")
			press()
		})
		finish(err)
		return unregister, err
	}
	accelerator := desktopkeys.Accelerator(key)
	if err := mygo.GlobalShortcut.Register(accelerator, press); err != nil {
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}

func (g *globalShortcuts) press(key string) {
	now := time.Now()
	leader := g.leader
	g.leader = ""
	if now.Before(g.deadline) {
		for _, cmd := range g.commands {
			if cmd.first == leader && cmd.second == key {
				cmd.run()
				return
			}
		}
	}
	for _, cmd := range g.commands {
		if cmd.first != key {
			continue
		}
		if cmd.second == "" {
			cmd.run()
		} else {
			g.leader, g.deadline = key, now.Add(time.Second)
		}
		return
	}
}
