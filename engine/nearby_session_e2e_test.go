package engine_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

// Reuse the multi-peer host driver. Pairing, queues, reconnect and file
// delivery run normally. No driver can provide an ID or a new approval.
func TestNearbySessionFilesEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires private local peers")
	}
	dials, ok := any(new(landirect.PeerEndpoint)).(interface{ NearbyDialsForTest() (int64, int64) })
	if !ok {
		t.Skip("requires nearby-control.py")
	}
	for _, mode := range []string{"withdraw", "replace", "reapprove", "generation", "suspend"} {
		for _, sender := range []string{"left", "right"} {
			t.Run(mode+"/"+sender, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				m := &nearbyMultiRun{t: t, ctx: ctx}
				t.Cleanup(m.save)
				if mode == "withdraw" {
					t.Setenv("UNIC_NEARBY_QUIET", "1")
				}
				a, b := m.start("left"), m.start("right")
				m.pair(a, b)
				if sender == "right" {
					a, b = b, a
				}
				m.record("mode=%s sender=%s", mode, sender)
				switch mode {
				case "withdraw":
					m.withdrawHints(a, b, dials.NearbyDialsForTest)
				case "replace", "reapprove":
					m.replaceQueued(a, b, mode == "reapprove")
				case "generation", "suspend":
					m.retireDuringPull(a, b, mode == "generation")
				}
			})
		}
	}
}

func (m *nearbyMultiRun) withdrawHints(a, b *nearbyMultiPeer, dials func() (int64, int64)) {
	t := m.t
	count, withdraw := a.ObserveTwiceForTest(m.ctx, b.Engine)
	if count == nil {
		t.Fatal("missing primary endpoint")
	}
	defer withdraw()
	if count() != 1 {
		t.Fatal("duplicate observations did not converge")
	}
	sameA, sameB := a.StopNearbyListenerForTest(string(b.id)), b.StopNearbyListenerForTest(string(a.id))
	if sameA == nil || sameB == nil {
		t.Fatal("missing authorized primary")
	}
	control, data := dials()
	one := a.source(t, "forward", false)
	m.finish(m.send(a, "forward", one.input(), "", b), nil, "")
	withdraw()
	if count() != 0 {
		t.Fatal("observation survived withdrawal")
	}
	m.check("notify without changing LAN", a.NotifyNetworkChanged(m.ctx))
	two := b.source(t, "reverse", false)
	m.finish(m.send(b, "reverse", two.input(), "", a), nil, "")
	time.Sleep(time.Second)
	after, pulls := dials()
	m.record("observations=2 endpoints=1 withdrawn=true listeners=0 control_dials=%d data_dials=%d window_ms=1000", after-control, pulls-data)
	if !sameA() || !sameB() || control != after || pulls-data != 2 {
		t.Fatal("file did not stay on original primary")
	}
	for _, source := range []*nearbyMultiSource{one, two} {
		source.check(t, 1, 1)
	}
	m.verify(a, nearbyMultiCounts{sends: 1, starts: 1, history: 2}, two)
	m.verify(b, nearbyMultiCounts{sends: 1, starts: 1, history: 2}, one)
}

// Keep the first queue job after its authenticated receipt. The next
// submission must resolve its own current socket only when the queue drains.
func (m *nearbyMultiRun) replaceQueued(a, b *nearbyMultiPeer, reapprove bool) {
	t := m.t
	fixture := any(new(lan.Transport)).(interface {
		ControlFaultForTest(func(string, *wire.LANControl) bool)
	})
	ready, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	fixture.ControlFaultForTest(func(stage string, _ *wire.LANControl) bool {
		if stage == "released" {
			first.Do(func() {
				close(ready)
				select {
				case <-release:
				case <-m.ctx.Done():
				}
			})
		}
		return false
	})
	defer fixture.ControlFaultForTest(nil)
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	one := a.source(t, "first", false)
	firstJob := m.send(a, "first", one.input(), "", b)
	select {
	case <-ready:
	case <-m.ctx.Done():
		t.Fatal("no receipt barrier")
	}
	if b.adopted.Load() != 1 {
		t.Fatal("first file missing at barrier")
	}
	two := a.source(t, "waiting", false)
	second := m.send(a, "waiting", two.input(), "", b)
	if m.operation(second).Targets[0].State != api.TargetQueued {
		t.Fatal("missing queued target")
	}
	two.check(t, 0, 0)
	if reapprove {
		m.unpair(a, b)
		m.pair(a, b)
	} else {
		passive := b.DropNearbyForTest(string(a.id), false)
		active := a.DropNearbyForTest(string(b.id), true)
		if passive == nil || active == nil {
			t.Fatal("lost initial primary")
		}
		m.wait("same authorization on a new socket", func() bool { return active() && passive() })
	}
	two.check(t, 0, 0)
	resume()
	m.finish(firstJob, nil, "")
	one.check(t, 1, 1)
	if reapprove {
		m.finish(second, b, api.CodePermissionDenied)
		time.Sleep(time.Second)
		two.check(t, 0, 0)
		m.verify(b, nearbyMultiCounts{history: 1}, one)
		m.record("new_grant=true queued_bytes=0 additional_commits=0 window_ms=1000")
		return
	}
	m.finish(second, nil, "")
	time.Sleep(time.Second)
	two.check(t, 1, 1)
	m.verify(b, nearbyMultiCounts{history: 2}, one, two)
	m.verify(a, nearbyMultiCounts{sends: 2, starts: 2, history: 2})
	m.record("same_grant=true starts=2 commits=2 receipts=2 window_ms=1000")
}

func (m *nearbyMultiRun) retireDuringPull(a, b *nearbyMultiPeer, generation bool) {
	t := m.t
	paused := a.source(t, "paused", true)
	job := m.send(a, "interrupted", paused.input(), "", b)
	m.held(job, paused)
	previous := a.DropNearbyForTest(string(b.id), false)
	if previous == nil {
		t.Fatal("missing initial connection")
	}
	if generation {
		// Change only the presence driver's interface comparison. The SDK owns
		// retirement, stopping streams and rediscovery on the same real LAN.
		t.Setenv("UNIC_NEARBY_CHANGED_LINK", "1")
		m.check("notify local link replacement", b.NotifyNetworkChanged(m.ctx))
	} else {
		m.check("suspend receiver", b.SetRuntimeState(m.ctx, api.RuntimeSuspended))
	}
	m.wait("old job terminated", func() bool { return m.operation(job).Done() && paused.active.Load() == 0 })
	paused.release()
	dst := m.operation(job).Targets[0]
	if dst.Error == nil || dst.ReceiptStage != "" || dst.State != api.TargetFailed {
		t.Fatal("old target completed")
	}
	if !generation {
		m.check("resume receiver", b.SetRuntimeState(m.ctx, api.RuntimeActive))
	}
	m.wait("authorized replacement", previous)
	time.Sleep(time.Second)
	paused.check(t, 1, 0)
	if b.adopted.Load() != 0 || nearbyDataSnapshot(m.ctx, t, b.Engine, b.inbox).history != 0 {
		t.Fatal("retired generation published")
	}
	fresh := a.source(t, "fresh", false)
	m.finish(m.send(a, "fresh", fresh.input(), "", b), nil, "")
	fresh.check(t, 1, 1)
	if b.adopted.Load() != 1 || nearbyDataSnapshot(m.ctx, t, b.Engine, b.inbox).history != 1 {
		t.Fatal("expected only the fresh receive")
	}
	m.record("old_code=%s old_bytes=0 old_commits=0 new_commits=1 window_ms=1000", dst.Error.Code)
}
