package engine_test

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/wire"
)

// Losing a receipt must not convert a new file submission into a lookup
// of the earlier transfer, even when both share the same history item.
func TestNearbyRepeatedFileEndToEnd(t *testing.T) {
	fixture, ok := any(new(lan.Transport)).(interface {
		ControlFaultForTest(func(string, *wire.LANControl) bool)
	})
	if !ok || os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires nearby-control.py and two isolated local Engines")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	m := &nearbyMultiRun{t: t, ctx: ctx}
	t.Cleanup(m.save)
	from, to := m.start("sender"), m.start("receiver")
	m.pair(from, to)
	var mu sync.Mutex
	var offers, queries []string
	var attempts, closed int
	fixture.ControlFaultForTest(func(stage string, f *wire.LANControl) bool {
		mu.Lock()
		defer mu.Unlock()
		switch stage {
		case "upload-busy":
			attempts++
			return attempts == 4
		case "receiver-busy":
			return attempts == 6
		case "pre-write":
			if attempts == 5 {
				closed++
				return true
			}
		case wire.LANOffer:
			offers = append(offers, f.TransferID)
		case wire.LANResultQuery:
			queries = append(queries, f.TransferID)
		case wire.LANComplete:
			return len(offers) == 1 && len(queries) <= 1 || len(offers) == 3 && len(queries) <= 2
		}
		return false
	})
	defer fixture.ControlFaultForTest(nil)
	send := func(name string) nearbyMultiSend {
		data := bytes.Repeat([]byte("payload"), 1024)
		return m.send(from, name, api.ContentInput{Files: []api.FileInput{
			{Name: "repeat.bin", Size: int64(len(data)), Reader: bytes.NewReader(data)},
		}}, "", to)
	}
	first := send("missing-receipt")
	m.finish(first, to, api.CodeTimeout)
	second := send("fresh-submission")
	m.finish(second, nil, "")
	third := send("unconfirmed-again")
	m.finish(third, to, api.CodeTimeout)
	busy := send("busy-before-offer")
	m.finish(busy, to, api.CodeResourceExhausted)
	unwritten := send("closed-before-write")
	m.finish(unwritten, to, api.CodeLANUnreachable)
	rejected := send("rejected-before-data")
	m.finish(rejected, to, api.CodeResourceExhausted)
	retry := m.send(from, "recover-previous-receipt", api.ContentInput{}, third.history, to)
	m.finish(retry, nil, "")
	mu.Lock()
	defer mu.Unlock()
	m.record("closed=%d offers=%d queries=%d adoptions=%d", closed, len(offers), len(queries), to.adopted.Load())
	if first.history != second.history || first.op == second.op || third.history != first.history ||
		busy.history != first.history || unwritten.history != first.history ||
		rejected.history != first.history || retry.history != first.history {
		t.Fatal("expected separate sends under the same history item")
	}
	if closed != 2 {
		t.Fatal("expected one replacement for an unavailable stream before writing")
	}
	if len(offers) != 4 || offers[0] == offers[1] || offers[1] == offers[2] || offers[0] == offers[2] ||
		offers[2] == offers[3] || to.adopted.Load() != 3 {
		t.Fatal("each admitted submission must deliver a distinct transfer exactly once")
	}
	if len(queries) != 3 || queries[0] != offers[0] || queries[1] != offers[2] || queries[2] != offers[2] {
		t.Fatal("an admission failure erased the previous recovery record")
	}
}

// Query the same retained receipt on three authenticated streams. Only the
// original approved sender may see it. Keep transfer IDs in process.
func TestNearbyReceiptScopeEndToEnd(t *testing.T) {
	fixture, ok := any(new(lan.Transport)).(interface {
		ControlFaultForTest(func(string, *wire.LANControl) bool)
	})
	if !ok || os.Getenv("UNIC_LAN_E2E") != "1" || os.Getenv("UNIC_NEARBY_ROLE") != "" {
		t.Skip("requires nearby-control.py and three isolated local Engines")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	m := &nearbyMultiRun{t: t, ctx: ctx}
	t.Cleanup(m.save)
	receiver, original, other := m.start("inbox"), m.start("original"), m.start("other")
	m.pair(receiver, original)
	m.pair(receiver, other)
	var mu sync.Mutex
	var retained string
	var offers, queries, refused, recovered int
	fixture.ControlFaultForTest(func(stage string, f *wire.LANControl) bool {
		mu.Lock()
		defer mu.Unlock()
		switch stage {
		case wire.LANOffer:
			offers++
			if retained == "" {
				retained = f.TransferID
			}
		case wire.LANResultQuery:
			queries++
			// All queries use one ID. The identity and grant come from the
			// real independently authenticated stream in each case.
			f.TransferID = retained
		case wire.LANComplete:
			if queries == offers {
				recovered++
				return false
			}
			return true // Lose only the initial receipt for each file.
		case wire.LANAccept:
			if !f.Accept && f.TransferID == retained && f.Reason == string(lan.Rejected) {
				refused++
			}
		}
		return false
	})
	defer fixture.ControlFaultForTest(nil)
	send := func(p *nearbyMultiPeer, name string, allowed bool) {
		src := p.source(t, name, false)
		job := m.send(p, name, src.input(), "", receiver)
		if allowed {
			m.finish(job, nil, "")
		} else {
			m.finish(job, receiver, api.CodeTimeout)
		}
		src.check(t, 1, 1)
	}
	send(original, "owner", true)
	send(other, "different-peer", false)
	m.unpair(receiver, original)
	m.pair(receiver, original)
	send(original, "new-approval", false)
	mu.Lock()
	defer mu.Unlock()
	m.record("offers=%d queries=%d recovered=%d refused=%d adoptions=%d", offers, queries, recovered, refused, receiver.adopted.Load())
	if offers != 3 || queries != 3 || recovered != 1 || refused != 2 || receiver.adopted.Load() != 3 {
		t.Fatal("receipt escaped the original approval or a body repeated")
	}
}

func (m *nearbyMultiRun) unpair(receiver, original *nearbyMultiPeer) {
	for _, ends := range [][2]*nearbyMultiPeer{{original, receiver}, {receiver, original}} {
		dev, err := ends[0].GetDevice(m.ctx, string(ends[1].id))
		m.check("read old authorization", err)
		m.check("remove authorization", ends[0].UnpairDevice(m.ctx, api.UnpairDeviceRequest{ID: dev.ID, ExpectedRevision: dev.Revision}))
	}
}
