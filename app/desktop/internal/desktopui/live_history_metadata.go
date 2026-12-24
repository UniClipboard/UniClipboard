package desktopui

import (
	"reflect"
	"slices"

	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (d *historyView) receiveUpdates() {
	l := d.live
	l.Events.Drain()
	if !l.loaded {
		return
	}
	if !l.busy && !l.History.Busy() {
		l.Events.Refresh()
	}
	l.loadCatalogue(d)
}

func (d *historyView) applyHistoryMetadata(m window.Metadata) bool {
	l := d.live
	if m.Fields&refresh.Tags != 0 {
		l.tagIDs = m.Tags
	}
	if m.Fields&(refresh.Tags|refresh.Config) != 0 {
		d.projectTags(l.tagIDs)
	}
	if m.Fields&refresh.Config != 0 && l.loaded && i18n.ResolveLanguage(m.PreviousLanguage, d.preferredLanguages) != d.currentLanguage() {
		d.refreshHistoryCompletions()
		return true
	}
	return false
}

func (d *historyView) projectDevices() bool {
	l := d.live
	facts := &l.Devices
	local := devmodel.LocalInfo()
	rows := make([]device, 1, 1+len(facts.Peers()))
	rows[0] = device{id: "local", name: facts.LocalName, deviceID: facts.LocalID, icon: deviceKindIcon(&local), deviceInfo: &local, online: true}
	for _, p := range facts.Peers() {
		rows = append(rows, device{id: p.ID, name: p.Name, revision: p.Revision, icon: deviceKindIcon(p.DeviceInfo), deviceInfo: p.DeviceInfo, online: p.Connected,
			connecting: sourceConnecting(p.Bindings)})
	}
	// A stable device list keeps the action dock mounted.
	if reflect.DeepEqual(d.devices, rows) {
		return false
	}
	d.devices = rows
	l.History.InvalidateCatalogue()
	return true
}

func sourceConnecting(paths []engineapi.DeviceBinding) bool {
	return slices.ContainsFunc(paths, func(b engineapi.DeviceBinding) bool {
		return b.State == engineapi.BindingAuthorized && b.SyncEnabled && b.Connection == engineapi.Connecting
	})
}
