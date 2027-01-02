package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type nearbyFixture struct {
	states    []string
	calls     []string
	decisions []api.Approval
}

func BenchmarkNearbyList(b *testing.B) {
	v := nearbyView{numbers: make(map[string]int)}
	s := engineapi.NearbyState{Status: "ready", Peers: []engineapi.NearbyPeer{
		{Handle: "a", Label: "Green Fox"}, {Handle: "b", Label: "Silver Cat"},
	}}
	b.ReportAllocs()
	for b.Loop() {
		v.rows(s)
	}
}

func TestNearbyCancel(t *testing.T) {
	for _, key := range []string{"q", "\x03", "\x04"} {
		f := &nearbyFixture{states: []string{"review"}}
		p := &sendPrompt{width: 80, out: io.Discard, in: bufio.NewReader(strings.NewReader(key)), ready: func() bool { return true }}
		_, err := nearbyWindow(t.Context(), f, p)
		if err == nil || len(f.decisions) != 0 || !slices.Equal(f.calls, []string{"open::", "close:w:"}) {
			t.Fatal(err, f.calls)
		}
	}
}

func (f *nearbyFixture) Nearby(_ context.Context, r engineapi.NearbyRequest) (engineapi.NearbyState, error) {
	f.calls = append(f.calls, r.Action+":"+r.Window+":"+r.Handle)
	if r.Action == "close" {
		return engineapi.NearbyState{}, nil
	}
	s := engineapi.NearbyState{Window: "w", Status: f.states[0], PeerID: "device", Peers: []engineapi.NearbyPeer{{Handle: "token", Label: "Fox"}}}
	f.states = f.states[1:]
	if s.Status == "conflict" && r.Action == "select" {
		return engineapi.NearbyState{}, &api.Error{Reason: string(engineapi.CodeConflict)}
	}
	if s.Status == "replaced" {
		s.Window = "other"
		s.Status = "connected"
	}
	return s, nil
}
func (f *nearbyFixture) Status(context.Context) (api.Status, error) {
	return api.Status{Pending: []api.PendingPeer{
		{ID: "other", LANRequestID: "wrong"},
		{ID: "device", LANRequestID: "request", Revision: 2, Fingerprint: "a b c d e f g h", Paths: []engineapi.DeviceBinding{{ID: "lan", InstanceID: engineapi.LANInstance, Revision: 3}, {ID: "other"}}},
	}}, nil
}
func (f *nearbyFixture) Approve(_ context.Context, id string, a api.Approval) (api.PeerStatus, error) {
	if id != "device" {
		panic("wrong peer")
	}
	f.decisions = append(f.decisions, a)
	return api.PeerStatus{}, nil
}

func TestNearbyWindow(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		states                 []string
		keys, result, decision string
	}{
		{"outbound", []string{"ready", "review", "review", "connected"}, "1\ny\n", "connected", "allow"},
		{"simultaneous", []string{"ready", "conflict", "review", "connected"}, "1\ny\n", "connected", "allow"},
		{"incoming", []string{"scanning", "review", "connected"}, "y\n", "connected", "allow"},
		{"decline", []string{"review"}, "n\n", "Pairing declined.", "reject"},
		{"one-sided", []string{"review", "expired"}, "y\n", "Nearby search expired.", "allow"},
		{"refresh", []string{"duplicate"}, "1\nr", "refresh", ""},
		{"back", []string{"ready"}, "b", "back", ""},
		{"replacement", []string{"scanning", "replaced"}, "", "Nearby session ended or was replaced.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &nearbyFixture{states: tc.states}
				var out bytes.Buffer
				keys := strings.NewReader(tc.keys)
				p := &sendPrompt{width: 80, out: &out, in: bufio.NewReader(io.LimitReader(keys, 2))}
				p.ready = func() bool {
					if len(f.calls) == 1 && tc.name == "incoming" || keys.Len() == 0 {
						time.Sleep(750 * time.Millisecond)
						return false
					}
					p.in.Reset(io.LimitReader(keys, 2))
					return true
				}
				result, err := nearbyWindow(t.Context(), f, p)
				if err != nil || result != tc.result || len(f.states) != 0 || f.calls[len(f.calls)-1] != "close:w:" {
					t.Fatalf("%q %v %v", result, err, f.calls)
				}
				if tc.name == "simultaneous" && !slices.Equal(f.calls, []string{"open::", "select:w:token", "status:w:", "status:w:", "close:w:"}) {
					t.Fatal(f.calls)
				}
				if (tc.name == "outbound" || tc.name == "simultaneous") != slices.Contains(f.calls, "select:w:token") {
					t.Fatal(f.calls)
				}
				if tc.decision == "" && len(f.decisions) != 0 || tc.decision != "" && len(f.decisions) != 1 {
					t.Fatal(f.decisions)
				}
				for _, a := range f.decisions {
					if !a.Valid() || a.LANAction != tc.decision || a.LANRequestID != "request" || a.Revision != 2 {
						t.Fatal(a)
					}
					if tc.decision == "allow" && (len(a.Bindings) != 1 || a.Bindings[0].ID != "lan" || a.Fingerprint != "a b c d e f g h") {
						t.Fatal(a)
					}
				}
				if tc.name == "outbound" && !strings.Contains(out.String(), "Waiting for the other device") {
					t.Fatal(out.String())
				}
			})
		})
	}
}

func TestNearbyStableSelection(t *testing.T) {
	v := nearbyView{numbers: map[string]int{}}
	state := engineapi.NearbyState{Status: "ready", Peers: []engineapi.NearbyPeer{{Handle: "a"}, {Handle: "b"}}}
	v.rows(state)
	state.Peers[0].Handle = "c"
	_, live := v.rows(state)
	if live[1] != "" || live[2] != "b" || live[3] != "c" {
		t.Fatal(live)
	}
	v.input = "y"
	v.reviewed = api.PendingPeer{LANRequestID: "old", Trusted: true}
	p := &sendPrompt{width: 80, out: io.Discard, in: bufio.NewReader(strings.NewReader("\nb")), ready: func() bool { return true }}
	action, _, err := v.prompt(t.Context(), p, engineapi.NearbyState{Status: "review"}, api.PendingPeer{LANRequestID: "new", Trusted: true})
	if err != nil || action != "back" {
		t.Fatal(action, err)
	}
}

func TestNearbyDropsQueuedApproval(t *testing.T) {
	for _, old := range []string{"", "previous"} {
		v := nearbyView{reviewed: api.PendingPeer{LANRequestID: old}}
		buffer := bufio.NewReader(strings.NewReader("y\n"))
		if _, err := buffer.Peek(2); err != nil {
			t.Fatal(err)
		}
		queue := "y\n"
		p := &sendPrompt{width: 80, out: io.Discard, in: buffer}
		p.flushInput = func() error {
			queue = ""
			return nil
		}
		p.ready = func() bool {
			buffer.Reset(strings.NewReader(queue + "b"))
			return true
		}
		action, _, err := v.prompt(t.Context(), p, engineapi.NearbyState{Status: "review"}, api.PendingPeer{LANRequestID: "new", Trusted: true})
		if err != nil || action != "back" {
			t.Fatal(action, err)
		}
	}
}

func TestNearbyNeedsVisibleReview(t *testing.T) {
	for _, initialHeight := range []int{3, 24} {
		height := initialHeight
		p := &sendPrompt{
			width: 79, out: io.Discard, in: bufio.NewReader(strings.NewReader("y\n")),
			size: func() (int, int, error) { return 80, height, nil },
			ready: func() bool {
				height = 3
				return true
			},
		}
		f := &nearbyFixture{states: []string{"review"}}
		_, err := nearbyWindow(t.Context(), f, p)
		if err == nil || !strings.Contains(err.Error(), "enlarge") || len(f.decisions) != 0 {
			t.Fatal(err, f.decisions)
		}
	}
}

func TestNearbyReviewAfterWidening(t *testing.T) {
	width := 80
	p := &sendPrompt{
		width: 19, out: io.Discard, in: bufio.NewReader(strings.NewReader("y\n")),
		size:  func() (int, int, error) { return width, 24, nil },
		ready: func() bool { return true },
	}
	v := nearbyView{}
	state := engineapi.NearbyState{Status: "review"}
	peer := api.PendingPeer{LANRequestID: "request", Fingerprint: "0000 1111 2222 3333 4444 5555 6666 7777"}
	action, _, err := v.prompt(t.Context(), p, state, peer)
	if err != nil || action != "allow" || p.width != 79 {
		t.Fatal(action, err, p.width)
	}
	width = 100
	action, _, err = v.confirmVisible(p, v.last, "allow")
	if err != nil || action != "status" || v.last != nil || v.reviewed.LANRequestID != "" {
		t.Fatal(action, err)
	}
}
