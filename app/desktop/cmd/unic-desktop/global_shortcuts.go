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

// The tray owns the OS registrations. All methods run on the main thread.
type globalShortcuts struct {
	ctx      context.Context
	commands []globalCommand
	keys     map[string]func()
	leader   string
	deadline time.Time
}

func (g *globalShortcuts) apply(desktop config.Desktop, paused bool, handlers map[string]func()) error {
	var commands []globalCommand
	keys := map[string]func(){}
	if !paused {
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
					return err
				}
				first, second, _ := strings.Cut(desktopkeys.Physical(normalized), " ")
				commands = append(commands, globalCommand{first, second, handlers[action.ID]})
				keys[first] = nil
				if second != "" {
					keys[second] = nil
				}
			}
		}
	}
	var added []func()
	for key := range keys {
		if unregister := g.keys[key]; unregister != nil {
			keys[key] = unregister
			continue
		}
		unregister, err := registerGlobalKey(g.ctx, key, func() { g.press(key) })
		if err != nil {
			for _, undo := range added {
				undo()
			}
			return err
		}
		keys[key] = unregister
		added = append(added, unregister)
	}
	for key, unregister := range g.keys {
		if _, keep := keys[key]; !keep {
			unregister()
		}
	}
	g.keys, g.commands, g.leader = keys, commands, ""
	return nil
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
