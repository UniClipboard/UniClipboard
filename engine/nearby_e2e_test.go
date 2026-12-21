package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// Run with TMPDIR=/private/tmp UNIC_LAN_E2E=1 go test -count=1 -parallel=2 -artifacts -v ./engine -run '^TestNearbyEndToEnd$'.
// The simulator script runs one role per process. Each round starts from empty profiles.
func TestNearbyEndToEnd(t *testing.T) {
	testNearbyPair(t, nil)
}

// A scenario shares the two-sided pairing, approval and cleanup path. Each
// endpoint supplies its own host configuration before the Engine starts.
type nearbyExercise func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string)
type nearbySetup func(*testing.T, *engine.Options) nearbyExercise

func testNearbyPair(t *testing.T, setup nearbySetup) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private LAN with multicast")
	}
	role := os.Getenv("UNIC_NEARBY_ROLE")
	for _, initiator := range []string{"mac", "ios"} {
		t.Run(initiator, func(t *testing.T) {
			if role == "" {
				dir := t.TempDir()
				for _, side := range []string{"mac", "ios"} {
					t.Run(side, func(t *testing.T) {
						t.Parallel()
						runNearbySide(t, dir, side, initiator, nil, setup)
					})
				}
				return
			}
			root := os.Getenv("UNIC_NEARBY_FIXTURE")
			if !filepath.IsAbs(root) || (role != "mac" && role != "ios") {
				t.Fatal("invalid nearby fixture")
			}
			runNearbySide(t, filepath.Join(root, initiator), role, initiator, nil, setup)
		})
		if t.Failed() {
			return
		}
	}
}

type nearbyRoutes struct {
	plugin api.PluginInstance
	ticket chan string
}

func nearbyProfile(dir string) engine.Options {
	return engine.Options{
		DataDir: dir,
		HostCapabilities: api.HostCapabilities{
			ReadFormats: []string{engine.MimeText, engine.MimePNG}, WriteFormats: []string{engine.MimeText, engine.MimePNG},
			Observe: api.AbilityAvailable, Apply: api.AbilityAvailable,
		},
	}
}

func otherNearbyRole(role string) string {
	if role == "ios" {
		return "mac"
	}
	return "ios"
}

func nearbyRendezvous(ctx context.Context, t *testing.T, dir, role string) (func(string, error), func(string, func() bool), func(string, string) string) {
	other := otherNearbyRole(role)
	check := func(stage string, err error) {
		t.Helper()
		if err != nil {
			if sdk, ok := errors.AsType[*engine.Error](err); ok {
				t.Fatalf("%s failed: %s", stage, sdk.Code)
			}
			t.Fatalf("%s failed (%T)", stage, err)
		}
	}
	write := func(stage, value string) {
		path := filepath.Join(dir, role+"."+stage)
		check(stage, os.WriteFile(path+".tmp", []byte(value), 0o600))
		check(stage, os.Rename(path+".tmp", path))
	}
	t.Cleanup(func() {
		if t.Failed() {
			write("failed", "1")
		}
	})
	wait := func(stage string, ready func() bool) {
		t.Helper()
		for !ready() {
			if _, err := os.Stat(filepath.Join(dir, other+".failed")); err == nil {
				t.Fatalf("peer failed during %s", stage)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s", stage)
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
	// Only exchange public identity checks and synchronization markers.
	exchange := func(stage, value string) string {
		write(stage, value)
		var data []byte
		wait(stage, func() bool {
			var err error
			data, err = os.ReadFile(filepath.Join(dir, other+"."+stage))
			if os.IsNotExist(err) {
				return false
			}
			if errno, ok := errors.AsType[syscall.Errno](err); ok {
				// A Windows rename can expose the destination while the writer
				// still holds its handle. Wait within the existing stage deadline.
				const sharingViolation = syscall.Errno(32) // ERROR_SHARING_VIOLATION
				if runtime.GOOS == "windows" && errno == sharingViolation {
					return false
				}
				t.Fatalf("fixture %s read failed (system error %d)", stage, errno)
			}
			check(stage, err)
			return true
		})
		return string(data)
	}
	return check, wait, exchange
}

func runNearbySide(t *testing.T, dir, role, initiator string, routes *nearbyRoutes, setup nearbySetup) {
	waitExpiry := setup == nil && routes == nil && os.Getenv("UNIC_NEARBY_WAIT_REVIEW_EXPIRY") == "1"
	budget := 115 * time.Second
	if waitExpiry {
		budget = 150 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	check, wait, exchange := nearbyRendezvous(ctx, t, dir, role)
	opts := nearbyProfile(t.TempDir())
	if routes != nil {
		opts.Plugins = []api.PluginInstance{routes.plugin}
	}
	var exercise nearbyExercise
	if setup != nil {
		exercise = setup(t, &opts)
	}
	e, err := engine.New(ctx, opts)
	check("new", err)
	defer func() {
		if err := e.Close(context.Background()); err != nil {
			t.Error("engine close failed")
		}
	}()
	check("start", e.Start(ctx))
	self, err := e.GetState(ctx)
	check("state", err)
	id := exchange("id", string(self.Self.ID))
	if id == "" || id == string(self.Self.ID) {
		t.Fatal("expected distinct fresh identities")
	}

	var window, last string
	nearby := func(action, handle string) api.NearbyState {
		s, err := e.Nearby(ctx, api.NearbyRequest{Action: action, Window: window, Handle: handle})
		check(action, err)
		if s.Status != last {
			t.Logf("role=%s status=%s", role, s.Status)
			last = s.Status
		}
		switch s.Status {
		case "failed", "expired", "denied", "duplicate":
			t.Fatal("nearby stopped before connection")
		}
		return s
	}
	if waitExpiry && role == initiator {
		time.Sleep(5 * time.Second)
	}
	s := nearby("open", "")
	window = s.Window
	if window == "" {
		t.Fatal("missing window")
	}
	defer func() {
		if window != "" {
			_, _ = e.Nearby(context.Background(), api.NearbyRequest{Action: "close", Window: window})
		}
	}()
	wait("local label", func() bool {
		if s.Label == "" {
			s = nearby("status", "")
		}
		return s.Label != ""
	})
	label := exchange("label", s.Label)
	if label == s.Label || label == "" {
		t.Fatal("ambiguous fixture label")
	}
	if role == initiator {
		var handle string
		wait("discovered peer", func() bool {
			for _, p := range nearby("status", "").Peers {
				if p.Label == label && p.Handle != "" {
					if handle != "" {
						t.Fatal("ambiguous peer")
					}
					handle = p.Handle
				}
			}
			return handle != ""
		})
		s = nearby("select", handle)
	}
	wait("review", func() bool {
		if s.Status != "review" {
			s = nearby("status", "")
		}
		if s.Status == "connected" {
			t.Fatal("connected before approval")
		}
		return s.Status == "review"
	})
	if s.PeerID != id {
		t.Fatal("unexpected review identity")
	}
	var d api.Device
	wait("pending LAN request", func() bool {
		devices, err := e.ListDevices(ctx)
		check("devices", err)
		for _, device := range devices {
			if device.ID == id && device.LANRequestID != "" {
				d = device
				return true
			}
		}
		return false
	})
	if d.Trust != api.DeviceTrustPending || len(d.Bindings) != 1 || d.Bindings[0].InstanceID != api.LANInstance || d.Fingerprint == "" {
		t.Fatal("expected a fresh LAN-only review")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(d.Fingerprint)))
	if exchange("fingerprint", digest) != digest {
		t.Fatal("fingerprint mismatch")
	}
	if waitExpiry {
		// Observe the first terminal result, before the later window can mask a failure.
		wait("review end", func() bool {
			s, err = e.Nearby(ctx, api.NearbyRequest{Action: "status", Window: window})
			check("review status", err)
			return s.Status != "review"
		})
		remaining := time.Until(time.UnixMilli(s.ExpiresAtMS)).Milliseconds()
		t.Logf("role=%s review_end=%s remaining_ms=%d", role, s.Status, remaining)
		devices, err := e.ListDevices(ctx)
		check("review cleanup", err)
		for _, device := range devices {
			if device.Trust == api.DeviceTrustTrusted || device.LANRequestID != "" {
				t.Fatal("unapproved grant or live request after expiry")
			}
		}
		exchange("review-end", s.Status)
		if s.Status != "expired" || (role == initiator && remaining <= 0) {
			t.Fatal("expected expiry at the earlier review deadline")
		}
		return
	}
	b := d.Bindings[0]
	check("approve", e.DecideLAN(ctx, api.LANDecision{
		Action: "allow", RequestID: d.LANRequestID,
		Approval: api.ApproveDeviceRequest{ID: id, ExpectedFingerprint: d.Fingerprint, ExpectedRevision: d.Revision,
			Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}},
	}))
	wait("connected", func() bool { return nearby("status", "").Status == "connected" })
	exchange("connected", "1")
	nearby("close", "")
	window = ""
	if routes != nil {
		if role == initiator {
			ticket, err := e.ExportPairingTicketVia(ctx, "e2e.tcp")
			check("export", err)
			routes.ticket <- ticket.Ticket
		} else {
			select {
			case ticket := <-routes.ticket:
				op, err := e.JoinByTicket(ctx, api.JoinTicketRequest{RequestID: "join", Ticket: ticket})
				check("join", err)
				wait("joined", func() bool { state, err := e.GetOperation(ctx, op); check("join status", err); return state.Done() })
			case <-ctx.Done():
				t.Fatal("no ticket")
			}
		}
		approved := false
		wait("independent second route", func() bool {
			current, err := e.GetDevice(ctx, id)
			check("paired device", err)
			for _, binding := range current.Bindings {
				if binding.InstanceID != "e2e.tcp" {
					continue
				}
				if binding.State == "pending" && !approved {
					_, err = e.AuthorizeBinding(ctx, api.BindingRequest{ID: binding.ID, ExpectedRevision: binding.Revision})
					check("approve alternate", err)
					approved = true
				}
				return binding.Connection == api.Connected
			}
			return false
		})
		exchange("alternate", "1")
		wait("both paths active", func() bool {
			current, err := e.GetDevice(ctx, id)
			check("paired device", err)
			var tcp, lan bool
			for _, binding := range current.Bindings {
				if binding.InstanceID == "e2e.tcp" {
					tcp = binding.Connection == api.Connected
				}
				if binding.InstanceID == api.LANInstance {
					lan = binding.Connection == api.Connected
				}
			}
			return tcp && lan
		})
		exchange("both-ready", "1")
	}
	if os.Getenv("UNIC_NEARBY_RESTART") == "1" {
		check("shutdown", e.Close(ctx))
		exchange("offline", "1")
		e, err = engine.New(ctx, opts)
		check("reopen", err)
		check("restart", e.Start(ctx))
		wait("authorized restart", func() bool {
			current, err := e.GetDevice(ctx, id)
			check("device", err)
			for _, binding := range current.Bindings {
				if binding.InstanceID == api.LANInstance && binding.Connection == api.Connected {
					return true
				}
			}
			return false
		})
		exchange("reconnected", "1")
		t.Log("cold_restart=true injected_addresses=0 reapproved=false")
	}
	_, err = e.ObserveClipboard(ctx, api.Observation{Epoch: role, Sequence: 1, Mode: api.ObserveBaseline})
	check("baseline", err)
	if os.Getenv("UNIC_NEARBY_FAULT") == "oneway" {
		fixture, ok := any(e).(interface {
			StopNearbyListenerForTest(string) func() bool
			DropNearbyForTest(string, bool) func() bool
		})
		if !ok {
			t.Fatal("missing fault fixture")
		}
		if role == initiator && fixture.StopNearbyListenerForTest(id) == nil {
			t.Fatal("missing listener")
		}
		// Snapshot the accepting side before the initiating side breaks the socket.
		var fresh func() bool
		if role != initiator {
			fresh = fixture.DropNearbyForTest(id, false)
		}
		exchange("ready-to-drop", "1")
		if role == initiator {
			fresh = fixture.DropNearbyForTest(id, true)
		}
		if fresh == nil {
			t.Fatal("missing original session")
		}
		wait("new authenticated session", fresh)
		exchange("fresh", "1")
		t.Logf("oneway=true listener_off=%s mdns=off authenticated_again=true", initiator)
	}
	var unchanged func() bool
	if os.Getenv("UNIC_NEARBY_STOP_LISTENERS") == "1" {
		fixture, ok := any(e).(interface{ StopNearbyListenerForTest(string) func() bool })
		if !ok {
			t.Fatal("listener fault requires the package test binary")
		}
		unchanged = fixture.StopNearbyListenerForTest(id)
		if unchanged == nil {
			t.Fatal("missing live session")
		}
	}
	exchange("closed", "1")
	if exercise != nil {
		exercise(ctx, e, id, role, initiator, exchange)
		if unchanged != nil && !unchanged() {
			t.Fatal("unexpected file session replacement")
		}
		exchange("verified", "1")
		return
	}
	// Both pairing windows are closed. Exercise the authorized
	// socket after an independently chosen idle interval in each fresh run.
	if interval := os.Getenv("UNIC_NEARBY_IDLE"); interval != "" {
		idle, err := time.ParseDuration(interval)
		if err != nil || idle < 0 || idle > time.Minute {
			t.Fatal("invalid idle interval")
		}
		select {
		case <-ctx.Done():
			t.Fatal("idle interrupted")
		case <-time.After(idle):
		}
		exchange("idle", "1")
	}
	mode := os.Getenv("UNIC_NEARBY_FAULT")
	unconfirmed := mode == "unconfirmed"
	revoked := routes != nil && mode == "revoked"
	sendText := func(text string, sequence uint64) {
		h, err := e.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{
			MIME: engine.MimeText, Size: int64(len(text)), Reader: strings.NewReader(text),
		}}})
		check("import", err)
		defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
		send, err := e.ObserveClipboard(ctx, api.Observation{Epoch: role, Sequence: sequence, Mode: api.ObserveChange, CopyID: "copy", LeaseID: h.LeaseID})
		check("copy", err)
		if send.Disposition != api.DispSubmitted || send.HistoryID == "" {
			t.Fatalf("copy disposition=%s", send.Disposition)
		}
		if routes != nil && (revoked || mode == "replaced") {
			dir := os.Getenv("UNIC_NEARBY_GATE")
			if !filepath.IsAbs(dir) {
				t.Fatal("missing private gate directory")
			}
			wait("queued before offer", func() bool { _, err := os.Stat(filepath.Join(dir, "queued")); return err == nil })
			if revoked {
				current, err := e.GetDevice(ctx, id)
				check("read grant", err)
				removed := false
				for _, binding := range current.Bindings {
					if binding.InstanceID == api.LANInstance {
						check("revoke", e.RemoveBinding(ctx, api.BindingRequest{ID: binding.ID, ExpectedRevision: binding.Revision}))
						removed = true
					}
				}
				if !removed {
					t.Fatal("missing LAN grant")
				}
			} else {
				fixture := any(e).(interface {
					DropNearbyForTest(string, bool) func() bool
				})
				fresh := fixture.DropNearbyForTest(id, true)
				if fresh == nil {
					t.Fatal("no session before replacement")
				}
				wait("replacement before offer", fresh)
			}
			check("resume dispatch", os.Mkdir(filepath.Join(dir, "resume"), 0o700))
			defer func() {
				check("clear queued", os.Remove(filepath.Join(dir, "queued")))
				check("clear resume", os.Remove(filepath.Join(dir, "resume")))
			}()
		}
		wait("LAN history receipt", func() bool {
			op, err := e.GetOperation(ctx, send.OperationID)
			check("send", err)
			if !op.Done() {
				return false
			}

			item, err := e.GetItem(ctx, send.HistoryID)
			check("send history", err)
			if len(item.SyncTargets) != 1 {
				return false
			}
			target := item.SyncTargets[0]
			if revoked {
				if target.State == api.TargetSent || target.TransportRoute == api.RouteP2P || target.TransportRoute == api.RouteRelay {
					t.Fatal("escaped revoked grant")
				}
				return op.Outcome == api.OutcomeFailed && target.TargetID == id && target.State == api.TargetFailed
			}
			if !unconfirmed && op.Outcome != api.OutcomeSuccess {
				t.Fatalf("send outcome=%s route=%s code=%s", op.Outcome, target.TransportRoute, target.ErrorCode)
			}
			if unconfirmed {
				return op.Outcome == api.OutcomeFailed && target.TargetID == id && target.TransportRoute == api.RouteLANDirect && target.State == api.TargetFailed && target.ErrorCode == api.CodeTimeout && target.ReceiptStage != api.ReceiptStageRemoteReceived
			}
			if routes != nil && os.Getenv("UNIC_NEARBY_FAULT") == "queued" {
				return target.TargetID == id && target.State == api.TargetSent && target.TransportRoute == api.RouteP2P
			}
			return target.TargetID == id && target.State == api.TargetSent && target.TransportRoute == api.RouteLANDirect && target.ReceiptStage == api.ReceiptStageRemoteReceived
		})
	}
	receiveText := func(text string, sequence uint64) {
		var r api.ReceivedContent
		wait("text receipt", func() bool {
			items, err := e.ListReceived(ctx)
			check("receipts", err)
			if len(items) == 0 {
				return false
			}
			if len(items) != 1 {
				t.Fatal("duplicate delivery")
			}
			r = items[0]
			return true
		})
		item, err := e.GetItem(ctx, r.HistoryID)
		check("receive history", err)
		if string(r.PeerID) != id || item.Kind != api.HistoryText || item.Origin.Kind != api.OriginKindRemoteDevice || item.Origin.DeviceID != r.PeerID || len(r.Content.Parts) != 1 {
			t.Fatal("wrong text origin or history")
		}
		ticket, err := e.BeginApply(ctx, api.ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: role, ExpectedSequence: sequence - 1, Automatic: true})
		check("apply", err)
		defer func() { _ = e.ReleaseContent(context.Background(), ticket.LeaseID) }()
		reader, err := e.ReadContent(ctx, ticket.LeaseID, r.Content.Parts[0].ID)
		check("read", err)
		clipboard, err := io.ReadAll(io.LimitReader(reader, int64(len(text)+1)))
		check("close reader", reader.Close())
		check("read text", err)
		if string(clipboard) != text {
			t.Fatal("clipboard mismatch")
		}
		check("report apply", e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: ticket.LeaseID, Epoch: role, Sequence: sequence}))
	}
	if revoked {
		if role == initiator {
			sendText("revoked fixture", 2)
		}
		exchange("revoked", "1")
		rows, err := e.ListReceived(ctx)
		check("revoked receipts", err)
		if len(rows) != 0 {
			t.Fatal("receipt after revocation")
		}
		t.Log("queued_revocation=true deliveries=0")
		return
	}
	if os.Getenv("UNIC_NEARBY_CONCURRENT") == "1" || mode == "image" || mode == "midbody" {
		const text = "nearby concurrent text"
		if role == initiator {
			gate := &nearbyFile{paused: make(chan struct{}), resume: make(chan struct{}), ctx: ctx}
			input := api.ContentInput{Files: []api.FileInput{{Name: "payload.bin", Size: 2 << 20, Source: gate}}}
			dir := os.Getenv("UNIC_NEARBY_GATE")
			if mode == "image" || mode == "midbody" {
				img := image.NewNRGBA(image.Rect(0, 0, 768, 768))
				random := rand.NewChaCha8([32]byte{1})
				_, err := random.Read(img.Pix)
				check("pixels", err)
				var data bytes.Buffer
				check("png", png.Encode(&data, img))
				input = api.ContentInput{Representations: []api.RepresentationInput{{MIME: engine.MimePNG, Size: int64(data.Len()), Reader: &data}}}
			}
			h, err := e.ImportContent(ctx, input)
			check("file import", err)
			defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
			file, err := e.ObserveClipboard(ctx, api.Observation{Epoch: role, Sequence: 2, Mode: api.ObserveChange, CopyID: "file", LeaseID: h.LeaseID})
			check("file copy", err)
			if file.Disposition != api.DispSubmitted {
				t.Fatalf("file disposition=%s", file.Disposition)
			}
			switch mode {
			case "image":
				if !filepath.IsAbs(dir) {
					t.Fatal("missing absolute gate directory")
				}
				wait("paused image", func() bool { _, err := os.Stat(filepath.Join(dir, "paused")); return err == nil })
			case "midbody":
				wait("interrupted body", func() bool {
					op, err := e.GetOperation(ctx, file.OperationID)
					check("interrupted operation", err)
					if op.Done() && op.Outcome != api.OutcomeFailed {
						t.Fatal("interrupted send succeeded")
					}
					return op.Done()
				})
			default:
				select {
				case <-gate.paused:
				case <-time.After(5 * time.Second):
					t.Fatal("large transfer did not pause")
				}
			}
			sendText(text, 3)
			exchange("text-applied", "1")
			if mode == "image" {
				check("release image", os.Mkdir(filepath.Join(dir, "resume"), 0o700))
			} else {
				close(gate.resume)
			}
			if mode != "midbody" {
				wait("file receipt", func() bool {
					op, err := e.GetOperation(ctx, file.OperationID)
					check("file operation", err)
					if !op.Done() {
						return false
					}
					if op.Outcome != api.OutcomeSuccess {
						t.Fatalf("file outcome=%s", op.Outcome)
					}
					return true
				})
			}
			if mode == "image" {
				check("clean gate", os.Remove(filepath.Join(dir, "paused")))
				check("clean resume", os.Remove(filepath.Join(dir, "resume")))
			}
		} else {
			receiveText(text, 2)
			exchange("text-applied", "1")
			wait("late history", func() bool {
				rows, err := e.ListReceived(ctx)
				check("late receipt", err)
				if mode == "midbody" {
					for _, row := range rows {
						if len(row.Content.Parts) != 1 || row.Content.Parts[0].MIME != engine.MimeText {
							t.Fatal("interrupted image delivered")
						}
					}
					return true
				}
				for _, r := range rows {
					if len(r.Content.Parts) != 1 || (mode == "image" && r.Content.Parts[0].MIME != engine.MimePNG) || (mode != "image" && r.Content.Parts[0].Kind != api.PartFile) {
						continue
					}
					_, err = e.GetItem(ctx, r.HistoryID)
					check("file history", err)
					_, err = e.BeginApply(ctx, api.ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: role, ExpectedSequence: 2, Automatic: true})
					if sdk, ok := errors.AsType[*engine.Error](err); !ok || sdk.Code != api.CodeConflict {
						t.Fatalf("late transfer not fenced seq=%d error=%T", r.SendSeq, err)
					}
					return true
				}
				return false
			})
		}
		exchange("complete", "1")
		result := "role=" + role + " initiator=" + initiator + " paused_at_mib=1 text_first=true late_apply=blocked"
		switch mode {
		case "midbody":
			result = "role=" + role + " interrupted_image=true text_received=true"
		case "image":
			result += " image=true"
		}
		t.Log(result)
		if os.Getenv("UNIC_NEARBY_ROLE") == "" {
			check("artifact", os.WriteFile(filepath.Join(t.ArtifactDir(), "concurrent.log"), []byte(result+"\n"), 0o600))
		}
		return
	}
	// Both hosts advance their clipboard sequence once per transfer, either
	// by observing a copy or by reporting a successful clipboard write.
	sender, receiver := role, otherNearbyRole(role)
	if sender != initiator {
		sender, receiver = receiver, sender
	}
	var evidence strings.Builder
	for sequence := uint64(2); sequence <= 3; sequence++ {
		text := "nearby clipboard fixture " + initiator + " " + sender
		if role == sender {
			sendText(text, sequence)
		} else {
			receiveText(text, sequence)
		}
		result := fmt.Sprintf("role=%s initiator=%s from=%s to=%s connected=true closed=true text=true history_receipt=true", role, initiator, sender, receiver)
		if routes != nil && os.Getenv("UNIC_NEARBY_FAULT") == "queued" {
			result = strings.Replace(result, "history_receipt=true", "single_history_target=true route=p2p", 1)
		}
		if unconfirmed {
			result = strings.Replace(result, "history_receipt=true", "receipt=unconfirmed", 1)
		}
		result += " idle=" + os.Getenv("UNIC_NEARBY_IDLE")
		if unchanged != nil {
			if !unchanged() {
				t.Fatal("unexpected session replacement")
			}
			result += " listeners_stopped=true same_session=true"
		}
		// Check both sessions before the faster endpoint can tear down.
		exchange("verified-"+sender, "1")
		t.Log(result)
		evidence.WriteString(result + "\n")
		sender, receiver = receiver, sender
	}
	if os.Getenv("UNIC_NEARBY_ROLE") == "" {
		check("artifact", os.WriteFile(filepath.Join(t.ArtifactDir(), "nearby.log"), []byte(evidence.String()), 0o600))
	}
}

// Use a persistent host source so history does not pre-read the test body.
type nearbyFile struct {
	ctx            context.Context
	paused, resume chan struct{}
	once           sync.Once
}

func (*nearbyFile) PersistentRef() string { return "nearby-file" }
func (f *nearbyFile) Open(context.Context) (io.ReadCloser, api.FileMeta, error) {
	block := make([]byte, 1<<20)
	return io.NopCloser(io.MultiReader(bytes.NewReader(block), nearbyPause{f}, bytes.NewReader(block))), api.FileMeta{Size: 2 << 20, Version: "1"}, nil
}

type nearbyPause struct{ *nearbyFile }

func (f nearbyPause) Read([]byte) (int, error) {
	f.once.Do(func() { close(f.paused) })
	select {
	case <-f.resume:
		return 0, io.EOF
	case <-f.ctx.Done():
		return 0, f.ctx.Err()
	}
}
