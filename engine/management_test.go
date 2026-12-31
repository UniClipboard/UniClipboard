package engine

import (
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

func TestManagementInputAndReveal(t *testing.T) {
	var state managementState
	r := managementRun{deadline: time.Now().Add(time.Minute)}
	defer r.interrupt()
	v := plugin.ManagementResult{Status: "running", Kind: "form", Step: "input", Digits: 6, Text: "code"}
	if !validManagementResult(v) {
		t.Fatal("form rejected")
	}
	r.update(&state, v)
	if r.snapshot.Text != "" || r.snapshot.Step == "input" {
		t.Fatal("public step leaked private data")
	}
	if _, err := r.reveal(r.snapshot.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reveal(r.snapshot.Revision); err == nil {
		t.Fatal("repeated reveal")
	}
	for _, s := range []string{"000001", "１２３４５６", "0000", "abcdef", "1234567"} {
		if validSubmission(v, s) != (s == "000001") {
			t.Fatal("invalid form validation")
		}
	}
	if validSubmission(plugin.ManagementResult{Kind: "display", Poll: true}, "") {
		t.Fatal("poll accepted submit")
	}
	if validManagementResult(plugin.ManagementResult{Status: "running", Step: "x", Kind: "register"}) {
		t.Fatal("plugin impersonated host")
	}
}

func TestManagementChannelReservation(t *testing.T) {
	const id api.PluginID = "test.channel"
	var m managementState
	if !m.reservePairing(id) || m.reservePairing(id) {
		t.Fatal("duplicate reservation")
	}
	m.releasePairing(id)
	r := &managementRun{channelAllowed: true, candidate: &plugin.ChannelCandidate{Name: "test"}}
	r.snapshot.Status = "running"
	m.subjects = map[api.PluginID]*managementSubject{id: {runs: map[string]*managementRun{"run": r}}}
	if m.reservePairing(id) {
		t.Fatal("CLI overlapped interactive consent")
	}
	r.interrupt()
	if r.candidate != nil || !m.reservePairing(id) {
		t.Fatal("interrupted operation retained authorization")
	}
}

func BenchmarkManagementFormSubmit(b *testing.B) {
	v := plugin.ManagementResult{Kind: "form", Digits: 6}
	req := plugin.ManagementRequest{Input: "001234"}
	b.ReportAllocs()
	for b.Loop() {
		if !validSubmission(v, req.Input) || requestIdentity(req, [32]byte{}).Input == req.Input {
			b.Fatal("form input retained")
		}
	}
}
