package browse

import (
	"reflect"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"

	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (d *View) ObserveMetadata(fields refresh.Set, tags []string, previousLanguage string) bool {
	if fields&refresh.Tags != 0 {
		d.tagIDs = tags
	}
	if fields&(refresh.Tags|refresh.Config) != 0 {
		d.projectTags(d.tagIDs)
	}
	if fields&refresh.Config != 0 && d.Loaded && i18n.ResolveLanguage(previousLanguage, d.PreferredLanguages) != d.CurrentLanguage() {
		d.refreshHistoryCompletions()
		return true
	}
	return false
}

func (d *View) ObserveDevices(facts *devmodel.SessionState, peers []desktopmodel.Peer) bool {
	local := devmodel.LocalInfo()
	rows := make([]Source, 1, 1+len(peers))
	rows[0] = Source{ID: "local", Name: facts.LocalName, DeviceID: facts.LocalID, Icon: DeviceKindIcon(&local), DeviceInfo: &local, Online: true}
	for _, p := range peers {
		connection := devmodel.PeerConnection(p, &d.Settings.View().Config.Sync)
		rows = append(rows, Source{ID: p.ID, Name: p.Name, Revision: p.Revision, Icon: DeviceKindIcon(p.DeviceInfo), DeviceInfo: p.DeviceInfo, Online: connection.Connected > 0,
			Connecting: connection.Connected == 0 && connection.Connecting})
	}
	// A stable device list keeps the action dock mounted.
	if reflect.DeepEqual(d.Sources, rows) {
		return false
	}
	d.Sources = rows
	d.History.InvalidateCatalogue()
	return true
}

func SourceConnecting(paths []engineapi.DeviceBinding) bool {
	return slices.ContainsFunc(paths, func(b engineapi.DeviceBinding) bool {
		return b.State == engineapi.BindingAuthorized && b.SyncEnabled && b.Connection == engineapi.Connecting
	})
}
