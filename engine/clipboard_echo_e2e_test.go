package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

func TestClipboardEchoE2E(t *testing.T) {
	ctx := t.Context()
	const epoch = "clipboard-echo-fixture"
	var cases []string
	t.Cleanup(func() {
		data, err := json.MarshalIndent(map[string]any{
			"passed": !t.Failed(),
			"cases":  cases,
			"scope":  "paired Engine profiles using local peer transport and synthetic clipboard observations",
			"replay": "go test -race ./engine -run '^TestClipboardEchoE2E$' -count=1 -v -artifacts",
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "clipboard-echo.json"), data, 0o600); err != nil {
			t.Error(err)
		}
	})

	loggedHost := func(t *testing.T, info api.DeviceInfo, log *captureHandler, extra ...api.PluginInstance) node {
		t.Helper()
		return newContentNode(t, func(o *Options) {
			if log != nil {
				o.Logger = slog.New(log)
			}
			o.Plugins = append(o.Plugins, extra...)
			o.LocalDeviceInfo = info
			// Keep all receipts across scenarios so each new transfer adds one.
			o.Resources.MaxReceived = 64
			o.Audit = &api.AuditOptions{Enabled: true}
			o.HostCapabilities = api.HostCapabilities{
				ReadFormats: []string{MimeText, MimeHTML, MimePNG}, WriteFormats: []string{MimeText, MimeHTML, MimePNG},
				ReadFiles: true, WriteFiles: true, Observe: api.AbilityAvailable, Apply: api.AbilityAvailable,
			}
		})
	}
	newHost := func(t *testing.T, info api.DeviceInfo, extra ...api.PluginInstance) node {
		return loggedHost(t, info, nil, extra...)
	}
	decisions := func(h *captureHandler) []capturedLog {
		h.mu.Lock()
		defer h.mu.Unlock()
		var records []capturedLog
		for _, r := range h.records {
			if r.msg == "history.decision" {
				records = append(records, r)
			}
		}
		return records
	}
	phoneLog := new(captureHandler)
	mac := newHost(t, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS})
	phone := loggedHost(t, api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSiOS}, phoneLog)
	start(t, mac)
	start(t, phone)
	pairTwo(t, mac, phone)
	eventually(t, "phone receives Mac classification", func() bool {
		d, ok := listedDevice(phone, mac)
		return ok && d.Info != nil && d.Info.OS == api.DeviceOSMacOS
	})
	_, err := phone.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline})
	if err != nil {
		t.Fatal(err)
	}

	phoneID := selfID(phone.e)
	macID := selfID(mac.e)
	sequence := uint64(1)
	sendCount := func(t *testing.T, receiver node) int {
		t.Helper()
		ops, err := receiver.e.ListOperations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, op := range ops {
			if op.Kind == api.OperationSend {
				n++
			}
		}
		return n
	}
	stage := func(t *testing.T, node node, in api.ContentInput) api.LeaseID {
		t.Helper()
		h, err := node.e.ImportContent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = node.e.ReleaseContent(bg, h.LeaseID) })
		return h.LeaseID
	}
	send := func(t *testing.T, from, to node, lease api.LeaseID, target api.DeviceID) api.ReceivedContent {
		t.Helper()
		before := received(to.e)
		result, err := from.e.CommitContent(ctx, api.CommitRequest{
			RequestID: api.RequestID(fmt.Sprintf("%s-%d", t.Name(), len(before))), LeaseID: lease, DeviceIDs: []api.DeviceID{target},
		})
		if err != nil || result.OperationID == "" {
			t.Fatalf("manual send did not queue: %+v (%v)", result, err)
		}
		op := waitSend(t, from.e, result.OperationID)
		if len(op.Targets) != 1 || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived {
			t.Fatalf("send did not get a receiver receipt: %+v", op)
		}
		after := received(to.e)
		if len(after) != len(before)+1 {
			t.Fatalf("received count = %d, want %d", len(after), len(before)+1)
		}
		return after[0]
	}
	nextObservation := func(lease api.LeaseID) api.Observation {
		sequence++
		return api.Observation{Epoch: epoch, Sequence: sequence, Mode: api.ObserveChange, LeaseID: lease, CopyID: fmt.Sprint(sequence)}
	}
	check := func(t *testing.T, receiver node, got api.ObservationResult, err error, want api.Disposition, before int) {
		t.Helper()
		if err != nil || got.Disposition != want {
			t.Fatalf("observation = %+v (%v), want %s", got, err, want)
		}
		if _, err := receiver.e.GetItem(ctx, got.HistoryID); err != nil {
			t.Fatalf("observation history: %v", err)
		}
		if want == api.DispLocalOnly {
			if got.OperationID != "" || sendCount(t, receiver) != before {
				t.Fatalf("local-only observation dispatched: %+v", got)
			}
		} else {
			op := waitSend(t, receiver.e, got.OperationID)
			if len(op.Targets) == 0 || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived || sendCount(t, receiver) != before+1 {
				t.Fatalf("observation did not dispatch: %+v", op)
			}
		}
	}
	capture := func(t *testing.T, in api.ContentInput, want api.Disposition) api.HistoryID {
		t.Helper()
		before := sendCount(t, phone)
		got, err := phone.e.ObserveClipboard(ctx, nextObservation(stage(t, phone, in)))
		check(t, phone, got, err, want, before)
		return got.HistoryID
	}
	text := func(s string) api.ContentInput {
		return api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, s)}}
	}
	file := func(s string) api.ContentInput {
		return api.ContentInput{Files: []api.FileInput{fileIn("clipboard-fixture.txt", s)}}
	}
	picture := func(t *testing.T, shade uint8, compression png.CompressionLevel) api.ContentInput {
		t.Helper()
		img := image.NewGray(image.Rect(0, 0, 2, 2))
		img.SetGray(0, 0, color.Gray{Y: shade})
		var data bytes.Buffer
		enc := png.Encoder{CompressionLevel: compression}
		if err := enc.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		return api.ContentInput{Representations: []api.RepresentationInput{{
			MIME: MimePNG, Size: int64(data.Len()), Reader: bytes.NewReader(data.Bytes()),
		}}}
	}
	run := func(name string, scenario func(*testing.T)) {
		if t.Run(name, scenario) {
			cases = append(cases, name)
		}
	}

	run("apple-handoff-bridge", func(t *testing.T) {
		log := new(captureHandler)
		bridge := loggedHost(t, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSMacOS}, log)
		win := newHost(t, api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSWindows})
		start(t, bridge)
		start(t, win)
		pairTwo(t, bridge, win)
		seq := uint64(1)
		if _, err := bridge.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveBaseline}); err != nil {
			t.Fatal(err)
		}
		var handoffs uint64
		observe := func(in api.ContentInput, manual bool, want api.Disposition) api.HistoryID {
			t.Helper()
			handoffs++
			before := sendCount(t, bridge)
			seq++
			o := api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveChange, CopyID: fmt.Sprint(seq), LeaseID: stage(t, bridge, in), AppleHandoff: true, UserInitiated: manual}
			got, err := bridge.e.ObserveClipboard(ctx, o)
			check(t, bridge, got, err, want, before)
			o.AppleHandoff = false
			if _, err := bridge.e.ObserveClipboard(ctx, o); err == nil {
				t.Fatal("replay changed origin")
			}
			outcome := "queued"
			if want == api.DispLocalOnly {
				outcome = "duplicate_suppressed"
			}
			eventually(t, "Handoff diagnostic", func() bool {
				log.mu.Lock()
				defer log.mu.Unlock()
				count := uint64(0)
				for _, r := range log.records {
					if r.msg == "clipboard.handoff" {
						count++
						if count == handoffs {
							return len(r.attrs) == 2 && r.attrs["origin"] == "apple_handoff" && r.attrs["sync"] == outcome
						}
					}
				}
				return false
			})
			return got.HistoryID
		}
		peer := func(in api.ContentInput) api.HistoryID {
			t.Helper()
			return send(t, win, bridge, stage(t, win, in), selfID(bridge.e)).HistoryID
		}
		id := observe(text("bridge first"), false, api.DispSubmitted)
		page, err := bridge.e.ListHistory(ctx, api.ListHistoryRequest{Filter: api.HistoryFilter{OriginKinds: []api.HistoryOriginKind{api.OriginKindAppleHandoff}}})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != id || len(received(win.e)) != 1 {
			t.Fatal("missing independent source or Windows receipt", err)
		}
		if peer(text("bridge first")) != id {
			t.Fatal("return created another history item")
		}
		if got := peer(text("peer first")); observe(text("peer first"), false, api.DispLocalOnly) != got {
			t.Fatal("text echo duplicated history")
		}
		peer(text("manual"))
		observe(text("manual"), true, api.DispSubmitted)
		img := func(v uint8) api.ContentInput { return picture(t, v, png.NoCompression) }
		if got := peer(img(43)); observe(img(44), false, api.DispSubmitted) == got {
			t.Fatal("size collision lost original")
		}
		eventually(t, "independent Handoff image grouping", func() bool {
			for _, r := range decisions(log) {
				if r.attrs["origin"] == "apple_handoff" && r.attrs["group"] == "joined" {
					return true
				}
			}
			return false
		})
		// A different stable generation retired the previous peer image.
		observe(img(43), false, api.DispSubmitted)
		if got := peer(img(41)); observe(img(41), false, api.DispLocalOnly) != got {
			t.Fatal("exact image duplicated history")
		}
		// The preceding receipt was consumed by one stable generation.
		observe(img(41), false, api.DispSubmitted)
		photo := func() api.ContentInput {
			f := fileIn("handoff.png", string(pngBytes(t)))
			f.MIME = "application/octet-stream"
			return api.ContentInput{Files: []api.FileInput{f}}
		}
		if got := peer(photo()); observe(photo(), false, api.DispLocalOnly) != got {
			t.Fatal("image file echo duplicated history")
		}
		// A native copy without the Apple marker must also retire older receipts.
		first := peer(img(45))
		before := sendCount(t, bridge)
		seq++
		o := api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveChange, CopyID: fmt.Sprint(seq), LeaseID: stage(t, bridge, img(46))}
		got, err := bridge.e.ObserveClipboard(ctx, o)
		check(t, bridge, got, err, api.DispSubmitted, before)
		if observe(img(45), false, api.DispSubmitted) != first {
			t.Fatal("independent repeat lost the original history item")
		}
		if got := peer(img(47)); observe(img(47), false, api.DispLocalOnly) != got {
			t.Fatal("later receipt lost its independent match")
		}
	})
	run("receipt-first-after-deferred-apply", func(t *testing.T) {
		const message = "receipt-first"
		rc := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		ticket, err := phone.e.BeginApply(ctx, api.ApplyRequest{
			ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(ctx, ticket.LeaseID) }()
		if err := phone.e.ReportApplyResult(ctx, api.ApplyResult{
			Token: ticket.Token, Outcome: api.ApplyOutcomeDeferred, ErrorCode: "conflict",
		}); err != nil {
			t.Fatal(err)
		}
		capture(t, text(message), api.DispLocalOnly)
	})
	run("different-text-same-length", func(t *testing.T) {
		send(t, mac, phone, stage(t, mac, text("text-A")), phoneID)
		capture(t, text("text-B"), api.DispSubmitted)
	})
	run("rich-text-fingerprint", func(t *testing.T) {
		richText := func(plain, html string) api.ContentInput {
			return api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, plain), rep(MimeHTML, html)}}
		}
		rc := send(t, mac, phone, stage(t, mac, richText("rich", "<b>rich</b>")), phoneID)
		if len(rc.Content.Parts) != 2 {
			t.Fatalf("expected plain text and HTML in the receipt, got %d parts", len(rc.Content.Parts))
		}
		if id := capture(t, text("rich"), api.DispLocalOnly); id != rc.HistoryID {
			t.Fatal("the plain echo must keep the original rich item")
		}
		item, err := phone.e.GetItem(ctx, rc.HistoryID)
		if err != nil || len(item.Parts) != 2 || item.Origin.DeviceID != macID {
			t.Fatal("the plain echo lost the original representations or source")
		}
		capture(t, richText("rich", "<b>rich</b>"), api.DispLocalOnly)
		eventually(t, "rich and exact decisions", func() bool {
			rows := decisions(phoneLog)
			return len(rows) >= 2 && rows[len(rows)-2].attrs["decision"] == "rich_echo" && rows[len(rows)-2].attrs["origin"] == "local" && rows[len(rows)-1].attrs["decision"] == "exact_reuse"
		})
		if id := capture(t, richText("rich", "<i>rich</i>"), api.DispSubmitted); id == rc.HistoryID {
			t.Fatal("changed HTML must remain independent")
		}
		capture(t, text("other"), api.DispSubmitted)
	})
	run("deleted-rich-echo", func(t *testing.T) {
		in := text("deleted")
		in.Representations = append(in.Representations, rep(MimeHTML, "<b>deleted</b>"))
		rc := send(t, mac, phone, stage(t, mac, in), phoneID)
		item, err := phone.e.GetItem(ctx, rc.HistoryID)
		if err != nil {
			t.Fatal(err)
		}
		if err := phone.e.DeleteItem(ctx, api.DeleteItemRequest{ID: item.ID, ExpectedRevision: item.Revision}); err != nil {
			t.Fatal(err)
		}
		if id := capture(t, text("deleted"), api.DispLocalOnly); id == item.ID {
			t.Fatal("an echo resurrected a deleted item")
		}
	})
	run("plain-to-rich-projection", func(t *testing.T) {
		richText := func(plain, html string) api.ContentInput {
			return api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, plain), rep(MimeHTML, html)}}
		}
		send(t, mac, phone, stage(t, mac, text("plain-proj")), phoneID)
		capture(t, richText("plain-proj", "<p>plain-proj</p>"), api.DispLocalOnly)
		capture(t, richText("plain-other", "<p>plain-other</p>"), api.DispSubmitted)
	})
	run("image-fingerprint", func(t *testing.T) {
		peer := send(t, mac, phone, stage(t, mac, picture(t, 24, png.NoCompression)), phoneID)
		if id := capture(t, picture(t, 24, png.NoCompression), api.DispSubmitted); id != peer.HistoryID {
			t.Fatal("a fresh copy of the same PNG must reuse the peer history item")
		}
		capture(t, picture(t, 24, png.BestCompression), api.DispSubmitted)
		capture(t, picture(t, 25, png.NoCompression), api.DispSubmitted)
	})
	const marker = "unic-image-write:ABCDEFGHIJKLMNOPQRSTUVWXYZ:"
	run("verified-image-write", func(t *testing.T) {
		pic := func() api.ContentInput { return picture(t, 39, png.NoCompression) }
		rc := send(t, mac, phone, stage(t, mac, pic()), phoneID)
		ticket, err := phone.e.BeginApply(ctx, api.ApplyRequest{ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(bg, ticket.LeaseID) }()
		sequence++
		if err := phone.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: stage(t, phone, pic()), Epoch: epoch, Sequence: sequence, CopyID: marker + "write"}); err != nil {
			t.Fatal(err)
		}
		historyCount := func() int {
			page, err := phone.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			return len(page.Items)
		}
		before, n := sendCount(t, phone), historyCount()
		mixed := func(text string) api.ContentInput {
			in := pic()
			in.Representations = append(in.Representations, rep(MimeText, text))
			return in
		}
		raw, err := io.ReadAll(pic().Representations[0].Reader)
		if err != nil {
			t.Fatal(err)
		}
		asFile := api.ContentInput{Files: []api.FileInput{fileIn("fixture.png", string(raw))}}
		for i, in := range []api.ContentInput{pic(), pic(), asFile, mixed(filepath.Join(t.TempDir(), "fixture.png"))} {
			if i == 3 {
				time.Sleep(3100 * time.Millisecond)
			}
			o := nextObservation(stage(t, phone, in))
			o.CopyID = marker + o.CopyID
			for range 2 {
				got, err := phone.e.ObserveClipboard(ctx, o)
				if err != nil || got.Disposition != api.DispEcho || got.HistoryID != "" || got.OperationID != "" {
					t.Fatalf("echo %d: %+v %v", i, got, err)
				}
			}
		}
		if n != historyCount() || before != sendCount(t, phone) {
			t.Fatal("echo persisted or dispatched")
		}
		if err := phone.e.FlushAudit(ctx); err != nil {
			t.Fatal(err)
		}
		blocked, err := phone.e.ListAuditTraces(ctx, api.AuditListQuery{Impact: "blocked"})
		if err != nil || len(blocked.Traces) != 4 {
			t.Fatalf("blocked traces: %d, %v", len(blocked.Traces), err)
		}
		for _, trace := range blocked.Traces {
			detail, ok, err := phone.e.GetAuditTrace(ctx, trace.TraceID)
			if err != nil || !ok || trace.Origin != "local_system" || trace.ContentType == "" || trace.PrimaryReason != "clipboard_echo" || len(detail.Steps) != 2 || detail.Steps[0].Type != "capture.echo" || detail.Steps[1].Type != "end.terminated" {
				t.Fatalf("missing echo evidence: %v, %s", err, trace.PrimaryReason)
			}
			data, err := json.Marshal(detail)
			if err != nil || bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("fixture.png")) {
				t.Fatal("unsafe echo evidence")
			}
		}
		// A new caption breaks the association. An old marker cannot revive it.
		for _, in := range []api.ContentInput{mixed("independent caption"), pic()} {
			o := nextObservation(stage(t, phone, in))
			o.CopyID = marker + o.CopyID
			num := sendCount(t, phone)
			got, err := phone.e.ObserveClipboard(ctx, o)
			check(t, phone, got, err, api.DispSubmitted, num)
		}
	})
	run("marked-palette-edit", func(t *testing.T) {
		// Palette changes leave the compressed pixel indices unchanged.
		indexed := func(shade uint8) api.ContentInput {
			img := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Gray{Y: shade}, color.White})
			var data bytes.Buffer
			if err := png.Encode(&data, img); err != nil {
				t.Fatal(err)
			}
			return api.ContentInput{Representations: []api.RepresentationInput{rep(MimePNG, data.String())}}
		}
		rc := send(t, mac, phone, stage(t, mac, indexed(39)), phoneID)
		ticket, err := phone.e.BeginApply(ctx, api.ApplyRequest{ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(bg, ticket.LeaseID) }()
		sequence++
		if err := phone.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: ticket.LeaseID, Epoch: epoch, Sequence: sequence, CopyID: marker + "write"}); err != nil {
			t.Fatal(err)
		}
		o := nextObservation(stage(t, phone, indexed(40)))
		o.CopyID = marker + o.CopyID
		before := sendCount(t, phone)
		got, err := phone.e.ObserveClipboard(ctx, o)
		check(t, phone, got, err, api.DispSubmitted, before)
	})
	run("unmarked-image-file", func(t *testing.T) {
		photo := func() api.ContentInput {
			return api.ContentInput{Files: []api.FileInput{fileIn("photo.bin", string(pngBytes(t)))}}
		}
		send(t, mac, phone, stage(t, mac, photo()), phoneID)
		capture(t, photo(), api.DispSubmitted)
	})
	run("explicit-repeat-after-image-write", func(t *testing.T) {
		pic := func() api.ContentInput { return picture(t, 47, png.NoCompression) }
		rc := send(t, mac, phone, stage(t, mac, pic()), phoneID)
		tk, err := phone.e.BeginApply(ctx, api.ApplyRequest{ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(bg, tk.LeaseID) }()
		sequence++
		if err := phone.e.ReportApplyResult(ctx, api.ApplyResult{Token: tk.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: stage(t, phone, pic()), Epoch: epoch, Sequence: sequence, CopyID: marker + "write"}); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			o := nextObservation(stage(t, phone, pic()))
			o.CopyID = marker + "write"
			o.UserInitiated = true
			before := sendCount(t, phone)
			got, err := phone.e.ObserveClipboard(ctx, o)
			check(t, phone, got, err, api.DispSubmitted, before)
		}
	})
	// Each capture uses a fresh native CopyID. Wait for the actual receiver
	// before making the next copy so a queued send cannot be superseded.
	copyToMac := func(t *testing.T, in api.ContentInput, want ...string) api.ReceivedContent {
		t.Helper()
		before := len(received(mac.e))
		capture(t, in, api.DispSubmitted)
		rows := received(mac.e)
		if len(rows) != before+1 || rows[0].PeerID != phoneID || rows[0].AutoApplySuperseded ||
			len(rows[0].Content.Parts) != len(want) {
			t.Fatal("independent copy did not reach the peer as an eligible receipt")
		}
		for i, body := range want {
			if len(in.Files) > 0 && rows[0].Content.Parts[i].Name != in.Files[i].Name {
				t.Fatal("file name changed in transit")
			}
			if readReceiptPart(t, mac.e, rows[0], i) != body {
				t.Fatalf("receiver bytes differ for part %d", i)
			}
		}
		return rows[0]
	}
	applySingle := func(t *testing.T, rc api.ReceivedContent, body string, baseline api.ContentInput, automatic bool) {
		t.Helper()
		ticket, err := phone.e.BeginApply(ctx, api.ApplyRequest{
			ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: automatic,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(ctx, ticket.LeaseID) }()
		active := state(t, phone.e).ActiveApply
		if active == nil || active.Kind != api.ApplyKindReceived || active.ReceiptID != rc.ReceiptID || active.HistoryID != "" {
			t.Fatal("the active clipboard write must keep the received intent and its receipt")
		}
		if ticket.ContentID != rc.Content.ID || len(rc.Content.Parts) != 1 || readAll(t, phone.e, ticket.LeaseID, rc.Content.Parts[0].ID) != body {
			t.Fatal("apply ticket lost the matching content")
		}
		sequence++
		if err := phone.e.ReportApplyResult(ctx, api.ApplyResult{
			Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, BaselineLeaseID: stage(t, phone, baseline),
			Epoch: epoch, Sequence: sequence, CopyID: fmt.Sprint(sequence),
		}); err != nil {
			t.Fatal(err)
		}
	}
	observeSameCopy := func(t *testing.T, in api.ContentInput) {
		t.Helper()
		sameID := fmt.Sprint(sequence)
		again := nextObservation(stage(t, phone, in))
		again.CopyID = sameID
		if got, err := phone.e.ObserveClipboard(ctx, again); err != nil || got.Disposition != api.DispUnchanged || got.OperationID != "" {
			t.Fatalf("unchanged copy observed again: %s (%v)", got.Disposition, err)
		}
	}
	run("clipboard-first", func(t *testing.T) {
		const message = "clipboard-first"
		phoneSends, macSends := sendCount(t, phone), sendCount(t, mac)
		first := copyToMac(t, text(message), message)
		observeSameCopy(t, text(message))
		back := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		if back.PeerID != macID || !back.AutoApplySuperseded || back.ApplyState != api.ApplyAvailable ||
			len(back.Content.Parts) != 1 || readReceiptPart(t, phone.e, back, 0) != message {
			t.Fatal("matching return must stay available for manual use only")
		}
		req := api.ApplyRequest{ReceiptID: back.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true}
		if _, err := phone.e.BeginApply(ctx, req); code(err) != api.CodeConflict {
			t.Fatalf("automatic application of the matching return: want conflict, got %v", err)
		}
		applySingle(t, back, message, text(message), false)
		time.Sleep(650 * time.Millisecond)
		onMac, onPhone := received(mac.e), received(phone.e)
		if len(onMac) == 0 || onMac[0].ReceiptID != first.ReceiptID || len(onPhone) == 0 || onPhone[0].ReceiptID != back.ReceiptID ||
			sendCount(t, phone) != phoneSends+1 || sendCount(t, mac) != macSends+1 {
			t.Fatal("expected both receipts to remain without further sends")
		}
	})
	run("new-copy-after-identical-receipts", func(t *testing.T) {
		const message = "identical-receipts"
		before := sendCount(t, phone)
		first := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		latest := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		rows := received(phone.e)
		if len(rows) < 2 || rows[0].ReceiptID != latest.ReceiptID || rows[1].ReceiptID != first.ReceiptID ||
			first.ReceiptID == latest.ReceiptID || rows[0].AutoApplySuperseded || !rows[1].AutoApplySuperseded {
			t.Fatal("expected two independent receipts with only the latest eligible")
		}
		applySingle(t, latest, message, text(message), true)
		if sendCount(t, phone) != before {
			t.Fatal("applying the latest receipt dispatched a copy")
		}
		copyToMac(t, text(message), message)
	})
	run("repeated-local-copies", func(t *testing.T) {
		var first api.ReceivedContent
		for _, message := range []string{"repeat-A", "repeat-A", "repeat-B", "repeat-A"} {
			next := copyToMac(t, text(message), message)
			if first.ReceiptID == "" {
				first = next
				continue
			}
			if next.ReceiptID == first.ReceiptID || first.HistoryID == "" || (next.HistoryID == first.HistoryID) != (message == "repeat-A") {
				t.Fatal("independent deliveries must reuse only the matching history record")
			}
		}
	})
	run("history-local-remote-local", func(t *testing.T) {
		const message = "history-return"
		list := func() api.HistoryPage {
			t.Helper()
			page, err := phone.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			return page
		}
		initial := list()
		first := copyToMac(t, text(message), message)
		item := list().Items[0]
		// The terminal sync summary can advance the revision after the
		// operation completes. Edit the version that includes that summary.
		eventually(t, "persist the first send result", func() bool {
			item = syncOf(t, phone.e, item.ID)
			return item.SyncState == api.HistorySyncSent
		})
		tags := []string{"favorite", "personal"}
		expires := time.Now().Add(time.Hour).UnixMilli()
		item, err := phone.e.UpdateItem(ctx, api.UpdateItemRequest{ID: item.ID, ExpectedRevision: item.Revision, Tags: &tags, ExpiresAtMs: &expires})
		if err != nil {
			t.Fatal(err)
		}
		copyToMac(t, text("history-intervening"), "history-intervening")
		before := sendCount(t, phone)
		back := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		if back.HistoryID != item.ID || back.AutoApplySuperseded || back.PeerID != macID || back.ApplyState != api.ApplyAvailable {
			t.Fatal("the return must reference the original row and remain eligible for received application")
		}
		assertTop := func(origin api.HistoryOrigin) api.HistoryItem {
			t.Helper()
			page := list()
			if len(page.Items) != len(initial.Items)+2 || page.NextCursor != "" {
				t.Fatal("a repeat changed history cardinality")
			}
			top := page.Items[0]
			if top.ID != item.ID || top.Origin != origin || top.CreatedAtMs != item.CreatedAtMs || top.Revision <= item.Revision ||
				top.LastSeenAtMs <= item.LastSeenAtMs || top.UpdatedAtMs < top.LastSeenAtMs ||
				!slices.Equal(top.Tags, tags) || top.ExpiresAtMs != expires || top.LastUsedAtMs != 0 {
				t.Fatal("repeat lost metadata, source, creation time or list position")
			}
			if ids := searchHitIDs(t, phone.e, api.HistorySearchQuery{TextTerms: []string{message}}); !slices.Equal(ids, []api.HistoryID{item.ID}) {
				t.Fatal("search must return exactly the original row")
			}
			return top
		}
		remote := assertTop(api.HistoryOrigin{Kind: api.OriginKindRemoteDevice, DeviceID: macID})
		applySingle(t, back, message, text(message), true)
		observeSameCopy(t, text(message))
		if sendCount(t, phone) != before || list().Items[0].LastUsedAtMs != 0 {
			t.Fatal("received application triggered a restore or a send")
		}
		repeated := copyToMac(t, text(message), message)
		if repeated.HistoryID != first.HistoryID || repeated.ReceiptID == first.ReceiptID {
			t.Fatal("the peer must retain one row and separate receipts")
		}
		local := assertTop(api.HistoryOrigin{Kind: api.OriginKindLocalSystem})
		if local.Revision <= remote.Revision || local.LastSeenAtMs < remote.LastSeenAtMs {
			t.Fatal("the renewed local capture did not advance the item revision")
		}
	})
	for _, tc := range []struct {
		name, mime, data string
	}{
		{"text", MimeText, "sharedsnapshot"},
		{"png", MimePNG, string(pngBytes(t))},
	} {
		run("history-channel-peer-clipboard-"+tc.name, func(t *testing.T) {
			input := func() api.ContentInput {
				return api.ContentInput{Representations: []api.RepresentationInput{rep(tc.mime, tc.data)}}
			}
			backend := &storeBackend{id: "test.channel", kind: plugin.TransportObjectStore, chans: true}
			receiver := newHost(t, api.DeviceInfo{OS: api.DeviceOSiOS}, api.PluginInstance{Plugin: backend})
			start(t, receiver)
			pairTwo(t, mac, receiver)
			channel := addCh(t, receiver, backend.id)
			if _, err := receiver.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
				t.Fatal(err)
			}
			if err := backend.rcv.Receive(ctx, channel.ID, plugin.Received{
				Transfer: "t1", View: "v1", Parts: []plugin.ReceivedPart{{MIME: tc.mime, Data: []byte(tc.data)}},
			}); err != nil {
				t.Fatal(err)
			}
			rows := received(receiver.e)
			if len(rows) != 1 || rows[0].ChannelID != channel.ID || rows[0].ReceiptID == "" || rows[0].HistoryID == "" {
				t.Fatal("missing external receipt or history")
			}
			external := rows[0]
			peer := send(t, mac, receiver, stage(t, mac, input()), selfID(receiver.e))
			if peer.PeerID != macID || peer.ReceiptID == "" || peer.ReceiptID == external.ReceiptID || peer.HistoryID != external.HistoryID {
				t.Fatal("peer and channel must keep separate receipts for one history item")
			}
			before := sendCount(t, receiver)
			got, err := receiver.e.ObserveClipboard(ctx, api.Observation{
				Epoch: epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: stage(t, receiver, input()), CopyID: "system-copy",
				// Model a host-reported ambiguous post-write image. Unmarked
				// independent copies are covered by image-fingerprint.
				LocalOnly: tc.mime == MimePNG,
			})
			check(t, receiver, got, err, api.DispLocalOnly, before)
			page, err := receiver.e.ListHistory(ctx, api.ListHistoryRequest{})
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != external.HistoryID || got.HistoryID != external.HistoryID {
				t.Fatal("the matching clipboard observation must reuse the channel and peer history item")
			}
			if ids := searchHitIDs(t, receiver.e, api.HistorySearchQuery{}); !slices.Equal(ids, []api.HistoryID{external.HistoryID}) {
				t.Fatal("search must return the shared history item exactly once")
			}
		})
	}
	run("history-representations", func(t *testing.T) {
		rich := func(html string, reverse bool) api.ContentInput {
			in := text("history-markup")
			in.Representations = append(in.Representations, rep(MimeHTML, html))
			if reverse {
				slices.Reverse(in.Representations)
			}
			return in
		}
		deliver := func(in api.ContentInput) api.HistoryID {
			return send(t, mac, phone, stage(t, mac, in), phoneID).HistoryID
		}
		plain := deliver(text("history-markup"))
		bold := deliver(rich("<b>history-markup</b>", false))
		italic := deliver(rich("<i>history-markup</i>", false))
		if plain == "" || bold == "" || italic == "" || plain == bold || italic == bold ||
			deliver(rich("<b>history-markup</b>", true)) != bold {
			t.Fatal("history must compare all representations independently of MIME order")
		}
		pic := deliver(picture(t, 88, png.NoCompression))
		if pic == "" || deliver(picture(t, 88, png.NoCompression)) != pic || deliver(picture(t, 89, png.NoCompression)) == pic {
			t.Fatal("image history must compare encoded bytes")
		}
	})
	run("same-name-and-size-local-files", func(t *testing.T) {
		var previous api.HistoryID
		for _, body := range []string{"local-A", "local-B"} {
			rc := copyToMac(t, file(body), body)
			if rc.HistoryID == "" || rc.HistoryID == previous {
				t.Fatal("files with different bytes must have distinct history IDs")
			}
			previous = rc.HistoryID
		}
		if rc := copyToMac(t, file("local-B"), "local-B"); rc.HistoryID != previous {
			t.Fatal("identical file snapshots should reuse the verified file")
		}
		handle, err := mac.e.RetainHistoryContent(ctx, previous)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = mac.e.ReleaseContent(bg, handle.LeaseID) }()
		again, err := mac.e.CommitContent(ctx, api.CommitRequest{RequestID: "cached-file-repeat", LeaseID: handle.LeaseID, LocalOnly: true})
		if err != nil || again.HistoryID != previous {
			t.Fatal("resubmitting a retained cached file changed its history identity")
		}
		path, err := mac.e.LocalFilePath(ctx, handle.LeaseID, handle.Content.Parts[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		// Simulate an editor overwriting the exposed cache file in place.
		if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
			t.Fatal(err)
		}
		next := copyToMac(t, file("local-B"), "local-B")
		if next.HistoryID == "" || next.HistoryID == previous {
			t.Fatal("a same-length cache edit matched the original file")
		}
		if rc := copyToMac(t, file("local-B"), "local-B"); rc.HistoryID != next.HistoryID {
			t.Fatal("the replacement history record was not reused")
		}
	})
	run("file-fingerprint", func(t *testing.T) {
		send(t, mac, phone, stage(t, mac, file("file-A")), phoneID)
		// Receipt metadata alone cannot identify who copied this file.
		copyToMac(t, file("file-A"), "file-A")
		copyToMac(t, file("file-B"), "file-B")
	})
	run("history-image-groups", func(t *testing.T) {
		backend := &storeBackend{id: "test.channel", kind: plugin.TransportObjectStore, chans: true}
		logs := new(captureHandler)
		receiver := loggedHost(t, api.DeviceInfo{OS: api.DeviceOSiOS}, logs, api.PluginInstance{Plugin: backend})
		start(t, receiver)
		pairTwo(t, mac, receiver)
		ch := addCh(t, receiver, backend.id)
		e := receiver.e
		if _, err := e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
			t.Fatal(err)
		}
		sample := func(shade uint8) string {
			data, err := io.ReadAll(picture(t, shade, png.NoCompression).Representations[0].Reader)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
		a, b, c := sample(61), sample(62), sample(63)
		if len(a) != len(b) || len(b) != len(c) || a == b || b == c || a == c {
			t.Fatal("invalid collision fixture")
		}
		fileInput := func(name, data string) api.ContentInput {
			f := fileIn(name, data)
			f.MIME = MimePNG
			return api.ContentInput{Files: []api.FileInput{f}}
		}
		if err := backend.rcv.Receive(ctx, ch.ID, plugin.Received{Transfer: "t1", View: "v1", Parts: []plugin.ReceivedPart{{MIME: MimePNG, Data: []byte(a)}}}); err != nil {
			t.Fatal(err)
		}
		rows := received(e)
		if len(rows) != 1 {
			t.Fatal("missing external image")
		}
		external := rows[0].HistoryID
		peer := send(t, mac, receiver, stage(t, mac, fileInput("one.png", b)), selfID(e))
		if peer.Content.Parts[0].MIME != "application/octet-stream" {
			t.Fatal("expected a file without MIME on the paired transport")
		}
		before := sendCount(t, receiver)
		got, err := e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 2, Mode: api.ObserveChange, CopyID: "system-copy", LeaseID: stage(t, receiver, fileInput("two.png", c)), LocalOnly: true})
		check(t, receiver, got, err, api.DispLocalOnly, before)
		eventually(t, "one decision per committed original", func() bool { return len(decisions(logs)) == 3 })
		summary := decisions(logs)
		if summary[0].level != slog.LevelDebug || summary[0].attrs["origin"] != "external" || summary[0].attrs["decision"] != "new" || summary[0].attrs["reason"] != "no_match" {
			t.Fatal("missing initial debug decision")
		}
		for i, origin := range []string{"device", "local"} {
			entry := summary[i+1]
			a := entry.attrs
			if entry.level != slog.LevelInfo || len(a) != 7 || a["decision"] != "new" || a["origin"] != origin || a["group"] != "joined" || a["members"] != fmt.Sprint(i+2) || a["elapsed_ms"] == "" || a["group_tag"] == "" || a["group_tag"] != summary[1].attrs["group_tag"] {
				t.Fatal("unexpected image join diagnostics")
			}
		}
		originals := map[api.HistoryID]string{external: a, peer.HistoryID: b, got.HistoryID: c}
		if len(originals) != 3 {
			t.Fatal("grouping reused an original")
		}
		for id, want := range originals {
			h, err := e.RetainHistoryContent(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.ReleaseContent(bg, h.LeaseID) })
			if readAll(t, e, h.LeaseID, h.Content.Parts[0].ID) != want {
				t.Fatal("grouping replaced the original bytes")
			}
		}
		expect := func(filter api.HistoryFilter, id api.HistoryID) {
			t.Helper()
			page, err := e.ListHistory(ctx, api.ListHistoryRequest{Filter: filter})
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != id {
				t.Fatalf("expected one matching original, got %d (%v)", len(page.Items), err)
			}
		}
		expect(api.HistoryFilter{}, got.HistoryID)
		expect(api.HistoryFilter{DeviceID: macID}, peer.HistoryID)
		expect(api.HistoryFilter{OriginKinds: []api.HistoryOriginKind{api.OriginKindExternal}}, external)
		if ids := searchHitIDs(t, e, api.HistorySearchQuery{}); !slices.Equal(ids, []api.HistoryID{got.HistoryID}) {
			t.Fatal("search split an image group")
		}
		local, err := e.GetItem(ctx, got.HistoryID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.DeleteItem(ctx, api.DeleteItemRequest{ID: local.ID, ExpectedRevision: local.Revision}); err != nil {
			t.Fatal(err)
		}
		expect(api.HistoryFilter{}, peer.HistoryID)
	})
	run("verified-file-write", func(t *testing.T) {
		const body = "verified-file"
		rc := send(t, mac, phone, stage(t, mac, file(body)), phoneID)
		before := sendCount(t, phone)
		applySingle(t, rc, body, file(body), true)
		observeSameCopy(t, file(body))
		if sendCount(t, phone) != before {
			t.Fatal("observing the verified file write dispatched a copy")
		}
		copyToMac(t, file(body), body)
	})
	run("unordered-file-batch", func(t *testing.T) {
		a := func() api.FileInput { return fileIn("clipboard-A.txt", "batch-A") }
		b := func() api.FileInput { return fileIn("clipboard-B.txt", "batch-B") }
		send(t, mac, phone, stage(t, mac, api.ContentInput{Files: []api.FileInput{a(), b()}}), phoneID)
		copyToMac(t, api.ContentInput{Files: []api.FileInput{b(), a()}}, "batch-B", "batch-A")
		copyToMac(t, api.ContentInput{Files: []api.FileInput{
			fileIn("clipboard-A.txt", "batch-B"), fileIn("clipboard-B.txt", "batch-A"),
		}}, "batch-B", "batch-A")
	})
	run("manual-send", func(t *testing.T) {
		const message = "user-sent"
		send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		send(t, phone, mac, stage(t, phone, text(message)), macID)
	})
	run("user-initiated-observation", func(t *testing.T) {
		const message = "user-observed"
		send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		before := sendCount(t, phone)
		observe := func(userInitiated bool) (api.ObservationResult, error) {
			observation := nextObservation(stage(t, phone, text(message)))
			observation.CopyID = ""
			observation.UserInitiated = userInitiated
			return phone.e.ObserveClipboard(ctx, observation)
		}
		got, err := observe(false)
		check(t, phone, got, err, api.DispLocalOnly, before)
		if got, err := observe(false); err != nil || got.Disposition != api.DispUnchanged {
			t.Fatalf("repeated automatic observation = %+v (%v), want %s", got, err, api.DispUnchanged)
		}
		got, err = observe(true)
		check(t, phone, got, err, api.DispSubmitted, before)
	})
	run("expired-receipt", func(t *testing.T) {
		const message = "expired-receipt"
		send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		// ReceivedAtMs precedes commit. The remote receipt confirms the echo window has started.
		time.Sleep(3100 * time.Millisecond)
		capture(t, text(message), api.DispSubmitted)
	})
	for _, pair := range []struct {
		name     string
		sender   api.DeviceOS
		receiver api.DeviceOS
	}{
		{"linux-to-ios", api.DeviceOSLinux, api.DeviceOSiOS},
		{"ios-to-linux", api.DeviceOSiOS, api.DeviceOSLinux},
		{"android-to-windows", api.DeviceOSAndroid, api.DeviceOSWindows},
		{"unknown-to-unknown", api.DeviceOSUnknown, api.DeviceOSUnknown},
	} {
		run(pair.name, func(t *testing.T) {
			sender := newHost(t, api.DeviceInfo{OS: pair.sender})
			receiver := newHost(t, api.DeviceInfo{OS: pair.receiver})
			start(t, sender)
			start(t, receiver)
			pairTwo(t, sender, receiver)
			eventually(t, "receiver learns the sender platform", func() bool {
				d, ok := listedDevice(receiver, sender)
				return ok && d.Info != nil && d.Info.OS == pair.sender
			})
			if _, err := receiver.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
				t.Fatal(err)
			}
			send(t, sender, receiver, stage(t, sender, text(pair.name)), selfID(receiver.e))
			before := sendCount(t, receiver)
			got, err := receiver.e.ObserveClipboard(ctx, api.Observation{
				Epoch: epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: stage(t, receiver, text(pair.name)), CopyID: "echo",
			})
			check(t, receiver, got, err, api.DispLocalOnly, before)
		})
	}
}

// A fresh profile per run exercises the public submission, search and reopen paths.
func TestHistoryRepeatE2E(t *testing.T) {
	ctx := t.Context()
	n := newContentNode(t, func(o *Options) {
		o.Settings = DefaultSettings()
		o.Settings.History.AutoCleanup = true
		o.Settings.History.MaxItems = 2
	})
	start(t, n)
	large := string(bytes.Repeat([]byte{'X'}, 300<<10))
	a := commitText(t, n.e, "first", large)
	b := commitText(t, n.e, "second", "different")
	p, err := n.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 1})
	if err != nil || len(p.Items) != 1 || p.NextCursor == "" || p.Items[0].ID != b.HistoryID {
		t.Fatal("missing first page before repeat")
	}
	if err := n.e.Close(ctx); err != nil {
		t.Fatal(err)
	}
	opts, f := newOpts(t, n.dir)
	opts.Settings = DefaultSettings()
	opts.Settings.History.MaxItems = 2
	e, err := New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(bg) })
	start(t, node{e, f, n.dir})
	again := commitText(t, e, "repeat", large)
	if again.HistoryID != a.HistoryID || historyText(t, e, a.HistoryID) != large {
		t.Fatal("restart lost the identity or durable blob")
	}
	for _, sort := range []api.HistorySearchSort{api.HistorySearchSortCreatedAt, api.HistorySearchSortRecentUse} {
		if ids := searchHitIDs(t, e, api.HistorySearchQuery{Sort: sort}); !slices.Equal(ids, []api.HistoryID{a.HistoryID, b.HistoryID}) {
			t.Fatal("repeat evicted another item or failed to reorder the search result")
		}
	}
	lease := importText(t, e, "new concurrent content")
	defer func() { _ = e.ReleaseContent(bg, lease.LeaseID) }()
	const writers = 6
	results := make(chan api.HistoryID, writers)
	for i := range writers {
		go func() {
			res, err := e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(fmt.Sprintf("parallel-%d", i)), LeaseID: lease.LeaseID})
			if err != nil {
				t.Errorf("concurrent submission failed: %v", err)
			}
			results <- res.HistoryID
		}()
	}
	first := <-results
	for range writers - 1 {
		if id := <-results; id == "" || id != first {
			t.Error("concurrent submissions produced more than one history ID")
		}
	}
	if ids := searchHitIDs(t, e, api.HistorySearchQuery{}); !slices.Equal(ids, []api.HistoryID{first, a.HistoryID}) {
		t.Fatal("count cleanup removed the wrong record after a repeat")
	}
	item, err := e.GetItem(ctx, first)
	if err != nil || item.Revision < writers {
		t.Fatal("lost a committed occurrence")
	}
	if err := e.DeleteItem(ctx, api.DeleteItemRequest{ID: first, ExpectedRevision: item.Revision}); err != nil {
		t.Fatal(err)
	}
	if next := commitText(t, e, "after-delete", "new concurrent content"); next.HistoryID == first {
		t.Fatal("deleted history was resurrected")
	}
}
