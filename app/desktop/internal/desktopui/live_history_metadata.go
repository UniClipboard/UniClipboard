package desktopui

import (
	"reflect"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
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

func (d *historyView) applyMetadata(m window.Metadata) {
	l := d.live
	previousLanguage := d.currentLanguage()
	if m.Fields&refresh.Config != 0 {
		if l.loaded {
			previousLanguage = i18n.ResolveLanguage(m.PreviousLanguage, d.preferredLanguages)
		}
		d.projectSavedSettings()
	}
	if d.workspace != nil {
		d.workspace.applyWorkspaceMetadata(m)
	}
	if m.Fields&refresh.Tags != 0 {
		l.tagIDs = m.Tags
	}
	if m.Fields&(refresh.Tags|refresh.Config) != 0 {
		d.projectTags(l.tagIDs)
	}
	devicesChanged := false
	if m.Fields&refresh.Devices != 0 {
		l.connected = true
		if d.workspace != nil {
			devicesChanged = d.workspace.applyWorkspaceDevices(m)
		} else {

			devicesChanged = d.projectDevices()
		}
	}
	languageChanged := previousLanguage != d.currentLanguage()
	if languageChanged {
		d.refreshHistoryCompletions()
	}

	if d.isQuickPanel && (devicesChanged || languageChanged) {
		// Refresh source labels without announcing another result page,
		// moving the hovered row or restarting its preview.
		l.contentSerial++
	}
}

func (d *historyView) projectDevices() bool {
	l := d.live
	facts := &l.Devices
	local := localDeviceInfo()
	rows := make([]device, 1, 1+len(facts.Peers()))
	rows[0] = device{id: "local", name: facts.LocalName, deviceID: facts.LocalID, icon: deviceKindIcon(&local), deviceInfo: &local, online: true}
	for _, p := range facts.Peers() {
		rows = append(rows, d.projectLivePeer(p))
	}
	// A stable device list keeps the action dock mounted.
	if reflect.DeepEqual(d.devices, rows) {
		return false
	}
	d.devices = rows
	l.History.InvalidateCatalogue()
	return true
}

func (d *viewState) projectChannels() {
	d.channels = d.channels[:0]
	for _, ch := range d.live.Devices.Channels() {
		d.channels = append(d.channels, externalChannel{
			id: ch.ID, name: ch.Name, backendID: ch.BackendID, enabled: ch.Enabled,
			autoApply: ch.AutoApply, remoteRevocation: ch.RemoteRevocation,
			revision: ch.Revision, lastSeen: formatSeen(ch.LastSeen), lastError: ch.LastError,
		})
	}
}

func (d *viewState) projectPending() {
	previous := make(map[uint64]*fingerprintPanelState, len(d.pending))
	for _, p := range d.pending {
		previous[p.snapshot.Version] = p.review
	}
	d.pending = nil
	for _, v := range d.live.Devices.Reviews() {
		review := previous[v.Version]
		if review == nil {
			review = newFingerprintPanelState()
		}
		d.pending = append(d.pending, pendingDevice{
			review: review, snapshot: v, id: v.ID, name: v.Name, via: v.Via, byCode: v.ByCode,
			fingerprint: v.Fingerprint, revision: v.Revision, icon: desktopkit.IconDesktop,
		})
	}
	if d.deviceTask == "invite" && d.matchingInlinePending() != nil {
		d.clearPairingQR()
	}
}

func (d *viewState) applyCandidates(candidates []desktopmodel.DeviceCandidate) {
	d.candidates = nil
	for _, c := range candidates {
		d.candidates = append(d.candidates, deviceCandidate{id: c.ID, name: c.Name, introducer: strings.Join(c.IntroducedBy, "、"), backendID: c.BackendID, icon: desktopkit.IconDesktop})
	}
}

// Only the main window owns workspaces beyond history. The standalone
// panel has no subscriptions or callbacks for these pages.
type historyWorkspace interface {
	applyListSelection(desktopmodel.HistoryPage)
	recoverWorkspace()
	applyWorkspaceMetadata(window.Metadata)
	applyWorkspaceDevices(window.Metadata) bool
	updateWaylandExport()
	syncRelayDraft()
	setAuditEnabled(bool)
	workspaceDeadline(time.Time) time.Time
}

func (d *viewState) recoverWorkspace() {
	d.recoverSettingsPage()

	d.retirePluginDetail()
	d.clearPairingQR()
	if d.deviceTask == "nearby" {
		d.startNearby()
	}
}
func (d *viewState) applyWorkspaceMetadata(m window.Metadata) {
	l := d.live
	if m.Fields&refresh.Plugins != 0 {
		l.actions, l.syncBackends = m.Actions, m.Backends
	}
	if m.Fields&refresh.Config != 0 {
		d.updateWaylandExport()
	}
	if m.Fields&(refresh.Config|refresh.Plugins) != 0 {
		d.projectLiveSyncChannels()
	}

	if m.Fields&refresh.Candidates != 0 {
		d.applyCandidates(m.Candidates)
	}
}
func (d *viewState) applyWorkspaceDevices(m window.Metadata) bool {
	l := d.live
	facts := &l.Devices
	joined := m.Joined
	if d.deviceName == "" || len(d.devices) > 0 && d.deviceName == d.devices[0].name {
		d.deviceName = facts.LocalName
	}
	devicesChanged := d.projectDevices()
	d.projectChannels()
	d.projectPending()
	if joined != "" {
		d.deviceTask, d.deviceTaskForID = "", ""
		d.deviceList.Value = joined
	}
	return devicesChanged
}
