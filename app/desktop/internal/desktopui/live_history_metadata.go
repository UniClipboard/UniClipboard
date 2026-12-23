package desktopui

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// This binding preserves the existing main-window metadata barrier. The
// panel can still publish its first page before these reads complete.
type historyMetadata struct {
	saved           config.State
	actions         []api.Action
	externalPlugins []api.PluginInfo
	syncBackends    []api.SyncBackendInfo
	tags            []string
	candidates      []api.Candidate
}

func (m *historyMetadata) load(ctx context.Context, client *api.Client) error {
	var err error
	m.saved, err = client.Config(ctx)
	m.actions, _ = client.Actions(ctx)
	m.externalPlugins, _ = client.Plugins(ctx)
	m.syncBackends, _ = client.SyncBackends(ctx)
	if err == nil {
		m.tags, err = client.HistoryTags(ctx)
	}
	if err == nil {
		m.candidates, err = client.Candidates(ctx)
	}
	return err
}

func (m *historyMetadata) apply(l *liveState, d *viewState, status api.Status) {
	l.connected = true
	previousLanguage := d.currentLanguage()
	l.config = m.saved
	if m.saved.ApplyError == "" || !m.saved.Config.Audit.Enabled {
		d.setAuditEnabled(m.saved.Config.Audit.Enabled)
	}
	l.actions = m.actions
	l.externalPlugins = m.externalPlugins
	l.syncBackends = m.syncBackends
	d.projectLiveSyncChannels()
	d.projectLiveConfig()
	d.projectTags(m.tags)
	m.applyDevices(l, d, status)
	if previousLanguage != d.currentLanguage() {
		d.refreshHistoryCompletions()
	}
	m.applyPending(l, d, status)
	m.applyCandidates(l, d, status)
	if d.selected == "" && len(d.entries) > 0 {
		d.selectEntry(d.entries[0].id)
	}
	if d.current() == nil {
		d.selectEntry("")
		l.detailKey = ""
		d.quickLook, d.detailOpen, d.inspector = false, false, false
	}
}

func (m *historyMetadata) applyDevices(l *liveState, d *viewState, status api.Status) {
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
	for _, b := range m.syncBackends {
		implByID[b.ID] = b.ImplementationID
	}
	for _, pl := range m.externalPlugins {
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
	if !reflect.DeepEqual(d.devices, devices) {
		d.devices = devices
		l.invalidateCatalogue()
	}
}

func (m *historyMetadata) applyPending(l *liveState, d *viewState, status api.Status) {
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

func (m *historyMetadata) applyCandidates(l *liveState, d *viewState, status api.Status) {
	d.candidates = nil
	for _, c := range m.candidates {
		if !c.Ignored {
			d.candidates = append(d.candidates, deviceCandidate{id: c.ID, name: c.Name, introducer: strings.Join(c.IntroducedBy, "、"), backendID: c.BackendID, icon: desktopkit.IconDesktop})
		}
	}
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
