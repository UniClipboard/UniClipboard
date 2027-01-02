package mobilebench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
)

func TestD5SenderDiagnostic(t *testing.T) {
	for input, want := range map[string]string{
		"latency fixture: read audit\n":                      "D5 sender: read audit",
		"latency fixture: wrong completion: private details": "D5 sender: wrong completion",
		"latency fixture: read audit private details":        "",
		"unrelated output":                                   "",
	} {
		var diagnostic senderDiagnostic
		size, err := diagnostic.Write([]byte(input))
		var got string
		if diagnostic.failure != nil {
			got = diagnostic.failure.Error()
		}
		if err != nil || size != len(input) || got != want {
			t.Fatal("unexpected sender diagnostic")
		}
	}
}

func testSyncProof(t *testing.T) (Lab, syncProof) {
	t.Helper()
	build := Build{Bundle: pkg, Probe: "d5-local-derp-v1", Arch: "arm64", Configuration: "Release"}
	lab := Lab{Scenario: AndroidSync, Profile: "quick", Route: "derp", Builds: map[string]Build{"candidate": build}}
	pair := d5.Pair{Sender: d5.Digest([]byte("sender")), Receiver: d5.Digest([]byte("receiver"))}
	proof := syncProof{Pair: pair, Build: build, Route: lab.Route, Stopped: true, AndroidHome: "D1"}
	for sequence := 2; sequence <= 10; sequence++ {
		image, err := d5.PNG(sequence)
		if err != nil {
			t.Fatal(err)
		}
		proof.History = append(proof.History, d5.Entry{Origin: pair.Sender, SHA256: d5.Digest(image)})
	}
	var elapsed time.Duration
	point := func() observation {
		cpu := uint64(elapsed / 2)
		current := observation{elapsed, elapsed + time.Millisecond, []counter{
			{pkg, 11, 100, 10 << 20, &cpu},
			{pkg + ":sync", 12, 200, 20 << 20, &cpu},
		}}
		elapsed = current.End + interval
		return current
	}
	for range 11 {
		proof.Idle = append(proof.Idle, point())
	}
	last := proof.Idle[10]
	for range 3 {
		group := batch{Start: last.End, End: last.End + time.Second, Sync: []observation{last, point(), point()}}
		for range 3 {
			size := int64(4 << 20)
			group.Transfers = append(group.Transfers, d5.Delivery{
				CommitToReceipt: 250 * time.Millisecond, RelayBytes: &size, Target: pair.Receiver,
				Status: "sent", Receipt: "remote_received", Route: "p2p", Path: "derp",
			})
		}
		group.Recovery = []observation{group.Sync[2]}
		for range 6 {
			group.Recovery = append(group.Recovery, point())
		}
		last = group.Recovery[6]
		proof.Batches = append(proof.Batches, group)
	}
	return lab, proof
}

func TestD5Replay(t *testing.T) {
	lab, proof := testSyncProof(t)
	raw, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sync.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := lab.Replay("candidate", dir)
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []float64{2250, 100, 100, 100, 30, 30, 30, 0, 5010, 3006, 9018} {
		if values[index].Value != want {
			t.Fatalf("%s got %v want %v", values[index].Name, values[index].Value, want)
		}
	}
	if _, err := lab.Replay("candidate", dir); err == nil {
		t.Fatal("accepted reused round")
	}
	for name, change := range map[string]func(*syncProof){
		"missing home":    func(record *syncProof) { record.AndroidHome = "" },
		"welcome":         func(record *syncProof) { record.AndroidHome = "D0" },
		"pid":             func(record *syncProof) { record.Idle[1].Processes[1].PID++ },
		"recycled":        func(record *syncProof) { record.Idle[2].Processes[0].Start++ },
		"missing service": func(record *syncProof) { record.Idle[3].Processes = record.Idle[3].Processes[:1] },
		"missing sample":  func(record *syncProof) { record.Idle = append(record.Idle[:3], record.Idle[4:]...) },
		"no CPU":          func(record *syncProof) { record.Idle[4].Processes[0].CPU = nil },
		"no memory":       func(record *syncProof) { record.Idle[1].Processes[1].Bytes = 0 },
		"phase gap":       func(record *syncProof) { record.Batches[0].Recovery[0].End++ },
		"target":          func(record *syncProof) { record.Batches[2].Transfers[2].Target = record.Pair.Sender },
		"origin":          func(record *syncProof) { record.History[0].Origin = record.Pair.Receiver },
		"duplicate":       func(record *syncProof) { record.History[1] = record.History[0] },
		"extra":           func(record *syncProof) { record.History = append(record.History, record.History[0]) },
		"receipt":         func(record *syncProof) { record.Batches[0].Transfers[0].Receipt = "" },
		"timing":          func(record *syncProof) { record.Batches[0].Transfers[1].CommitToReceipt = time.Second },
		"unknown":         func(record *syncProof) { record.Batches[1].Transfers[0].Path = "" },
		"wrong path":      func(record *syncProof) { record.Batches[1].Transfers[0].Path = "direct" },
		"no bytes":        func(record *syncProof) { record.Batches[1].Transfers[0].RelayBytes = nil },
		"partial relay":   func(record *syncProof) { *record.Batches[1].Transfers[0].RelayBytes = 1024 },
		"cleanup":         func(record *syncProof) { record.Stopped = false },
	} {
		t.Run(name, func(t *testing.T) {
			var record syncProof
			if err := json.Unmarshal(raw, &record); err != nil {
				t.Fatal(err)
			}
			change(&record)
			if _, err := lab.validateSync("candidate", record); err == nil {
				t.Fatal("accepted invalid evidence")
			}
		})
	}
}

func TestD5RouteRequiresRelayEvidence(t *testing.T) {
	var forwarded int64
	event := d5.Delivery{Route: "p2p", Path: "direct", RelayBytes: &forwarded}
	groups := []batch{{Transfers: []d5.Delivery{event}}}
	if route(groups) != "direct" {
		t.Fatal("missing direct route")
	}
	forwarded = 1
	if route(groups) != "mixed" {
		t.Fatal("accepted relay traffic during direct send")
	}
	groups[0].Transfers[0].Path = ""
	if route(groups) != "unknown" {
		t.Fatal("inferred route without path observation")
	}
}
