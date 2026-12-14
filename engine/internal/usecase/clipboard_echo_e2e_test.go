package usecase

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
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

	newHost := func(t *testing.T, info DeviceInfo) node {
		t.Helper()
		return newContentNode(t, func(o *Options) {
			o.LocalDeviceInfo = info
			o.HostCapabilities = HostCapabilities{
				ReadFormats: []string{content.MimeText, content.MimeHTML, content.MimePNG}, WriteFormats: []string{content.MimeText, content.MimeHTML, content.MimePNG},
				ReadFiles: true, WriteFiles: true, Observe: AbilityAvailable, Apply: AbilityAvailable,
			}
		})
	}
	mac := newHost(t, DeviceInfo{Kind: DeviceKindComputer, OS: DeviceOSMacOS})
	phone := newHost(t, DeviceInfo{Kind: DeviceKindPhone, OS: DeviceOSiOS})
	start(t, mac)
	start(t, phone)
	pairTwo(t, mac, phone)
	eventually(t, "phone receives Mac classification", func() bool {
		d, ok := listedDevice(phone, mac)
		return ok && d.Info != nil && d.Info.OS == DeviceOSMacOS
	})
	_, err := phone.e.ObserveClipboard(ctx, Observation{Epoch: epoch, Sequence: 1, Mode: ObserveBaseline})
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
			if op.Kind == OperationSend {
				n++
			}
		}
		return n
	}
	stage := func(t *testing.T, node node, in content.Input) content.LeaseID {
		t.Helper()
		h, err := node.e.ImportContent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = node.e.ReleaseContent(bg, h.LeaseID) })
		return h.LeaseID
	}
	send := func(t *testing.T, from, to node, lease content.LeaseID, target ids.Device) ReceivedContent {
		t.Helper()
		before := received(to.e)
		result, err := from.e.CommitContent(ctx, CommitRequest{
			RequestID: RequestID(t.Name()), LeaseID: lease, DeviceIDs: []ids.Device{target},
		})
		if err != nil || result.OperationID == "" {
			t.Fatalf("manual send did not queue: %+v (%v)", result, err)
		}
		op := waitSend(t, from.e, result.OperationID)
		if len(op.Targets) != 1 || op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteReceived {
			t.Fatalf("send did not get a receiver receipt: %+v", op)
		}
		after := received(to.e)
		if len(after) != len(before)+1 {
			t.Fatalf("received count = %d, want %d", len(after), len(before)+1)
		}
		return after[0]
	}
	nextObservation := func(lease content.LeaseID) Observation {
		sequence++
		return Observation{Epoch: epoch, Sequence: sequence, Mode: ObserveChange, LeaseID: lease, CopyID: fmt.Sprint(sequence)}
	}
	check := func(t *testing.T, receiver node, got ObservationResult, err error, want Disposition, before int) {
		t.Helper()
		if err != nil || got.Disposition != want {
			t.Fatalf("observation = %+v (%v), want %s", got, err, want)
		}
		if _, err := receiver.e.GetItem(ctx, got.HistoryID); err != nil {
			t.Fatalf("observation history: %v", err)
		}
		if want == DispLocalOnly {
			if got.OperationID != "" || sendCount(t, receiver) != before {
				t.Fatalf("local-only observation dispatched: %+v", got)
			}
		} else {
			op := waitSend(t, receiver.e, got.OperationID)
			if len(op.Targets) == 0 || op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteReceived || sendCount(t, receiver) != before+1 {
				t.Fatalf("observation did not dispatch: %+v", op)
			}
		}
	}
	capture := func(t *testing.T, in content.Input, want Disposition) {
		t.Helper()
		before := sendCount(t, phone)
		got, err := phone.e.ObserveClipboard(ctx, nextObservation(stage(t, phone, in)))
		check(t, phone, got, err, want, before)
	}
	text := func(s string) content.Input {
		return content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, s)}}
	}
	file := func(s string) content.Input {
		return content.Input{Files: []content.FileInput{fileIn("clipboard-fixture.txt", s)}}
	}
	picture := func(t *testing.T, shade uint8, compression png.CompressionLevel) content.Input {
		t.Helper()
		img := image.NewGray(image.Rect(0, 0, 2, 2))
		img.SetGray(0, 0, color.Gray{Y: shade})
		var data bytes.Buffer
		enc := png.Encoder{CompressionLevel: compression}
		if err := enc.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		return content.Input{Representations: []content.RepresentationInput{{
			MIME: content.MimePNG, Size: int64(data.Len()), Reader: bytes.NewReader(data.Bytes()),
		}}}
	}
	run := func(name string, scenario func(*testing.T)) {
		if t.Run(name, scenario) {
			cases = append(cases, name)
		}
	}

	run("receipt-first-after-deferred-apply", func(t *testing.T) {
		const message = "receipt-first"
		rc := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		ticket, err := phone.e.BeginApply(ctx, ApplyRequest{
			ReceiptID: rc.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: sequence, Automatic: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = phone.e.ReleaseContent(ctx, ticket.LeaseID) }()
		if err := phone.e.ReportApplyResult(ctx, ApplyResult{
			Token: ticket.Token, Outcome: ApplyOutcomeDeferred, ErrorCode: "conflict",
		}); err != nil {
			t.Fatal(err)
		}
		capture(t, text(message), DispLocalOnly)
	})
	run("different-text-same-length", func(t *testing.T) {
		send(t, mac, phone, stage(t, mac, text("text-A")), phoneID)
		capture(t, text("text-B"), DispSubmitted)
	})
	run("rich-text-fingerprint", func(t *testing.T) {
		richText := func(plain, html string) content.Input {
			return content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, plain), rep(content.MimeHTML, html)}}
		}
		rc := send(t, mac, phone, stage(t, mac, richText("rich", "<b>rich</b>")), phoneID)
		if len(rc.Content.Parts) != 2 {
			t.Fatalf("expected plain text and HTML in the receipt, got %d parts", len(rc.Content.Parts))
		}
		capture(t, richText("rich", "<b>rich</b>"), DispLocalOnly)
		capture(t, text("rich"), DispLocalOnly)
		capture(t, richText("rich", "<i>rich</i>"), DispSubmitted)
		capture(t, text("other"), DispSubmitted)
	})
	run("plain-to-rich-projection", func(t *testing.T) {
		richText := func(plain, html string) content.Input {
			return content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, plain), rep(content.MimeHTML, html)}}
		}
		send(t, mac, phone, stage(t, mac, text("plain-proj")), phoneID)
		capture(t, richText("plain-proj", "<p>plain-proj</p>"), DispLocalOnly)
		capture(t, richText("plain-other", "<p>plain-other</p>"), DispSubmitted)
	})
	run("clipboard-first", func(t *testing.T) {
		const message = "clipboard-first"
		remoteLease := stage(t, mac, text(message))
		observation := nextObservation(stage(t, phone, text(message)))
		before := sendCount(t, phone)
		type outcome struct {
			result ObservationResult
			err    error
		}
		done := make(chan outcome, 1)
		go func() {
			result, err := phone.e.ObserveClipboard(ctx, observation)
			done <- outcome{result: result, err: err}
		}()
		eventually(t, "clipboard observation is admitted", func() bool {
			phone.e.lifetime.Lock()
			defer phone.e.lifetime.Unlock()
			_, sequence := phone.e.clipboardLifecycle.Checkpoint()
			return sequence == observation.Sequence
		})
		send(t, mac, phone, remoteLease, phoneID)
		got := <-done
		check(t, phone, got.result, got.err, DispLocalOnly, before)
	})
	run("image-fingerprint", func(t *testing.T) {
		send(t, mac, phone, stage(t, mac, picture(t, 24, png.NoCompression)), phoneID)
		capture(t, picture(t, 24, png.NoCompression), DispLocalOnly)
		capture(t, picture(t, 24, png.BestCompression), DispLocalOnly)
		capture(t, picture(t, 25, png.NoCompression), DispSubmitted)
	})
	run("file-fingerprint", func(t *testing.T) {
		send(t, mac, phone, stage(t, mac, file("file-A")), phoneID)
		capture(t, file("file-A"), DispLocalOnly)
		capture(t, file("file-B"), DispSubmitted)
	})
	run("unordered-file-batch", func(t *testing.T) {
		a := func() content.FileInput { return fileIn("clipboard-A.txt", "batch-A") }
		b := func() content.FileInput { return fileIn("clipboard-B.txt", "batch-B") }
		send(t, mac, phone, stage(t, mac, content.Input{Files: []content.FileInput{a(), b()}}), phoneID)
		capture(t, content.Input{Files: []content.FileInput{b(), a()}}, DispLocalOnly)
		capture(t, content.Input{Files: []content.FileInput{
			fileIn("clipboard-A.txt", "batch-B"), fileIn("clipboard-B.txt", "batch-A"),
		}}, DispSubmitted)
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
		observe := func(userInitiated bool) (ObservationResult, error) {
			observation := nextObservation(stage(t, phone, text(message)))
			observation.CopyID = ""
			observation.UserInitiated = userInitiated
			return phone.e.ObserveClipboard(ctx, observation)
		}
		got, err := observe(false)
		check(t, phone, got, err, DispLocalOnly, before)
		if got, err := observe(false); err != nil || got.Disposition != DispUnchanged {
			t.Fatalf("repeated automatic observation = %+v (%v), want %s", got, err, DispUnchanged)
		}
		got, err = observe(true)
		check(t, phone, got, err, DispSubmitted, before)
	})
	run("expired-receipt", func(t *testing.T) {
		const message = "expired-receipt"
		rc := send(t, mac, phone, stage(t, mac, text(message)), phoneID)
		time.Sleep(time.Until(time.UnixMilli(rc.ReceivedAtMs).Add(3100 * time.Millisecond)))
		capture(t, text(message), DispSubmitted)
	})
	for _, pair := range []struct {
		name     string
		sender   DeviceOS
		receiver DeviceOS
	}{
		{"linux-to-ios", DeviceOSLinux, DeviceOSiOS},
		{"ios-to-linux", DeviceOSiOS, DeviceOSLinux},
		{"android-to-windows", DeviceOSAndroid, DeviceOSWindows},
		{"unknown-to-unknown", DeviceOSUnknown, DeviceOSUnknown},
	} {
		run(pair.name, func(t *testing.T) {
			sender := newHost(t, DeviceInfo{OS: pair.sender})
			receiver := newHost(t, DeviceInfo{OS: pair.receiver})
			start(t, sender)
			start(t, receiver)
			pairTwo(t, sender, receiver)
			eventually(t, "receiver learns the sender platform", func() bool {
				d, ok := listedDevice(receiver, sender)
				return ok && d.Info != nil && d.Info.OS == pair.sender
			})
			if _, err := receiver.e.ObserveClipboard(ctx, Observation{Epoch: epoch, Sequence: 1, Mode: ObserveBaseline}); err != nil {
				t.Fatal(err)
			}
			send(t, sender, receiver, stage(t, sender, text(pair.name)), selfID(receiver.e))
			before := sendCount(t, receiver)
			got, err := receiver.e.ObserveClipboard(ctx, Observation{
				Epoch: epoch, Sequence: 2, Mode: ObserveChange, LeaseID: stage(t, receiver, text(pair.name)), CopyID: "echo",
			})
			check(t, receiver, got, err, DispLocalOnly, before)
		})
	}
}
