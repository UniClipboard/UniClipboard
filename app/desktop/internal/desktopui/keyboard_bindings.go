package desktopui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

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
		d.live.Browse.Search.Restore = true
		d.live.Browse.Search.HadActivity = false
		d.filterOpen = false
	case desktopkeys.Favorite:
		if item := d.live.Browse.Current(); item != nil {
			d.live.ToggleFavorites([]string{item.ID})
		}
	case desktopkeys.Tags:
		d.openTagEditor()
	case desktopkeys.Layout:
		if d.live.Browse.Layout == "grid" {
			d.live.Browse.Layout = "list"
		} else {
			d.live.Browse.Layout = "grid"
		}
		d.inspector, d.detailOpen = false, false
	case desktopkeys.Send:
		if d.live.Browse.Current() != nil {
			d.dockPickerOpen = !d.dockPickerOpen
		}
		d.historySendMenu, d.historyActionsMenu = false, false
	case desktopkeys.Actions:
		d.historyActionsMenu, d.historySendMenu = false, false
	case "history:pin":
		d.togglePin()
	case "history:copy-hover":
		if id := d.list.Hovered(d.live.Browse.Layout == "grid"); id != "" {
			d.selectEntry(id)
			d.useEntry()
		}
	case "history:delete-hover":
		if id := d.list.Hovered(d.live.Browse.Layout == "grid"); id != "" {
			d.requestEntryDelete(id)
		}
	case "history:quicklook":
		if item := d.live.Browse.Current(); item != nil && (item.Kind == desktopkit.KindImage || item.Image != nil) {
			d.quickLook = true
		}
	case "history:inspector":
		if d.live.Browse.Layout == "grid" && d.live.Browse.Current() != nil {
			d.inspector = !d.inspector
		}
	}
}

func (d *viewState) bindKeyboardCommands() {
	c := ui.Current()
	overrides := d.live.Settings.View().Config.Desktop.Shortcuts

	actions := desktopkeys.ActionsForPlatform()
	bindings := make([]shortcutkey.Command, 0, len(actions)+6)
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
			bindings = append(bindings, shortcutkey.Command{
				First:  shortcutkey.ParseStroke(first),
				Second: shortcutkey.ParseStroke(second),
				Run:    func() { d.runKeyboardAction(actionID) },
			})
		}
	}
	if d.page == "history" {
		bindings = append(bindings,
			shortcutkey.Command{First: shortcutkey.Stroke{Mods: ui.Cmd, Key: ui.KeyP}, Run: d.togglePin},
			shortcutkey.Command{First: shortcutkey.Stroke{Key: ui.KeyC}, Run: func() { d.runKeyboardAction("history:copy-hover") }},
			shortcutkey.Command{First: shortcutkey.Stroke{Key: ui.KeyD}, Run: func() { d.runKeyboardAction("history:delete-hover") }},
			shortcutkey.Command{First: shortcutkey.Stroke{Key: ui.KeySpace}, Run: func() { d.runKeyboardAction("history:quicklook") }},
			shortcutkey.Command{First: shortcutkey.Stroke{Mods: ui.Cmd | ui.Alt, Key: ui.KeyI}, Run: func() { d.runKeyboardAction("history:inspector") }},
		)
	}
	seen := make(map[shortcutkey.Stroke]bool, len(bindings))
	for _, command := range bindings {
		for _, stroke := range [2]shortcutkey.Stroke{command.First, command.Second} {
			if stroke.Key == ui.KeyUnknown || seen[stroke] {
				continue
			}
			seen[stroke] = true

			ui.Shortcut(stroke.Mods, stroke.Key, func() {
				if c.ShortcutRepeated() || d.settings.Recording() {
					return
				}
				if stroke.Mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 && c.FocusTakesText() {
					d.keyboardSequence = shortcutkey.Sequence{}
					return
				}
				d.keyboardSequence.Take(stroke, bindings)
				d.publishView()
				d.live.Owner.Post()
			})
		}
	}
}

func (d *viewState) openHistoryLibrary(id string) {
	d.activateWorkspace("history")
	d.live.Browse.Scope.Value = id
	d.live.Browse.Search.Tags, d.live.Browse.Search.Sources, d.live.Notice = nil, nil, ""
	d.live.Browse.Search.Favorite = false
	if d.compact {
		d.sidebarHidden = true
	}
}
