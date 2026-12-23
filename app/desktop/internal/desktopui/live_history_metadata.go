package desktopui

import (
	"reflect"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Drain on the owner. Retire a disconnected generation before delivering
// queued completions, including a read that already returned successfully.
func (d *viewState) receiveUpdates() {
	l := d.live
	d.receiveChanges(l.changes.Take())
	for {
		select {
		case f := <-l.results:
			f()
		default:
			d.receiveChanges(l.changes.Take())
			l.operations.Update(l.ctx, l.client, l.post, l.applyOperations)
			if l.loaded {
				if !l.busy && !l.history.Busy() {
					l.metadata.Update(l.ctx, l.client, l.post, d.applyMetadata)
				}
				l.loadCatalogue(d)
			}
			return
		}
	}
}

func (d *viewState) receiveChanges(fields refresh.Set) {
	if fields == 0 {
		return
	}
	l := d.live
	if fields&refresh.Recovery != 0 {
		l.operations.Recover()
		l.history.Recover()
		l.metadata.Recover()
		fields |= refresh.Audit
	} else if fields&refresh.History != 0 {
		l.history.Changed()
	}
	if fields&refresh.Operations != 0 {
		l.operations.Request()
	}
	if fields&refresh.Audit != 0 && d.audit != nil {
		d.audit.dirty = true
	}
	l.metadata.Request(fields)
}

func (d *viewState) applyMetadata(m refresh.Metadata) {
	l := d.live
	previousLanguage := d.currentLanguage()
	if m.Fields&refresh.Config != 0 {
		l.config = m.Saved
		if m.Saved.ApplyError == "" || !m.Saved.Config.Audit.Enabled {
			d.setAuditEnabled(m.Saved.Config.Audit.Enabled)
		}
		d.projectLiveConfig()
	}
	if m.Fields&refresh.Plugins != 0 {
		l.actions, l.externalPlugins, l.syncBackends = m.Actions, m.Plugins, m.Backends
	}
	if m.Fields&(refresh.Config|refresh.Plugins) != 0 {
		d.projectLiveSyncChannels()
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
		devicesChanged = d.applyDevices(m.Status)
		d.applyPending(m.Status)
		d.applyJoin(m.Status)
	}
	languageChanged := previousLanguage != d.currentLanguage()
	if languageChanged {
		d.refreshHistoryCompletions()
	}
	if m.Fields&refresh.Candidates != 0 {
		d.applyCandidates(m.Candidates)
	}
	if d.isQuickPanel && (devicesChanged || languageChanged) {
		// Refresh source labels without announcing another result page,
		// moving the hovered row or restarting its preview.
		l.contentSerial++
	}
}

func (d *viewState) applyDevices(status api.Status) bool {
	l := d.live
	previousName := ""
	if len(d.devices) > 0 {
		previousName = d.devices[0].name
	}
	localInfo := localDeviceInfo()
	devices := []device{{id: "local", name: status.Name, deviceID: status.ID, icon: deviceKindIcon(&localInfo), deviceInfo: &localInfo, online: true}}
	if d.deviceName == "" || d.deviceName == previousName {
		d.deviceName = status.Name
	}
	implByID := map[string]string{}
	for _, b := range l.syncBackends {
		implByID[b.ID] = b.ImplementationID
	}
	for _, pl := range l.externalPlugins {
		if _, ok := implByID[pl.ID]; !ok {
			implByID[pl.ID] = pl.ImplementationID
		}
	}
	l.peers = make(map[string]api.PeerStatus, len(status.Peers))
	d.channels = nil
	for _, p := range status.Peers {
		l.peers[p.ID] = p
		if p.Kind == "external" {
			d.channels = append(d.channels, externalChannel{
				id:               p.ID,
				name:             p.Name,
				backendID:        p.BackendID,
				enabled:          p.Enabled,
				autoApply:        p.AutoApply,
				remoteRevocation: p.RemoteRevocation,
				revision:         p.Revision,
				lastSeen:         formatSeen(p.LastSeen),
				lastError:        p.LastError,
			})
			continue
		}
		devices = append(devices, projectLivePeer(p, implByID))
	}
	// Preserve row identity during reconciliation of an unchanged
	// catalogue. The action dock tracks that identity.
	if reflect.DeepEqual(d.devices, devices) {
		return false
	}
	d.devices = devices
	l.history.InvalidateCatalogue()
	return true
}

func (d *viewState) applyPending(status api.Status) {
	l := d.live
	// Keep the fingerprint tab and checked groups through a background
	// refresh only while the reviewed request is unchanged.
	reviews := make(map[string]*fingerprintPanelState, len(d.pending))
	for _, previous := range d.pending {
		reviews[previous.id] = previous.review
	}
	oldPending := l.pending
	d.pending = nil
	l.pending = map[string]api.PendingPeer{}
	for _, p := range status.Pending {
		l.pending[p.ID] = p
		review := reviews[p.ID]
		if review == nil || !reflect.DeepEqual(oldPending[p.ID], p) {
			review = newFingerprintPanelState()
		}
		paths := make([]pendingPath, 0, len(p.Paths))
		for _, path := range p.Paths {
			if path.State == "pending" {
				paths = append(paths, pendingPath{id: path.ID, instanceID: path.InstanceID, state: path.State, revision: path.Revision})
			}
		}
		d.pending = append(d.pending, pendingDevice{
			review:      review,
			id:          p.ID,
			name:        p.Name,
			via:         p.Via,
			byCode:      p.ByCode,
			fingerprint: p.Fingerprint,
			revision:    p.Revision,
			icon:        desktopkit.IconDesktop,
			paths:       paths,
		})
	}
}

func (d *viewState) applyCandidates(candidates []api.Candidate) {
	d.candidates = nil
	for _, c := range candidates {
		if !c.Ignored {
			d.candidates = append(d.candidates, deviceCandidate{id: c.ID, name: c.Name, introducer: strings.Join(c.IntroducedBy, "、"), backendID: c.BackendID, icon: desktopkit.IconDesktop})
		}
	}
}

func (d *viewState) applyJoin(status api.Status) {
	l := d.live
	if l.join != nil {
		inPeers := slices.ContainsFunc(status.Peers, func(p api.PeerStatus) bool { return p.ID == l.join.ID })
		inPending := slices.ContainsFunc(status.Pending, func(p api.PendingPeer) bool { return p.ID == l.join.ID })
		if inPeers && !inPending && (d.deviceTaskForID == "" || d.deviceHasAuthorizedBackend(l.join.ID, l.pairingBackend)) {
			d.deviceTask = ""
			d.deviceTaskForID = ""
			d.deviceList.Value = l.join.ID
			l.join = nil
		}
	}
}
