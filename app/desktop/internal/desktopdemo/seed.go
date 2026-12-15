package desktopdemo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// SeedDocument preserves the recorder's input format. Device seed fields
// describe presentation values which predate the local API-backed demo.
type SeedDocument struct {
	DeviceName   string
	Selected     string
	Layout       string
	Entries      []fixtures.EntrySeed
	Tags         []fixtures.TagSeed
	Devices      []seedDevice
	SyncChannels []seedBackend
	Channels     []seedChannel
	Pending      []seedPending
	Candidates   []seedCandidate
	QuickEntries []fixtures.QuickEntrySeed
}

type seedDevice struct {
	ID, Name, UserName, ReportedName, Kind, OS, Fingerprint string
	Online                                                  bool
	Bindings                                                []seedBinding
}

type seedBinding struct {
	ID, InstanceID, State, Connection, ConnectionPath, LastError string
	SyncEnabled                                                  bool
	LatencyMs                                                    int64
}

type seedBackend struct {
	ID, ImplementationID, TransportKind, State string
	Pairing, ExternalChannels                  bool
}

type seedChannel struct {
	ID, Name, BackendID, LastError       string
	Enabled, AutoApply, RemoteRevocation bool
}

type seedPending struct {
	ID, Name, Fingerprint string
	ByCode                bool
	Paths                 []seedBinding
}

type seedCandidate struct {
	ID, Name, Introducer, BackendID string
}

func loadSeed(path, theme string) (fixtures.Data, error) {
	base := fixtures.Desktop(theme)
	if path == "" {
		return base, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fixtures.Data{}, fmt.Errorf("read seed %s: %w", path, err)
	}
	var doc SeedDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fixtures.Data{}, fmt.Errorf("parse seed %s: %w", path, err)
	}
	base.Config.DeviceName = cmp.Or(doc.DeviceName, base.Config.DeviceName)
	base.Status.Name = base.Config.DeviceName
	base.Layout = cmp.Or(doc.Layout, base.Layout)
	if len(doc.Entries) > 0 {
		base.Entries = doc.Entries
		base.Selected = cmp.Or(doc.Selected, doc.Entries[0].ID)
	}
	if len(doc.Tags) > 0 {
		base.SetTags(doc.Tags)
	}
	if len(doc.QuickEntries) > 0 {
		base.QuickEntries = doc.QuickEntries
	}
	applySeedDevices(&base, doc)
	return base, nil
}

func applySeedDevices(base *fixtures.Data, doc SeedDocument) {
	now := time.Now()
	if len(doc.Devices) > 0 {
		base.Status.Peers = slices.DeleteFunc(base.Status.Peers, func(peer api.PeerStatus) bool { return peer.Kind != "external" })
		for _, d := range doc.Devices {
			if d.ID != "local" {
				base.Status.Peers = append(base.Status.Peers, d.peer(now))
			}
		}
	}
	if len(doc.Channels) > 0 {
		base.Status.Peers = slices.DeleteFunc(base.Status.Peers, func(peer api.PeerStatus) bool { return peer.Kind == "external" })
		for _, ch := range doc.Channels {
			base.Status.Peers = append(base.Status.Peers, api.PeerStatus{
				ID: ch.ID, Name: ch.Name, Kind: "external", BackendID: ch.BackendID, LastError: ch.LastError,
				Enabled: ch.Enabled, AutoApply: ch.AutoApply, RemoteRevocation: ch.RemoteRevocation, Revision: 1, LastSeen: now.Unix(),
			})
		}
	}
	if len(doc.SyncChannels) > 0 {
		base.Backends = make([]api.SyncBackendInfo, len(doc.SyncChannels))
		for i, backend := range doc.SyncChannels {
			base.Backends[i] = api.SyncBackendInfo{ID: backend.ID, ImplementationID: backend.ImplementationID, TransportKind: backend.TransportKind, State: backend.State, Pairing: backend.Pairing, ExternalChannels: backend.ExternalChannels}
		}
	}
	if len(doc.Pending) > 0 {
		base.Status.Pending = make([]api.PendingPeer, len(doc.Pending))
		for i, pending := range doc.Pending {
			base.Status.Pending[i] = pending.peer(now)
		}
	}
	if len(doc.Candidates) > 0 {
		base.Candidates = make([]api.Candidate, len(doc.Candidates))
		for i, candidate := range doc.Candidates {
			base.Candidates[i] = api.Candidate{ID: candidate.ID, Name: candidate.Name, BackendID: candidate.BackendID, IntroducedBy: []string{candidate.Introducer}, LastSeen: now.Unix()}
		}
	}
}

func (d seedDevice) peer(now time.Time) api.PeerStatus {
	out := api.PeerStatus{
		ID: d.ID, Name: d.Name, UserName: d.UserName, ReportedName: cmp.Or(d.ReportedName, d.Name),
		Fingerprint: d.Fingerprint, Connected: d.Online, DeviceInfo: parseDeviceInfo(d.Kind, d.OS), Revision: 1, LastSeen: now.Unix(),
	}
	for _, b := range d.Bindings {
		out.Bindings = append(out.Bindings, b.binding(now))
	}
	return out
}

func (p seedPending) peer(now time.Time) api.PendingPeer {
	out := api.PendingPeer{ID: p.ID, Name: p.Name, Fingerprint: p.Fingerprint, ByCode: p.ByCode, Time: now.Unix(), Revision: 1}
	for _, b := range p.Paths {
		out.Paths = append(out.Paths, b.binding(now))
		out.Bindings = append(out.Bindings, api.BindingApproval{ID: b.ID, Revision: 1})
	}
	return out
}

func (b seedBinding) binding(now time.Time) engineapi.DeviceBinding {
	return engineapi.DeviceBinding{
		ID: b.ID, InstanceID: b.InstanceID, State: b.State, SyncEnabled: b.SyncEnabled,
		Policy: engine.DefaultBindingSyncPolicy(), Connection: engineapi.Connection(b.Connection),
		ConnectionPath: b.ConnectionPath, LastError: b.LastError, LatencyMs: b.LatencyMs,
		LastCheckedMs: now.UnixMilli(), LastActiveMs: now.UnixMilli(), Revision: 1,
	}
}

func parseDeviceInfo(kind, osName string) *engineapi.DeviceInfo {
	kinds := map[string]engineapi.DeviceKind{"phone": engineapi.DeviceKindPhone, "unknown": engineapi.DeviceKindUnknown}
	systems := map[string]engineapi.DeviceOS{
		"macos": engineapi.DeviceOSMacOS, "darwin": engineapi.DeviceOSMacOS, "windows": engineapi.DeviceOSWindows,
		"linux": engineapi.DeviceOSLinux, "android": engineapi.DeviceOSAndroid, "ios": engineapi.DeviceOSiOS,
	}
	return &engineapi.DeviceInfo{
		Kind: cmp.Or(kinds[strings.ToLower(strings.TrimSpace(kind))], engineapi.DeviceKindComputer),
		OS:   cmp.Or(systems[strings.ToLower(strings.TrimSpace(osName))], engineapi.DeviceOSUnknown),
	}
}
