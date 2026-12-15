package engine_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/rendezvous/rvtest"
)

// TestDevicesPairingOfferExpiryDrill verifies W3 Devices ownership of offer
// expiry and timer isolation across replacement.
func TestDevicesPairingOfferExpiryDrill(t *testing.T) {
	ctx := t.Context()
	rv := rvtest.New()
	rv.TTL = 5 * time.Second
	defer rv.Close()

	net := newToggleTransport()
	settings := engine.DefaultSettings()
	settings.RendezvousURL = rv.URL
	e, err := engine.New(ctx, engine.Options{
		DataDir:  t.TempDir(),
		Settings: settings,
		Plugins:  []engineapi.PluginInstance{{Plugin: tailcat.NewOn(net), Builtin: true}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = e.Close(context.Background()) }()
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	c1, err := e.CreatePairingCode(ctx)
	if err != nil {
		t.Fatalf("CreatePairingCode 1: %v", err)
	}
	// Replace c1 quickly with c2; c1's old timer must never clear c2!
	time.Sleep(40 * time.Millisecond)
	c2, err := e.CreatePairingCode(ctx)
	if err != nil {
		t.Fatalf("CreatePairingCode 2: %v", err)
	}
	if c2.Code == "" || c2.Code == c1.Code {
		t.Fatalf("expected distinct replacement code: c1=%q c2=%q", c1.Code, c2.Code)
	}

	// Wait 320ms: under shipped OfferMaxLifetime (5m), c2 is still valid (TTL=5s);
	// under shortened OfferMaxLifetime (200ms) in the W3 Devices drill, c2 expires!
	time.Sleep(320 * time.Millisecond)
	wantStillValid := true
	got, active, err := e.GetPairingCode(ctx)
	if err != nil {
		t.Fatalf("GetPairingCode: %v", err)
	}
	if wantStillValid {
		if !active || got.Code != c2.Code {
			t.Fatalf("expected replacement code %q to remain active, got active=%v code=%q", c2.Code, active, got.Code)
		}
	} else {
		if active {
			t.Fatalf("expected shortened offer to expire, still active: %+v", got)
		}
	}
}

// TestPolicyAutoFileThresholdDrill verifies W3 Policy ownership of automatic
// file threshold filtering, keeping 1 byte below eligible and explicit sends
// governed by global/hard limits.
func TestPolicyAutoFileThresholdDrill(t *testing.T) {
	ctx := t.Context()
	const threshold = 64

	settings := engine.DefaultSettings()
	settings.BackendPolicies = map[engineapi.PluginID]engineapi.BackendSyncPolicy{
		engineapi.BackendTailcat: {Text: true, Images: true, Files: true, AutoFileMaxBytes: threshold},
	}
	senderNet, receiverNet := newToggleTransport(), newToggleTransport()
	newPeer := func(name string, net *toggleTransport) *engine.Engine {
		s := settings
		s.DeviceName = name
		e, err := engine.New(ctx, engine.Options{
			DataDir:  t.TempDir(),
			Settings: s,
			HostCapabilities: engineapi.HostCapabilities{
				ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText},
				ReadFiles: true, WriteFiles: true,
				Observe: engineapi.AbilityAvailable, Apply: engineapi.AbilityAvailable,
			},
			Plugins: []engineapi.PluginInstance{{Plugin: tailcat.NewOn(net), Builtin: true}},
		})
		if err != nil {
			t.Fatalf("New %s: %v", name, err)
		}
		if err := e.Start(ctx); err != nil {
			t.Fatalf("Start %s: %v", name, err)
		}
		t.Cleanup(func() { _ = e.Close(context.Background()) })
		return e
	}

	sender := newPeer("Sender", senderNet)
	receiver := newPeer("Receiver", receiverNet)
	_, recvID := pairAndConnect(t, sender, receiver)

	// Baseline observation.
	_, err := sender.ObserveClipboard(ctx, engineapi.Observation{Epoch: "ep-p", Sequence: 1, Mode: engineapi.ObserveBaseline})
	if err != nil {
		t.Fatalf("baseline: %v", err)
	}

	importFile := func(name string, size int) engineapi.ContentHandle {
		data := bytes.Repeat([]byte("x"), size)
		h, err := sender.ImportContent(ctx, engineapi.ContentInput{
			Files: []engineapi.FileInput{{Name: name, Size: int64(size), Reader: bytes.NewReader(data)}},
		})
		if err != nil {
			t.Fatalf("ImportContent %s: %v", name, err)
		}
		return h
	}

	// 1. One byte below threshold (63 bytes) is ALWAYS eligible for automatic send.
	hBelow := importFile("below.bin", threshold-1)
	resBelow, err := sender.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: "ep-p", Sequence: 2, Mode: engineapi.ObserveChange, LeaseID: hBelow.LeaseID,
	})
	_ = sender.ReleaseContent(ctx, hBelow.LeaseID)
	if err != nil || resBelow.Disposition != engineapi.DispSubmitted {
		t.Fatalf("63-byte auto file: got %+v err=%v, want submitted", resBelow, err)
	}

	// 2. Exact threshold (64 bytes): admitted under shipped rule (>), excluded under >= drill.
	wantExactDisp := engineapi.DispSubmitted
	hExact := importFile("exact.bin", threshold)
	resExact, err := sender.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: "ep-p", Sequence: 3, Mode: engineapi.ObserveChange, LeaseID: hExact.LeaseID,
	})
	_ = sender.ReleaseContent(ctx, hExact.LeaseID)
	if err != nil || resExact.Disposition != wantExactDisp {
		t.Fatalf("64-byte auto file: got %+v err=%v, want %q", resExact, err, wantExactDisp)
	}

	// 3. Explicit send of exact threshold (and above) ALWAYS succeeds under global/hard limits.
	hExplicit := importFile("explicit.bin", threshold+10)
	subRes, err := sender.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "w3-explicit-file", LeaseID: hExplicit.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(recvID)},
	})
	_ = sender.ReleaseContent(ctx, hExplicit.LeaseID)
	if err != nil || subRes.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("explicit file send: got %+v err=%v, want queued", subRes, err)
	}
}
