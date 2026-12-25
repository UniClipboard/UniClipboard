package history

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func (d *Page) RunShortcut(actionID string) {
	switch actionID {
	case desktopkeys.Search:
		d.narrowSearchOpen = true
		d.browser.Search.Restore = true
		d.browser.Search.HadActivity = false
		d.filterOpen = false
	case desktopkeys.Favorite:
		if item := d.browser.Current(); item != nil {
			d.host.Writer.ToggleFavorites([]string{item.ID})
		}
	case desktopkeys.Tags:
		d.OpenTagEditor()
	case desktopkeys.Layout:
		if d.browser.Layout == "grid" {
			d.browser.Layout = "list"
		} else {
			d.browser.Layout = "grid"
		}
		d.CloseDetails()
	case desktopkeys.Send:
		if d.browser.Current() != nil {
			d.dockPickerOpen = !d.dockPickerOpen
		}
		d.historySendMenu, d.historyActionsMenu = false, false
	case desktopkeys.Actions:
		d.historyActionsMenu, d.historySendMenu = false, false
	case "history:pin":
		d.TogglePin()
	case "history:copy-hover":
		if id := d.list.Hovered(d.browser.Layout == "grid"); id != "" {
			d.Select(id)
			d.Copy()
		}
	case "history:delete-hover":
		if id := d.list.Hovered(d.browser.Layout == "grid"); id != "" {
			d.RequestEntryDelete(id)
		}
	case "history:quicklook":
		if item := d.browser.Current(); item != nil && (item.Kind == desktopkit.KindImage || item.Image != nil) {
			d.quickLook = true
		}
	case "history:inspector":
		if d.browser.Layout == "grid" && d.browser.Current() != nil {
			d.inspector = !d.inspector
		}
	}
}

func (d *Page) OpenLibrary(id string) {
	d.browser.Scope.Value = id
	d.browser.Search.Tags, d.browser.Search.Sources = nil, nil
	d.host.Notice("")
	d.browser.Search.Favorite = false
	d.host.CollapseSidebar()
}
