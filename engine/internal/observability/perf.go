// Package observability owns local diagnostic measurements and their projections.
package observability

import (
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

const (
	PerfInterval = 5 * time.Second
	perfCapacity = 1024
	perfGUI      = "system.gui"
	perfService  = "system.unicd"
	perfPanel    = "system.quick_panel"
	perfHelper   = "system.helper"
	perfCue      = "system.cue"
	perfStack    = "system.stack"
)

// PerfTracker keeps the sparse live readings. A process boundary adds a point
// for just that process, regardless of how many other plugins are installed.
type PerfTracker struct {
	writeMu, mu       sync.Mutex
	store             *audit.Recorder
	run               string
	generation        int64
	clock             perfClock
	seq               uint64
	axis              []*perfStamp
	records           map[string]*perfRecord
	hosts             map[string]int
	lastSample        time.Time
	pendingGUI        int
	active, completed *perfSession
	activity          func(string) (uint64, time.Duration)
}

type perfStamp struct {
	perfTime
	seq    uint64
	wallMs int64
}

type perfRecord struct {
	runtime string
	sampler procmetrics.Sampler
	points  []perfPoint
}

// Keep the chart cache compact. Identity belongs to the record, not each point.
type perfPoint struct {
	stamp                     *perfStamp
	pid                       int
	cpu                       float64
	memory, calls             uint64
	running, valid, supported bool
}

func (pt perfPoint) entry(id, runtime string) audit.PerfEntry {
	return audit.PerfEntry{ID: id, Runtime: runtime, PID: pt.pid, Running: pt.running,
		CPUPercent: pt.cpu, CPUValid: pt.valid, MemoryBytes: pt.memory, MemorySupported: pt.supported, Calls: pt.calls}
}

func (r *perfRecord) latest() perfPoint {
	if len(r.points) == 0 {
		return perfPoint{}
	}
	return r.points[len(r.points)-1]
}

func (r *perfRecord) stop(stamp *perfStamp) {
	r.sampler.Reset()
	r.points = perfAppend(r.points, perfPoint{stamp: stamp})
}

func perfAppend[T any](s []T, v T) []T {
	s = append(s, v)
	if len(s) > perfCapacity {
		clear(s[:1])
		return s[1:]
	}
	return s
}

func NewPerfTracker(activity func(string) (uint64, time.Duration)) *PerfTracker {
	return &PerfTracker{records: make(map[string]*perfRecord), hosts: make(map[string]int), activity: activity}
}

func (p *PerfTracker) Start(run string, store *audit.Recorder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run, p.store, p.generation = run, store, store.Generation()
	p.clock.start = time.Now()
}

func (p *PerfTracker) Stop() {
	u := p.update()
	defer u.commit()
	stamp := p.stamp()
	for _, r := range p.records {
		if r.latest().running {
			r.stop(stamp)
		}
	}
	u.emit(stamp, "stop")
	if p.active != nil {
		u.finishBackground("interrupted")
	}
}

func (p *PerfTracker) Clear(generation int64) {
	u := p.update()
	defer u.commit()
	p.generation = generation
	p.axis, p.completed, p.lastSample = nil, nil, time.Time{}
	for _, r := range p.records {
		r.points = nil
		r.sampler.Reset()
	}
	if p.active != nil {
		p.active = nil
		u.beginBackground()
	}
}

func (p *PerfTracker) Due() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Since(p.lastSample) >= 2*time.Second
}

type perfProbe = func(int) procmetrics.Snapshot

type perfReading struct {
	id, runtime string
	pid         int
	snap        procmetrics.Snapshot
}

func (d perfReading) registeredHost() bool {
	return d.id != perfService && strings.HasPrefix(d.id, "system.")
}

func (d perfReading) failed() bool {
	return d.snap.CPUStatus == procmetrics.StatusError && d.snap.MemoryStatus == procmetrics.StatusError
}

var perfRoleMap = map[string]string{
	"gui":         perfGUI,
	"helper":      perfHelper,
	"tray":        perfHelper,
	"quick_panel": perfPanel,
	"quick-panel": perfPanel,
	"cue":         perfCue,
	"stack":       perfStack,
}

func perfRole(role string) string {
	return perfRoleMap[strings.TrimSpace(role)]
}

// Return the PID whose boundary still needs a reading, or zero on a no-op.
func (p *PerfTracker) changeHost(id string, pid, expected int) int {
	u := p.update()
	defer u.commit()
	old := p.hosts[id]
	if pid <= 0 {
		if expected > 0 && expected != old {
			return 0
		}
		return old
	}
	if old == pid {
		return 0
	}
	if old > 0 {
		u.stopHost(p.detach(id))
	}
	if id == perfGUI {
		u.finishBackground("completed")
		p.pendingGUI = 0
	}
	p.hosts[id] = pid
	return pid
}

// SetHost applies registrations and conditional exits. Recheck membership
// after the OS probe so a late exit cannot remove a replacement.
func (p *PerfTracker) SetHost(role string, pid, expected int, probe perfProbe) bool {
	id := perfRole(role)
	if id == "" || expected < 0 {
		return false
	}
	starting := pid > 0
	pid = p.changeHost(id, pid, expected)
	if pid == 0 {
		return true
	}
	d := perfReading{id: id, runtime: "core", pid: pid, snap: probe(pid)}
	if starting && d.failed() {
		return true
	}
	now := time.Now()
	u := p.update()
	defer u.commit()
	if p.hosts[id] != pid {
		return true
	}
	kind := "boundary"
	if starting {
		kind = "start"
	}
	stamp := p.stamp()
	p.record(d, now, stamp)
	u.emit(stamp, kind)
	if !starting {
		u.stopHost(p.detach(id))
	}
	return true
}

func (p *PerfTracker) detach(id string) *perfRecord {
	if id == perfGUI {
		p.pendingGUI = p.hosts[id]
	}
	delete(p.hosts, id)
	return p.records[id]
}

func (u *perfUpdate) stopHost(r *perfRecord) {
	if r != nil {
		stamp := u.tracker.stamp()
		r.stop(stamp)
		u.emit(stamp, "stop")
	}
}

// SamplePerf takes a snapshot of host membership before calling plugin code
// or probing PIDs. Neither the SDK nor the tracker is locked during probes.
func SamplePerf[ID ~string](p *PerfTracker, instances map[ID]plugin.Plugin, probe perfProbe, now time.Time, tick bool) {
	p.mu.Lock()
	readings := make([]perfReading, 0, len(instances)+len(p.hosts)+1)
	pending := p.pendingGUI
	for id, pid := range p.hosts {
		readings = append(readings, perfReading{id: id, runtime: "core", pid: pid})
	}
	p.mu.Unlock()
	readings = append(readings, perfReading{id: perfService, runtime: "core", pid: os.Getpid()})
	for id, instance := range instances {
		if instance == nil {
			continue
		}
		d := perfReading{id: string(id), runtime: "builtin"}
		if proc, ok := instance.(interface{ ProcessPID() int }); ok {
			d.runtime, d.pid = "proc", proc.ProcessPID()
		} else if lua, ok := instance.(interface{ LuaPlugin() bool }); ok && lua.LuaPlugin() {
			d.runtime = "lua"
		}
		readings = append(readings, d)
	}
	slices.SortFunc(readings, func(a, b perfReading) int { return strings.Compare(a.id, b.id) })
	for i := range readings {
		if readings[i].pid > 0 {
			readings[i].snap = probe(readings[i].pid)
		}
	}
	var gui perfReading
	if pending > 0 {
		gui.snap = probe(pending)
	}

	p.applyReadings(readings, pending, gui, now, tick)
}

func (p *PerfTracker) applyReadings(readings []perfReading, pending int, gui perfReading, now time.Time, tick bool) {
	u := p.update()
	defer u.commit()
	p.lastSample = now
	kind := "boundary"
	if tick {
		kind = "tick"
	}
	stamp := p.stamp()
	var exited []*perfRecord
	for _, d := range readings {
		if d.registeredHost() && p.hosts[d.id] != d.pid {
			continue
		}
		if !p.record(d, now, stamp) {
			exited = append(exited, p.detach(d.id))
			if d.id == perfGUI {
				pending, gui = d.pid, d
			}
		}
	}
	u.emit(stamp, kind)
	for _, r := range exited {
		u.stopHost(r)
	}
	if pending > 0 && p.pendingGUI == pending && gui.failed() {
		p.pendingGUI = 0
		u.beginBackground()
	}
}

// A failed registered host gets its own terminal position after the current
// frame. Plugin process failures keep their row for a later restart.
func (p *PerfTracker) record(d perfReading, now time.Time, stamp *perfStamp) bool {
	r := p.records[d.id]
	if r == nil {
		r = &perfRecord{}
		p.records[d.id] = r
	} else if r.runtime != d.runtime || r.latest().pid != d.pid {
		r.sampler.Reset()
	}
	r.runtime = d.runtime
	calls, elapsed := p.activity(d.id)
	pt := perfPoint{stamp: stamp, pid: d.pid, calls: calls, running: true}
	snap := d.snap
	switch {
	case d.runtime != "core" && d.runtime != "proc":
		snap = procmetrics.Snapshot{Monotonic: now, CPUTime: elapsed.Seconds(), CPUStatus: procmetrics.StatusOK}
	case d.pid <= 0:
		pt.running = false
		r.sampler.Reset()
		r.points = perfAppend(r.points, pt)
		return true
	case d.failed() && d.registeredHost():
		return false
	default:
		pt.running = snap.CPUStatus == procmetrics.StatusOK || snap.MemoryStatus == procmetrics.StatusOK
		if snap.Monotonic.IsZero() {
			snap.Monotonic = now
		}
	}
	delta := r.sampler.SampleSnapshot(snap, PerfInterval)
	if pct, ok := delta.CPUPercent(); ok {
		pt.cpu, pt.valid = perfRound(pct), true
	}
	if delta.MemoryStatus == procmetrics.StatusOK {
		pt.memory, pt.supported = delta.MemoryFootprintBytes, true
	}
	r.points = perfAppend(r.points, pt)
	return true
}
