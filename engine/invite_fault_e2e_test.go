//go:build unic_e2e

package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/store"
)

func TestInviteFaultEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs a LAN interface")
	}
	for _, mode := range []string{"duplicate", "drop-proof", "drop-proofs", "reapprove", "cut-again", "cancel-retry", "late-vote"} {
		t.Run(mode, func(t *testing.T) {
			a, b := pairedPair(t, nil)
			if selfID(a.e) > selfID(b.e) {
				a, b = b, a
			}
			for _, n := range []node{a, b} {
				dir := filepath.Join(n.dir, "invite-e2e")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "armed"), []byte(mode), 0600); err != nil {
					t.Fatal(err)
				}
			}
			restartReviewed(t, &a, &b, false)
			enableReviews(t, a, b)
			events := func(n node) string {
				data, _ := os.ReadFile(filepath.Join(n.dir, "invite-e2e", "events"))
				return string(data)
			}
			eventually(t, "automatic probe gate", func() bool { return strings.Contains(events(a), " start\n") })
			for _, pair := range [][2]node{{a, b}, {b, a}} {
				d, ok := listedDevice(pair[0], pair[1])
				if !ok || d.LANRequestID != "" || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != "builtin.tailcat" {
					t.Fatal("expected existing Tailcat-only pair")
				}
			}
			if err := os.WriteFile(filepath.Join(a.dir, "invite-e2e", "release"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			ar, br := lanReview(t, a, b, true, false), lanReview(t, b, a, true, false)
			retry := mode == "reapprove" || mode == "cut-again"
			beforeA, _ := listedDevice(a, b)
			beforeB, _ := listedDevice(b, a)
			start := time.Now()
			noLAN := func(reviews int) {
				t.Helper()
				for _, pair := range [][2]node{{a, b}, {b, a}} {
					eventually(t, "no pending or authorized LAN binding", func() bool {
						_, err := pair[0].e.st.InstanceBinding(pair[1].e.ident.DeviceID(), store.LANInstance)
						return errors.Is(err, store.ErrBindingNotFound)
					})
					x, ok := listedDevice(pair[0], pair[1])
					if !ok || len(x.Bindings) != 1 || x.Bindings[0].InstanceID != "builtin.tailcat" || x.Bindings[0].State != store.BindingAuthorized || x.LANRequestID != "" || strings.Count(events(pair[0]), " review\n") != reviews {
						t.Fatal("unexpected prompt, authorization or lost Tailcat trust")
					}
				}
			}
			if mode == "late-vote" {
				if a.e.DecideLAN(bg, ar) != nil {
					t.Fatal("first vote")
				}
				eventually(t, "cut before second vote", func() bool { return strings.Contains(events(b), " paused\n") })
				if b.e.DecideLAN(bg, br) == nil {
					t.Fatal("accepted vote after stream failure")
				}
				if err := os.WriteFile(filepath.Join(b.dir, "invite-e2e", "release"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				eventually(t, "retired after late vote", func() bool {
					return strings.Contains(events(a), " retired\n") && strings.Contains(events(b), " retired\n")
				})
				for _, n := range []node{a, b} {
					if strings.Contains(events(n), " reconnecting\n") || strings.Contains(events(n), " ready\n") {
						t.Fatal("late vote restarted approval")
					}
				}
				noLAN(1)
				writeReceiveE2EReceipt(t, "late-vote.json", map[string]any{"stale_rejected": true, "grants": 0})
				return
			}
			if a.e.DecideLAN(bg, ar) != nil || b.e.DecideLAN(bg, br) != nil {
				t.Fatal("bilateral decision")
			}
			if mode == "cancel-retry" {
				eventually(t, "both waiting", func() bool {
					return strings.Contains(events(a), " reconnecting\n") && strings.Contains(events(b), " reconnecting\n")
				})
				ar.Action = "cancel"
				ar.Approval.Bindings = nil
				if a.e.DecideLAN(bg, ar) != nil {
					t.Fatal("cancel during delay")
				}
				eventually(t, "both withdrawn", func() bool {
					return strings.Contains(events(a), " retired\n") && strings.Contains(events(b), " retired\n")
				})
				noLAN(1)
				writeReceiveE2EReceipt(t, "cancel-retry.json", map[string]any{"reviews": 1, "grants": 0, "withdrawn": true})
				return
			}
			if retry {
				end := time.Now().Add(25 * time.Second)
				for strings.Count(events(a), " review\n") < 2 || strings.Count(events(b), " review\n") < 2 {
					if time.Now().After(end) {
						t.Fatal("no bilateral reapproval after interrupted echo")
					}
					time.Sleep(50 * time.Millisecond)
				}
				if time.Since(start) < 15*time.Second {
					t.Fatal("early reapproval")
				}
				for _, pair := range []struct {
					local, remote node
					old           api.Device
					vote          api.LANDecision
				}{{a, b, beforeA, ar}, {b, a, beforeB, br}} {
					now, ok := listedDevice(pair.local, pair.remote)
					if !ok || !now.LANRequestAutomatic || now.LANRequestSent || now.LANRequestID == "" || now.LANRequestID == pair.old.LANRequestID || now.LANRequestExpiresMS != pair.old.LANRequestExpiresMS || pair.local.e.DecideLAN(bg, pair.vote) == nil {
						t.Fatal("stale approval, changed deadline or missing fresh request")
					}
				}
				if a.e.DecideLAN(bg, lanReview(t, a, b, true, false)) != nil {
					t.Fatal("fresh first vote")
				}
				time.Sleep(200 * time.Millisecond)
				for _, n := range []node{a, b} {
					if strings.Contains(events(n), " ready\n") {
						t.Fatal("old peer vote reused")
					}
				}
				if b.e.DecideLAN(bg, lanReview(t, b, a, true, false)) != nil {
					t.Fatal("fresh second vote")
				}
				if mode == "cut-again" {
					eventually(t, "second interruption", func() bool {
						return strings.Count(events(a), " retired\n") == 2 && strings.Count(events(b), " retired\n") == 2
					})
					time.Sleep(16 * time.Second)
					noLAN(2)
					writeReceiveE2EReceipt(t, "cut-again.json", map[string]any{"reviews": 2, "grants": 0, "cuts": strings.Count(events(b), " cut\n")})
					return
				}
			}
			end := time.Now().Add(40 * time.Second)
			for !strings.Contains(events(a), " ready\n") || !strings.Contains(events(b), " ready\n") {
				if time.Now().After(end) {
					t.Fatal("missing readiness")
				}
				time.Sleep(100 * time.Millisecond)
			}
			for _, n := range []node{a, b} {
				trace := events(n)
				for _, point := range []string{"boot", "allow", "review", "ready"} {
					want := 1
					if retry && (point == "allow" || point == "review") {
						want = 2
					}
					if strings.Count(trace, " "+point+"\n") != want {
						t.Fatal("unexpected " + point + " count")
					}
				}
			}
			sent, received := events(a), events(b)
			if strings.Count(received, " lost\n") != map[string]int{"drop-proof": 1, "drop-proofs": 2}[mode] {
				t.Fatal("wrong loss count")
			}
			if mode == "duplicate" && strings.Count(sent, " duplicate\n") != 1 {
				t.Fatal("probe not duplicated")
			}
			var delay int64
			if mode == "drop-proofs" {
				if strings.Count(sent, " initiator\n") != 1 || strings.Count(sent, " recover\n") != 1 {
					t.Fatal("expected one wake without reconnect")
				}
				for _, line := range strings.Split(sent, "\n") {
					stamp, p, _ := strings.Cut(line, " ")
					ms, _ := strconv.ParseInt(stamp, 10, 64)
					switch p {
					case "exhausted":
						delay -= ms
					case "recover":
						delay += ms
					}
				}
				if strings.Count(sent, " exhausted\n") != 1 || delay < 15000 {
					t.Fatal("early wake")
				}
				t.Logf("wake after %d ms", delay)
			} else if strings.Contains(sent, " recover\n") {
				t.Fatal("unexpected recovery")
			}
			verifyAutomaticPath(t, a, b, "auto-"+mode)
			writeReceiveE2EReceipt(t, "fault-"+mode+".json", map[string]any{
				"wake_ms": delay, "initiator": strings.Fields(sent), "responder": strings.Fields(received),
			})
		})
	}
	for _, mode := range []string{"restore-low", "restore-high", "restore-restart", "restore-wake", "restore-peer"} {
		t.Run(mode, func(t *testing.T) {
			d, k := pairedPair(t, nil)
			if (selfID(d.e) < selfID(k.e)) != (mode == "restore-low" || mode == "restore-wake" || mode == "restore-peer") {
				d, k = k, d
			}
			observeFailure := mode == "restore-wake" || mode == "restore-peer"
			dir := filepath.Join(d.dir, "invite-e2e")
			if observeFailure {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "armed"), []byte("observe"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				restartReviewed(t, &d, &k, false)
			}
			enableReviews(t, d, k)
			vote := func(n node, r api.LANDecision) {
				t.Helper()
				if err := n.e.DecideLAN(bg, r); err != nil {
					t.Fatal(err)
				}
			}
			vote(d, lanReview(t, d, k, true, false))
			vote(k, lanReview(t, k, d, true, false))
			did, kid := d.e.ident.DeviceID(), k.e.ident.DeviceID()
			eventually(t, "original LAN", func() bool { return d.e.deliv.Nearby.Connected(kid) && k.e.deliv.Nearby.Connected(did) })
			old, err := k.e.st.InstanceBinding(did, store.LANInstance)
			if err != nil {
				t.Fatal(err)
			}
			path, err := d.e.st.InstanceBinding(kid, store.LANInstance)
			if err != nil {
				t.Fatal(err)
			}
			if err = d.e.RemoveBinding(bg, api.BindingRequest{ID: path.ID, ExpectedRevision: path.Revision}); err != nil {
				t.Fatal(err)
			}
			eventually(t, "one sided removal", func() bool { return !d.e.deliv.Nearby.Connected(kid) && !k.e.deliv.Nearby.Connected(did) })
			if mode == "restore-restart" {
				restartReviewed(t, &d, &k, false)
				enableReviews(t, d, k)
			}
			quiet := func() {
				for until := time.Now().Add(500 * time.Millisecond); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
					x, _ := listedDevice(d, k)
					y, _ := listedDevice(k, d)
					if x.LANRequestID != "" || y.LANRequestID != "" || len(d.e.dev.RecognitionAccess().Recognize) != 0 {
						t.Fatal("unrequested access or prompt")
					}
				}
			}
			action := func(n, other node, name string) api.LANDecision {
				p, _ := listedDevice(n, other)
				return api.LANDecision{Action: name, RequestID: p.LANRearmID, Approval: api.ApproveDeviceRequest{ID: p.ID, ExpectedRevision: p.Revision}}
			}
			dr, kr := lanReview(t, d, k, true, false), lanReview(t, k, d, true, false)
			vote(d, dr)
			if mode == "restore-restart" {
				restartReviewed(t, &d, &k, false)
				for _, pair := range [][2]node{{d, k}, {k, d}} {
					x, _ := listedDevice(pair[0], pair[1])
					if !x.LANRequestRestore || x.LANRequestID == "" || x.LANRequestExpiresMS != 0 || x.LANRequestSent {
						t.Fatal("missing waiting card or stale vote")
					}
					vote(pair[0], api.LANDecision{RequestID: x.LANRequestID, Action: "reject", Approval: api.ApproveDeviceRequest{ID: x.ID, ExpectedRevision: x.Revision}})
				}
				enableReviews(t, d, k)
				first, second := action(d, k, "rearm"), action(k, d, "rearm")
				if first.RequestID == second.RequestID || second.RequestID == "" {
					t.Fatal("missing independent refusal tokens")
				}
				vote(d, first)
				quiet()
				if action(k, d, "rearm").RequestID != second.RequestID {
					t.Fatal("cleared remote refusal")
				}
				vote(k, second)
				if d.e.DecideLAN(bg, dr) == nil {
					t.Fatal("accepted pre-crash vote")
				}
				dr, kr = lanReview(t, d, k, true, false), lanReview(t, k, d, true, false)
				vote(d, dr)
			}
			if mode == "restore-high" {
				cancel := dr
				cancel.Action = "cancel"
				cancel.Approval.Bindings = nil
				vote(d, cancel)
			} else {
				kr.Action = "reject"
				kr.Approval.Bindings = nil
				vote(k, kr)
			}
			eventually(t, "reject and retain", func() bool {
				x, _ := listedDevice(d, k)
				y, _ := listedDevice(k, d)
				return x.LANRequestID == "" && y.LANRequestID == "" && ((mode == "restore-high" && x.LANRearmID != "" && y.LANRearmID == "") || (mode != "restore-high" && y.LANRearmID != "" && x.LANRearmID == ""))
			})
			retained, err := k.e.st.InstanceBinding(did, store.LANInstance)
			if err != nil || old.ID != retained.ID || old.Revision != retained.Revision || !bytes.Equal(old.RemoteContext, retained.RemoteContext) {
				t.Fatal("old grant lost")
			}
			quiet()
			owner, otherNode := k, d
			if mode == "restore-high" {
				owner, otherNode = d, k
			}
			rearm := action(owner, otherNode, "rearm")
			vote(owner, rearm)
			if owner.e.DecideLAN(bg, rearm) == nil {
				t.Fatal("reused rearm")
			}
			fresh, other := lanReview(t, d, k, true, false), lanReview(t, k, d, true, false)
			for _, pair := range [][2]node{{d, k}, {k, d}} {
				reviewed, _ := listedDevice(pair[0], pair[1])
				if !reviewed.LANRequestRestore || !reviewed.LANRequestAutomatic {
					t.Fatal("missing restore scope")
				}
			}
			if d.e.DecideLAN(bg, lanReview(t, d, k, true, true)) == nil {
				t.Fatal("restore expanded to Tailcat")
			}
			if d.e.DecideLAN(bg, dr) == nil || k.e.DecideLAN(bg, kr) == nil {
				t.Fatal("stale vote")
			}
			interrupted := mode == "restore-restart" || observeFailure
			if interrupted {
				inviteFault(t, d, `CREATE TRIGGER stop_promotion BEFORE UPDATE OF state ON device_bindings WHEN OLD.instance_id='engine:lan' AND NEW.state='authorized' BEGIN SELECT RAISE(ABORT,'promotion fault'); END`)
			}
			vote(d, fresh)
			if len(d.e.dev.RecognitionAccess().Recognize) != 0 {
				t.Fatal("one vote grant")
			}
			beforeCommit := time.Now()
			vote(k, other)
			if interrupted {
				eventually(t, "seal and replacement receipt", func() bool {
					p, x := d.e.st.AutoLANState(kid)
					q, y := k.e.st.AutoLANState(did)
					return p == "recover" && q == "answer" && x != "" && x == y
				})
				if observeFailure {
					// Wait for the failed transaction itself, not just the remote receipt.
					eventually(t, "failed promotion retired", func() bool {
						data, _ := os.ReadFile(filepath.Join(dir, "events"))
						return strings.Count(string(data), " exhausted\n") == 1
					})
				}
				if mode == "restore-peer" {
					if err := k.e.Close(bg); err != nil {
						t.Fatal(err)
					}
					eventually(t, "Tailcat link retired", func() bool { return !d.e.deliv.PeerConnected("", kid) })
					inviteFault(t, d, "DROP TRIGGER stop_promotion")
					reopenReviewed(t, &k)
					enableReviews(t, d, k)
				} else if mode == "restore-restart" {
					restartReviewed(t, &d, &k, true)
					enableReviews(t, d, k)
				} else {
					inviteFault(t, d, "DROP TRIGGER stop_promotion")
					deadline := beforeCommit.Add(23 * time.Second)
					for !d.e.deliv.Nearby.Connected(kid) && time.Now().Before(deadline) {
						if x, _ := listedDevice(d, k); x.LANRequestID != "" {
							t.Fatal("wake repeated approval")
						}
						time.Sleep(50 * time.Millisecond)
					}
					if time.Since(beforeCommit) < 15*time.Second || !d.e.deliv.Nearby.Connected(kid) {
						t.Fatal("missing or early proof wake")
					}
				}
			}
			eventually(t, "new context", func() bool {
				a, _ := d.e.st.InstanceBinding(kid, store.LANInstance)
				b, _ := k.e.st.InstanceBinding(did, store.LANInstance)
				return a.State == store.BindingAuthorized && b.ID == old.ID && b.AuthRevision == old.AuthRevision+1 && bytes.Equal(a.RemoteContext, b.RemoteContext) && !bytes.Equal(old.RemoteContext, b.RemoteContext)
			})
			verifyAutomaticPath(t, d, k, "auto-"+mode)
			writeReceiveE2EReceipt(t, mode+".json", map[string]any{"deleted_dials": did < kid, "restarted": mode == "restore-restart" || mode == "restore-peer", "declined_retained": true, "reauthorized": true})
		})
	}
}
