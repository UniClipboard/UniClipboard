//go:build unic_e2e

package engine

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
)

// Both transports share a single virtual wire. Model the extra hop on the
// Tailcat test socket only, so the two reachability probes have distinct RTTs.
type avdTailcat struct{ *fakeNet }
type avdListener struct{ net.Listener }
type avdConn struct{ net.Conn }

func (c avdConn) Write(p []byte) (int, error) {
	time.Sleep(35 * time.Millisecond)
	return c.Conn.Write(p)
}

func (l avdListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return avdConn{c}, nil
}

func (a avdTailcat) Dial(ctx context.Context, addr string) (net.Conn, error) {
	c, err := a.fakeNet.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	return avdConn{c}, nil
}

// TestInviteAVDWorker is driven over a private pipe. Never log the input,
// ticket, device snapshot or synthetic clipboard. The harness supplies a
// single OS-assigned interface because the Windows lab link is layer 3.
func TestInviteAVDWorker(t *testing.T) {
	if os.Getenv("UNIC_AVD_WORKER") != "1" {
		t.Skip("requires isolated AVD controller")
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var init struct {
		Prefix string
		Index  int
		Name   string
	}
	if in.Decode(&init) != nil {
		t.Fatal("private link")
	}
	prefix, err := netip.ParsePrefix(init.Prefix)
	if err != nil || !prefix.Addr().IsPrivate() || prefix.Bits() != 30 || init.Index <= 0 {
		t.Fatal("lab subnet")
	}
	landirect.RegisterAndroidLANInterfaces(func() []landirect.AndroidLANInterface {
		return []landirect.AndroidLANInterface{{Name: init.Name, Index: init.Index, Addresses: []string{init.Prefix}}}
	})
	ln, err := net.Listen("tcp4", net.JoinHostPort(prefix.Addr().String(), "0"))
	if err != nil {
		t.Fatal("lab listener")
	}
	defer ln.Close()
	link := &fakeNet{addr: ln.Addr().String(), ln: avdListener{ln}}
	dir := t.TempDir()
	e, err := New(bg, Options{DataDir: dir, Plugins: []api.PluginInstance{{Plugin: tailcat.NewOn(avdTailcat{link}), Builtin: true}}})
	if err != nil {
		t.Fatal("engine")
	}
	defer e.Close(bg)
	n := node{e, link, dir}
	start(t, n)
	reply := func(v any) {
		if out.Encode(v) != nil {
			t.Fatal("pipe")
		}
	}
	reply("started")
	var requested string
	for {
		var cmd struct{ Action, Value string }
		if in.Decode(&cmd) != nil {
			t.Fatal("controller disconnected")
		}
		devices, err := e.ListDevices(bg)
		if err != nil || len(devices) > 1 {
			t.Fatal("unexpected peer set")
		}
		var d api.Device
		if len(devices) == 1 {
			d = devices[0]
		}
		if d.LANRequestID != "" {
			if !d.LANRequestAutomatic || (requested != "" && requested != d.LANRequestID) {
				t.Fatal("unexpected review")
			}
			requested = d.LANRequestID
		}
		switch cmd.Action {
		case "stop":
			reply("stopped")
			return
		case "ticket":
			ticket, err := e.ExportPairingTicket(bg)
			if err != nil {
				t.Fatal("export")
			}
			reply(ticket.Ticket)
			continue
		case "join":
			op, err := e.JoinByTicket(bg, api.JoinTicketRequest{RequestID: "join", Ticket: cmd.Value})
			if err != nil {
				t.Fatal("join")
			}
			waitOp(t, e, op, api.PhaseSucceeded)
		case "approve":
			if d.Fingerprint == "" || d.Fingerprint != cmd.Value || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != "builtin.tailcat" {
				t.Fatal("fingerprint or path mismatch")
			}
			trusted, err := e.TrustDevice(bg, api.TrustDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint})
			if err != nil {
				t.Fatal("trust")
			}
			b := trusted.Bindings[0]
			if _, err = e.AuthorizeBinding(bg, api.BindingRequest{ID: b.ID, ExpectedRevision: b.Revision}); err != nil {
				t.Fatal("authorize")
			}
		case "state":
			reply(d)
			continue
		case "enable":
			caps, err := e.GetCapabilities(bg)
			if err != nil {
				t.Fatal("capabilities")
			}
			h := caps.Host
			h.AutoLANReview = true
			if e.UpdateHostCapabilities(bg, h) != nil {
				t.Fatal("enable")
			}
		case "allow", "cancel", "reject":
			if !d.LANRequestAutomatic || d.LANRequestID == "" || d.LANRequestID != cmd.Value {
				t.Fatal("stale")
			}
			req := api.LANDecision{Action: cmd.Action, RequestID: d.LANRequestID, Approval: api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}}
			if cmd.Action == "allow" {
				for _, b := range d.Bindings {
					if b.InstanceID == api.LANInstance {
						req.Approval.Bindings = []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}
					}
				}
			}
			if e.DecideLAN(bg, req) != nil {
				t.Fatal("decision")
			}
		case "remove":
			found := false
			for _, b := range d.Bindings {
				if b.InstanceID == api.LANInstance {
					found = true
					if e.RemoveBinding(bg, api.BindingRequest{ID: b.ID, ExpectedRevision: b.Revision}) != nil {
						t.Fatal("remove")
					}
				}
			}
			if !found {
				t.Fatal("absent")
			}
		case "send":
			h := importText(t, e, cmd.Value)
			op := waitSend(t, e, commitQueued(t, e, h))
			_ = e.ReleaseContent(bg, h.LeaseID)
			if op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived {
				t.Fatal("receipt")
			}
			reply(op.Targets[0].TransportRoute)
			continue
		case "received":
			rows := received(e)
			page, err := e.ListHistory(bg, api.ListHistoryRequest{})
			if err != nil || len(rows) == 0 || len(page.Items) != len(rows) {
				t.Fatal("history")
			}
			matches := 0
			for _, r := range rows {
				if string(r.PeerID) != d.ID || len(r.Content.Parts) != 1 {
					t.Fatal("source")
				}
				h, err := e.RetainContent(bg, r.Content.ID)
				if err != nil {
					t.Fatal("retain")
				}
				if readAll(t, e, h.LeaseID, r.Content.Parts[0].ID) == cmd.Value {
					matches++
				}
				e.ReleaseContent(bg, h.LeaseID)
			}
			if matches != 1 {
				t.Fatal("content")
			}
			reply(len(rows))
			continue
		default:
			t.Fatal("action")
		}
		reply("ok")
	}
}
