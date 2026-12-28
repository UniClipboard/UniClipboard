package devices

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestFormatSeenSecondsVsLastActiveMs(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 21, 15, 30, 0, 0, loc)

	if got := formatSeen(0); got != "" {
		t.Fatalf("formatSeen(0) = %q, want empty", got)
	}
	if got := formatLastActiveMs(0); got != "" {
		t.Fatalf("formatLastActiveMs(0) = %q, want empty", got)
	}

	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"just now", now.Add(-20 * time.Second), "刚刚"},
		{"minutes ago", now.Add(-12 * time.Minute), "12 分钟前"},
		{"earlier today", time.Date(2026, 11, 21, 9, 5, 0, 0, loc), "今天 09:05"},
		{"yesterday", time.Date(2026, 11, 20, 18, 2, 0, 0, loc), "昨天 18:02"},
		{"older", time.Date(2026, 11, 10, 8, 15, 0, 0, loc), "2026-11-10 08:15"},
	}
	for _, tc := range cases {
		if got := formatRelativeAt(tc.at, now); got != tc.want {
			t.Errorf("%s: formatRelativeAt = %q, want %q", tc.name, got, tc.want)
		}
	}

	// Verify seconds vs milliseconds units never produce 1970 dates.
	sec := time.Now().Add(-5 * time.Minute).Unix()
	if got := formatSeen(sec); got != "5 分钟前" && got != "4 分钟前" && got != "6 分钟前" {
		t.Fatalf("formatSeen(Unix seconds) = %q, want ~5 分钟前 (must not treat seconds as ms)", got)
	}
	ms := time.Now().Add(-5 * time.Minute).UnixMilli()
	if got := formatLastActiveMs(ms); got != "5 分钟前" && got != "4 分钟前" && got != "6 分钟前" {
		t.Fatalf("formatLastActiveMs(Unix ms) = %q, want ~5 分钟前", got)
	}
}

func TestDeviceAggregateStatus(t *testing.T) {
	d := &Page{host: Host{Translate: func(s string) string { return s }}}
	cases := []struct {
		name   string
		dev    device
		text   string
		tone   desktopkit.StatusTone
		online bool
	}{
		{
			name:   "local",
			dev:    device{id: "local", name: "MacBook"},
			text:   "本机",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name:   "no paths",
			dev:    device{id: "spare", name: "备机"},
			text:   "无路径",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "only pending path counts as no authorized path",
			dev: device{id: "p", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "pending", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "无路径",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "all paused",
			dev: device{id: "phone", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: false, connection: "connected"},
			}},
			text:   "已暂停",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "partial online 1/2",
			dev: device{id: "linux", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "connected"},
				{id: "b2", instanceID: "e2e.work", state: "authorized", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "在线 · 1/2",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name: "all online 2/2",
			dev: device{id: "linux2", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "connected"},
				{id: "b2", instanceID: "e2e.work", state: "authorized", syncEnabled: true, connection: "connected"},
			}},
			text:   "在线",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name: "offline",
			dev: device{id: "win", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "离线",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, tone, online := d.deviceAggregateStatus(tc.dev)
			if text != tc.text || tone != tc.tone || online != tc.online {
				t.Fatalf("got (%q, %v, %v), want (%q, %v, %v)", text, tone, online, tc.text, tc.tone, tc.online)
			}
		})
	}
}

func TestPreciseInlineApprovalFiltering(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	d.deviceTask = "invite"
	status := api.Status{Pending: []api.PendingPeer{
		{ID: "old-peer", Name: "Old", Revision: 3, ByCode: true, Paths: []engineapi.DeviceBinding{{ID: "b0", InstanceID: "e2e.work", State: "pending"}}},
	}}
	d.app.Devices.Accept(status, false)
	d.observeReviews()
	d.actions.OpenPairing("e2e.work", []string{"e2e.work"})
	// Pre-existing pending request must NOT hijack the pairing sheet.
	if got := d.matchingInlinePending(); got != nil {
		t.Fatalf("pre-existing pending hijacked inline approval: %+v", got)
	}

	// Unrelated new pending on a different backend (not byCode) must NOT hijack either.
	status.Pending = append(status.Pending, api.PendingPeer{
		ID: "other-be", Name: "Other", Revision: 1, ByCode: false,
		Paths: []engineapi.DeviceBinding{{ID: "b1", InstanceID: "builtin.tailcat", State: "pending"}},
	})
	d.app.Devices.Accept(status, false)
	d.observeReviews()
	if got := d.matchingInlinePending(); got != nil {
		t.Fatalf("different-backend pending hijacked inline approval: %+v", got)
	}

	// New pending matching active pairing backend MUST match.
	status.Pending = append(status.Pending, api.PendingPeer{
		ID: "new-peer", Name: "New", Revision: 1, ByCode: false,
		Paths: []engineapi.DeviceBinding{{ID: "b2", InstanceID: "e2e.work", State: "pending"}},
	})
	d.app.Devices.Accept(status, false)
	d.observeReviews()
	got := d.matchingInlinePending()
	if got == nil || got.ID != "new-peer" {
		t.Fatalf("expected new-peer match, got %+v", got)
	}

	// When waiting on join.ID, ONLY join.ID matches.
	d.deviceTask = "wait"
	d.actions.Pairing.Join = &devmodel.Join{ID: "other-be"}
	got = d.matchingInlinePending()
	if got == nil || got.ID != "other-be" {
		t.Fatalf("wait mode expected join.ID match (other-be), got %+v", got)
	}
}

func TestCaptureDevicePolicyEvidence(t *testing.T) {
	outDir := os.Getenv("UNIC_DEVICE_POLICY_EVIDENCE_DIR")
	if outDir == "" {
		t.Skip("set UNIC_DEVICE_POLICY_EVIDENCE_DIR to export screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	makeScreenshotState := func(theme string) *deviceSurface {
		d := newDeviceSurface(t, theme, nil)
		d.app.Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: "ch-wetype", Name: "WeType", Kind: "external", BackendID: "unic.wxime", Enabled: true, AutoApply: true}}}, false)
		d.observeReviews()
		d.actions.Pairing.Channels = []desktopmodel.SyncChannel{
			{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", State: "running", Pairing: true},
			{ID: "unic.wxime", ImplementationID: "unic.wxime", State: "running", ExternalChannels: true},
		}
		d.devices = []device{
			{id: "local", name: "LNG-8XN9C54"},
			{
				id: "peer-1", name: "Mac-mini.local", lastSeen: "今天 10:57",
				fingerprint: "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
				bindings: []deviceBinding{{
					id: "b1", instanceID: "builtin.tailcat", implementationID: "builtin.tailcat",
					state: "authorized", syncEnabled: true, connection: "disconnected",
					lastActive: "今天 10:57", policy: engine.DefaultBindingSyncPolicy(),
				}},
			},
			{
				id: "peer-2", name: "M02 Physical", lastSeen: "今天 13:18",
				fingerprint: "BE67 5F51 6005 18C8 1D3B BFEE DA2E 8F2B",
				bindings: []deviceBinding{{
					id: "b2", instanceID: "builtin.tailcat", implementationID: "builtin.tailcat",
					state: "authorized", syncEnabled: true, connection: "disconnected",
					lastActive: "今天 13:18",
					policy: engineapi.BindingSyncPolicy{
						Text:   engineapi.SyncDirectionBidirectional,
						Images: engineapi.SyncDirectionSendOnly,
						Files:  engineapi.SyncDirectionDisabled,
					},
				}},
			},
		}
		d.candidates = []desktopmodel.DeviceCandidate{
			{ID: "cand-1", Name: "MARKEA46", IntroducedBy: []string{"Mac-mini.local"}, BackendID: "builtin.tailcat"},
		}
		d.deviceList.Value = "peer-2"
		d.expandedBindings = map[string]bool{"b2": true}
		return d
	}

	// 1. Light mode: three devices on the map and one expanded policy.
	dLight := makeScreenshotState("light")
	ttLight := ui.NewTesterWith(func() { dLight.view() }, 1120, 760, ui.TesterOptions{Dark: false})
	ttLight.SetScale(2)
	ttLight.Frame()
	save("01-devices-light-aligned-and-policy.png", ttLight)

	// 2. Dark mode: upper-layer channel ceiling lock on Files + custom policy.
	dDark := makeScreenshotState("dark")
	dDark.actions.Pairing.Channels[0].NoFiles = true
	dDark.devices[2].bindings[0].policy = engineapi.BindingSyncPolicy{
		Text:   engineapi.SyncDirectionReceiveOnly,
		Images: engineapi.SyncDirectionBidirectional,
		Files:  engineapi.SyncDirectionBidirectional,
	}
	ttDark := ui.NewTesterWith(func() { dDark.view() }, 1120, 760, ui.TesterOptions{Dark: true})
	ttDark.SetScale(2)
	ttDark.Frame()
	save("02-devices-dark-channel-ceiling.png", ttDark)

	// 3. Multi-channel device: 2 independent channels on one device (one expanded, one collapsed with summary).
	dMulti := newDeviceSurface(t, "light", nil)
	dMulti.deviceList.Value = "linux"
	for i := range dMulti.devices {
		if dMulti.devices[i].id == "linux" && len(dMulti.devices[i].bindings) >= 2 {
			dMulti.devices[i].bindings[0].policy = engineapi.BindingSyncPolicy{
				Text:   engineapi.SyncDirectionSendOnly,
				Images: engineapi.SyncDirectionSendOnly,
				Files:  engineapi.SyncDirectionSendOnly,
			}
			dMulti.devices[i].bindings[1].policy = engineapi.BindingSyncPolicy{
				Text:   engineapi.SyncDirectionBidirectional,
				Images: engineapi.SyncDirectionReceiveOnly,
				Files:  engineapi.SyncDirectionDisabled,
			}
			dMulti.expandedBindings = map[string]bool{
				dMulti.devices[i].bindings[0].id: true,
				dMulti.devices[i].bindings[1].id: false,
			}
		}
	}
	ttMulti := ui.NewTesterWith(func() { dMulti.view() }, 1120, 760, ui.TesterOptions{Dark: false})
	ttMulti.SetScale(2)
	ttMulti.Frame()
	save("03-devices-multi-channel-policy.png", ttMulti)
}

func TestPairingUnavailableErrorVisual(t *testing.T) {
	outDir := os.Getenv("UNIC_SAVE_PAIRING_ERROR_SHOTS")
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const errMsg = "对应同步渠道或网络当前不可用，请检查网络连接与插件状态。"
	cases := []struct {
		name  string
		lang  string
		theme string
		task  string
	}{
		{name: "01-pairing-connect-unavailable-en-dark.png", lang: "en", theme: "dark", task: "connect"},
		{name: "02-pairing-connect-unavailable-zh-light.png", lang: "zh-CN", theme: "light", task: "connect"},
		{name: "03-pairing-connect-unavailable-de-dark.png", lang: "de", theme: "dark", task: "connect"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newDeviceSurface(t, tc.theme, nil)
			d.language = tc.lang
			d.deviceList.Value = "local"
			d.deviceTask = tc.task
			d.connectInput = "123-456"
			d.fieldError = errMsg
			d.actions.Pairing.Backend = "builtin.tailcat"
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: tc.theme == "dark"})
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			translated := d.tr(errMsg)
			if !tt.HasText(translated) {
				t.Fatalf("missing translated unavailable error text %q in rendered pairing modal", translated)
			}
			if outDir != "" {
				var buf bytes.Buffer
				if err := png.Encode(&buf, tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(outDir, tc.name), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDeviceAggregateStatusDetailedStates(t *testing.T) {
	d := &Page{host: Host{Translate: func(s string) string { return s }}}

	cases := []struct {
		name       string
		bindings   []deviceBinding
		wantText   string
		wantTone   desktopkit.StatusTone
		wantOnline bool
	}{
		{
			name: "connected direct",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "direct", latencyMs: 4,
			}},
			wantText: "在线 · 直连", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connected derp",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "derp", latencyMs: 42,
			}},
			wantText: "在线 · 中继", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connected unknown path",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "unknown",
			}},
			wantText: "在线", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connecting",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connecting",
			}},
			wantText: "重连中", wantTone: desktopkit.StatusWarning, wantOnline: false,
		},
		{
			name: "disconnected",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "disconnected",
			}},
			wantText: "离线", wantTone: desktopkit.StatusNeutral, wantOnline: false,
		},
		{
			name: "paused",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: false, connection: "connecting",
			}},
			wantText: "已暂停", wantTone: desktopkit.StatusNeutral, wantOnline: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotTone, gotOnline := d.deviceAggregateStatus(device{id: "dev-1", bindings: tc.bindings})
			if gotText != tc.wantText || gotTone != tc.wantTone || gotOnline != tc.wantOnline {
				t.Fatalf("got (%q, %v, %v), want (%q, %v, %v)", gotText, gotTone, gotOnline, tc.wantText, tc.wantTone, tc.wantOnline)
			}
		})
	}
}
