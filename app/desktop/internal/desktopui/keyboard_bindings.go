package desktopui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type shortcutStroke struct {
	mods ui.Modifiers
	key  ui.Key
}

func parseStroke(value string) shortcutStroke {
	event := shortcutkey.Parse(value)
	return shortcutStroke{key: event.Key, mods: event.Mods}
}

type shortcutSequence struct {
	first shortcutStroke
	until time.Time
}

type shortcutCommand struct {
	first, second shortcutStroke
	run           func()
}

func shortcutCommands(overrides map[string][]string, commands map[string]func()) []shortcutCommand {
	var result []shortcutCommand
	for _, action := range desktopkeys.ActionsForPlatform() {
		run := commands[action.ID]
		if run == nil {
			continue
		}
		for _, value := range desktopkeys.Bindings(overrides, action) {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(normalized, " ")
			result = append(result, shortcutCommand{parseStroke(first), parseStroke(second), run})
		}
	}
	return result
}

func (s *shortcutSequence) take(stroke shortcutStroke, commands []shortcutCommand) bool {
	now := time.Now()
	first := s.first
	active := now.Before(s.until)
	*s = shortcutSequence{}
	for _, command := range commands {
		if active && first == command.first && stroke == command.second {
			command.run()
			return true
		}
	}
	for _, command := range commands {
		if command.first != stroke {
			continue
		}
		if command.second.key == ui.KeyUnknown {
			command.run()
		} else {
			s.first, s.until = stroke, now.Add(time.Second)
		}
		return true
	}
	return false
}

func shortcutHint(overrides map[string][]string, id string) string {
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.ID == id {
			return shortcutkey.FormatBindings(desktopkeys.Bindings(overrides, action))
		}
	}
	return ""
}

func zoomScale(step int) float32 { return 1 + float32(step)/10 }

func (d *viewState) hasKeyboardAction(actionID string) bool {
	switch actionID {
	case desktopkeys.Settings, desktopkeys.ZoomIn, desktopkeys.ZoomOut,
		desktopkeys.All, desktopkeys.Favorites, desktopkeys.Devices,
		desktopkeys.Plugins:
		return true
	case desktopkeys.Audit:
		return d.audit != nil
	case desktopkeys.Sidebar, desktopkeys.Search, desktopkeys.Favorite,
		desktopkeys.Tags, desktopkeys.Layout, desktopkeys.Send, desktopkeys.Actions:
		return d.page == "history"
	default:
		return false
	}
}

func (d *viewState) runKeyboardAction(actionID string) {
	switch actionID {
	case desktopkeys.Settings:
		if d.page == "settings" {
			target := d.shortcutReturnPage
			if target == "" {
				target = "history"
			}
			d.setWorkspace(target)
		} else {
			d.shortcutReturnPage = d.page
			d.openSettingsSection(d.settings.Section())
		}
	case desktopkeys.ZoomIn:
		d.zoomStep = min(5, d.zoomStep+1)
	case desktopkeys.ZoomOut:
		d.zoomStep = max(-3, d.zoomStep-1)
	case desktopkeys.All:
		d.switchWorkspace("history")
		d.openHistoryLibrary("all")
	case desktopkeys.Favorites:
		d.switchWorkspace("history")
		d.openHistoryLibrary("pinned")
	case desktopkeys.Devices:
		d.switchWorkspace("devices")
	case desktopkeys.Plugins:
		d.switchWorkspace("plugins")
	case desktopkeys.Audit:
		d.switchWorkspace("audit")
	case desktopkeys.Sidebar:
		d.sidebarHidden = !d.sidebarHidden
	case desktopkeys.Search:
		d.narrowSearchOpen = true
		d.live.read.Search.Restore = true
		d.live.read.Search.HadActivity = false
		d.filterOpen = false
	case desktopkeys.Favorite:
		if item := d.live.read.Current(); item != nil {
			d.live.toggleFavorites([]string{item.ID})
		}
	case desktopkeys.Tags:
		d.openTagEditor()
	case desktopkeys.Layout:
		if d.live.read.Layout == "grid" {
			d.live.read.Layout = "list"
		} else {
			d.live.read.Layout = "grid"
		}
		d.inspector, d.detailOpen = false, false
	case desktopkeys.Send:
		if d.live.read.Current() != nil {
			d.dockPickerOpen = !d.dockPickerOpen
		}
		d.historySendMenu, d.historyActionsMenu = false, false
	case desktopkeys.Actions:
		d.historyActionsMenu, d.historySendMenu = false, false
	case "history:pin":
		d.togglePin()
	case "history:copy-hover":
		if id := d.list.Hovered(d.live.read.Layout == "grid"); id != "" {
			d.selectEntry(id)
			d.useEntry()
		}
	case "history:delete-hover":
		if id := d.list.Hovered(d.live.read.Layout == "grid"); id != "" {
			d.requestEntryDelete(id)
		}
	case "history:quicklook":
		if item := d.live.read.Current(); item != nil && (item.Kind == desktopkit.KindImage || item.Image != nil) {
			d.quickLook = true
		}
	case "history:inspector":
		if d.live.read.Layout == "grid" && d.live.read.Current() != nil {
			d.inspector = !d.inspector
		}
	}
}

func (d *viewState) bindKeyboardCommands() {
	c := ui.Current()
	overrides := d.live.Settings.View().Config.Desktop.Shortcuts

	actions := desktopkeys.ActionsForPlatform()
	bindings := make([]shortcutCommand, 0, len(actions)+6)
	for _, action := range actions {
		if !d.hasKeyboardAction(action.ID) {
			continue
		}
		actionID := action.ID
		for _, value := range desktopkeys.Bindings(overrides, action) {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(normalized, " ")
			bindings = append(bindings, shortcutCommand{
				first:  parseStroke(first),
				second: parseStroke(second),
				run:    func() { d.runKeyboardAction(actionID) },
			})
		}
	}
	if d.page == "history" {
		bindings = append(bindings,
			shortcutCommand{first: shortcutStroke{ui.Cmd, ui.KeyP}, run: d.togglePin},
			shortcutCommand{first: shortcutStroke{key: ui.KeyC}, run: func() { d.runKeyboardAction("history:copy-hover") }},
			shortcutCommand{first: shortcutStroke{key: ui.KeyD}, run: func() { d.runKeyboardAction("history:delete-hover") }},
			shortcutCommand{first: shortcutStroke{key: ui.KeySpace}, run: func() { d.runKeyboardAction("history:quicklook") }},
			shortcutCommand{first: shortcutStroke{ui.Cmd | ui.Alt, ui.KeyI}, run: func() { d.runKeyboardAction("history:inspector") }},
		)
	}
	seen := make(map[shortcutStroke]bool, len(bindings))
	for _, command := range bindings {
		for _, stroke := range [2]shortcutStroke{command.first, command.second} {
			if stroke.key == ui.KeyUnknown || seen[stroke] {
				continue
			}
			seen[stroke] = true

			ui.Shortcut(stroke.mods, stroke.key, func() {
				if c.ShortcutRepeated() || d.settings.Recording() {
					return
				}
				if stroke.mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 && c.FocusTakesText() {
					d.keyboardSequence = shortcutSequence{}
					return
				}
				d.keyboardSequence.take(stroke, bindings)
				d.publishView()
				d.live.owner.Post()
			})
		}
	}
}

func (d *viewState) openHistoryLibrary(id string) {
	d.activateWorkspace("history")
	d.live.read.Scope.Value = id
	d.live.read.Search.Tags, d.live.read.Search.Sources, d.live.notice = nil, nil, ""
	d.live.read.Search.Favorite = false
	if d.compact {
		d.sidebarHidden = true
	}
}
