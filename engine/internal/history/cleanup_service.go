package history

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/observability"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin"
)

// MaintainerConfig wires History's retention, cleanup, sweep, and clipboard
// cache reconciliation owner.
type MaintainerConfig struct {
	Runtime         *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events          *events.Stream[events.Kind, events.ObjectRef]
	Policy          *syncpolicy.Store
	Records         *Records
	Obs             *observability.Service
	OnObserver      func(event string, ids ...string)
	SweepLAN        func()
	RetryCandidates func()
}

// Maintainer owns history retention cleanup, periodic expiry sweeps, and
// default file-cache reconciliation.
type Maintainer struct {
	rt              *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	ev              *events.Stream[events.Kind, events.ObjectRef]
	pol             *syncpolicy.Store
	hist            *Records
	obs             *observability.Service
	onObserver      func(event string, ids ...string)
	sweepLAN        func()
	retryCandidates func()
}

// NewMaintainer constructs History's cleanup and sweep coordinator.
func NewMaintainer(cfg MaintainerConfig) *Maintainer {
	return &Maintainer{
		rt:              cfg.Runtime,
		ev:              cfg.Events,
		pol:             cfg.Policy,
		hist:            cfg.Records,
		obs:             cfg.Obs,
		onObserver:      cfg.OnObserver,
		sweepLAN:        cfg.SweepLAN,
		retryCandidates: cfg.RetryCandidates,
	}
}

// RetentionLocked builds History's retention view from current settings.
func (m *Maintainer) RetentionLocked() Retention {
	r := Retention{Records: m.hist, CleanupSettings: m.pol.Settings.History}
	if m.pol.MigrationMode {
		r.AutoCleanup = false
	}
	return r
}

func (m *Maintainer) auditEvictions(generation int64, evictions []Eviction) []string {
	counts := make(map[string]int)
	ids := make([]string, len(evictions))
	for i, eviction := range evictions {
		ids[i] = eviction.ID
		counts[eviction.Reason]++
		m.obs.RecordHistoryRemoval(m.obs.Recorder().HistoryRef(generation, eviction.ID), eviction.Reason)
	}
	for _, reason := range []string{audit.ReasonHistoryRetention, audit.ReasonHistoryCountLimit, audit.ReasonHistoryStorageLimit} {
		m.obs.RecordHistoryCleanup(generation, counts[reason], reason)
	}
	return ids
}

// RecordEvictions audits and notifies observers for evictions committed inline.
func (m *Maintainer) RecordEvictions(generation int64, evictions []Eviction) {
	if len(evictions) != 0 {
		m.notifyObservers(plugin.EventDeleted, m.auditEvictions(generation, evictions)...)
	}
}

// Cleanup runs scheduled retention cleanup.
func (m *Maintainer) Cleanup() {
	if m.hist == nil {
		return
	}
	m.Evict(0)
}

// Evict reclaims history storage for live reservations or scheduled cleanup.
func (m *Maintainer) Evict(shortfall int64) bool {
	generation := m.obs.Generation()
	m.hist.Writer.Lock()
	changes := m.RetentionLocked().CleanupLocked(shortfall)
	if changes != nil {
		m.hist.ReleaseChangesLocked(changes)
	}
	m.hist.Writer.Unlock()
	if changes == nil || len(changes.Evictions) == 0 {
		return false
	}
	ids := m.auditEvictions(generation, changes.Evictions)
	m.Changed(ids...)
	m.notifyObservers(plugin.EventDeleted, ids...)
	return true
}

// ReconcileClipboardFiles pins only default-cache paths currently on the clipboard.
func (m *Maintainer) ReconcileClipboardFiles(ctx context.Context, paths []string) error {
	release, err := m.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return err
	}
	defer release()
	if m.hist.content.Cache.Reconcile(paths) {
		m.Cleanup()
		m.hist.content.ReserveWithReclaim(0, m.Evict)
	}
	m.hist.content.Cache.Reap()
	return nil
}

// SweepExpired expires overdue history rows and drops their retired blobs.
func (m *Maintainer) SweepExpired() []string {
	m.hist.Writer.Lock()
	defer m.hist.Writer.Unlock()
	expired, retired := m.hist.ExpireLocked()
	m.hist.DropRetiredBlobs(retired)
	return expired
}

// SweepTick runs one periodic history expiry, cache reap, LAN sweep, and candidate retry tick.
func (m *Maintainer) SweepTick() {
	m.rt.Lock()
	if m.rt.Phase() != lifecycle.LifecycleRunning {
		m.rt.Unlock()
		return
	}
	m.rt.Workers.Add(1)
	auditGen := m.obs.Generation()
	m.rt.Unlock()
	defer m.rt.Workers.Done()

	expired := m.SweepExpired()
	m.obs.RecordExpiredHistory(auditGen, expired)
	m.hist.content.Cache.Reap()
	m.Cleanup()
	if m.sweepLAN != nil {
		m.sweepLAN()
	}
	m.rt.Lock()
	if len(expired) > 0 {
		m.ev.Publish(historyRefs(expired), events.History)
	}
	if m.rt.Phase() == lifecycle.LifecycleRunning {
		m.hist.Schedule(m.SweepTick)
	}
	m.rt.Unlock()
	m.notifyObservers(plugin.EventExpired, expired...)
	if m.retryCandidates != nil {
		m.retryCandidates()
	}
}

// Changed emits an EventHistory commit for the specified history record IDs.
func (m *Maintainer) Changed(historyIDs ...string) {
	m.rt.Lock()
	m.ev.Publish(historyRefs(historyIDs), events.History)
	m.rt.Unlock()
}

func (m *Maintainer) notifyObservers(event string, ids ...string) {
	if m.onObserver != nil {
		m.onObserver(event, ids...)
	}
}

func historyRefs(historyIDs []string) []events.ObjectRef {
	refs := make([]events.ObjectRef, len(historyIDs))
	for i, id := range historyIDs {
		refs[i] = events.ObjectRef{Type: "history", ID: id}
	}
	return refs
}
