package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestParseDefaultsAndValues(t *testing.T) {
	c, err := Parse([]byte(""))
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("empty file: %+v, %v", c, err)
	}
	if s := c.Settings(); s.Sync.CrossNetworkFileMaxBytes != 100<<20 || !s.Sync.LanDirect.Enabled || s.Storage.MaxBytes != 4<<30 {
		t.Fatalf("unexpected sync or storage defaults: %+v, %+v", s.Sync, s.Storage)
	}
	atCap, err := Parse([]byte("[limits]\nmax_file_bytes = \"2GiB\"\n[file_cache]\nmax_bytes = \"500MB\""))
	if err != nil || atCap.Sync.CrossNetworkFileMaxBytes != 100<<20 || atCap.Storage.MaxBytes != 4<<30 {
		t.Fatalf("mapped limits = %d, %d, err = %v", atCap.Sync.CrossNetworkFileMaxBytes, atCap.Storage.MaxBytes, err)
	}
	unlimited, err := Parse([]byte("[limits]\nmax_file_bytes = 0"))
	if err != nil || unlimited.Sync.CrossNetworkFileMaxBytes != 100<<20 {
		t.Fatalf("legacy unlimited file limit: %d, %v", unlimited.Sync.CrossNetworkFileMaxBytes, err)
	}
	disabled, err := Parse([]byte("[sync]\ncross_network_file_max_bytes = 0\n[limits]\nmax_file_bytes = \"20MiB\""))
	if err != nil || disabled.Settings().Sync.CrossNetworkFileMaxBytes != 0 {
		t.Fatalf("explicitly disabled file sync: %d, %v", disabled.Settings().Sync.CrossNetworkFileMaxBytes, err)
	}
	c, err = Parse([]byte(`
device_name = "laptop"
[limits]
max_file_bytes = "512MB"
max_total_bytes = 1048576
[sync]
enabled = false
[plugins.instances."builtin.tailcat".sync]
images = false
auto_file_max_bytes = "100MB"
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.DeviceName != "laptop" || c.Sync.CrossNetworkFileMaxBytes != 1<<20 ||
		c.Sync.Enabled {
		t.Errorf("unexpected: %+v", c)
	}
	p := c.Settings().BackendPolicies[engineapi.BackendTailcat]
	if p.Images || !p.Text || !p.Files || p.AutoFileMaxBytes != 0 {
		t.Errorf("policy = %+v (omitted booleans must stay true)", p)
	}
	if got := c.Desktop.QuickPanelPositionOrDefault(); got != "center" {
		t.Errorf("default quick_panel_position = %q, want center", got)
	}
	if got := c.Desktop.QuickPanelCacheOrDefault(); got != QuickPanelCacheLow {
		t.Errorf("default quick_panel_cache = %q, want %q", got, QuickPanelCacheLow)
	}
	for _, cache := range []string{QuickPanelCacheLow, QuickPanelCacheHot} {
		parsed, err := Parse([]byte("[desktop]\nquick_panel_cache = \"" + cache + "\"\n"))
		if err != nil {
			t.Fatalf("parse quick_panel_cache=%q: %v", cache, err)
		}
		if parsed.Desktop.QuickPanelCache != cache || parsed.Desktop.QuickPanelCacheOrDefault() != cache {
			t.Errorf("quick_panel_cache = %q, want %q", parsed.Desktop.QuickPanelCacheOrDefault(), cache)
		}
	}
	if _, err := Parse([]byte("[desktop]\nquick_panel_cache = \"invalid\"\n")); err == nil {
		t.Fatal("invalid quick_panel_cache was accepted")
	}
	for _, pos := range []string{"center", "cursor", "caret"} {
		parsed, err := Parse([]byte("[desktop]\nquick_panel_position = \"" + pos + "\"\n"))
		if err != nil {
			t.Fatalf("parse quick_panel_position=%q: %v", pos, err)
		}
		if parsed.Desktop.QuickPanelPosition != pos || parsed.Desktop.QuickPanelPositionOrDefault() != pos {
			t.Errorf("quick_panel_position = %q, want %q", parsed.Desktop.QuickPanelPosition, pos)
		}
	}
	if !c.Desktop.QuickPanelFlipAboveOrDefault() {
		t.Error("default quick_panel_flip_above = false, want true")
	}
	for _, want := range []bool{false, true} {
		raw := "[desktop]\nquick_panel_flip_above = false\n"
		if want {
			raw = "[desktop]\nquick_panel_flip_above = true\n"
		}
		parsed, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("parse quick_panel_flip_above=%v: %v", want, err)
		}
		if parsed.Desktop.QuickPanelFlipAbove == nil || parsed.Desktop.QuickPanelFlipAboveOrDefault() != want {
			t.Errorf("quick_panel_flip_above = %v, want %v", parsed.Desktop.QuickPanelFlipAboveOrDefault(), want)
		}
	}
}

func TestQuickPanelSwappedCtrlSuperLabels(t *testing.T) {
	if Default().Desktop.QuickPanelSwappedCtrlSuperLabels {
		t.Fatal("swapped modifier labels must be opt-in")
	}
	c, err := Parse([]byte("[desktop]\nquick_panel_swapped_ctrl_super_labels = true\n"))
	if err != nil || !c.Desktop.QuickPanelSwappedCtrlSuperLabels {
		t.Fatalf("enable swapped labels: %v", err)
	}
}

func TestRelayConfigParseAndRedaction(t *testing.T) {
	c, err := Parse([]byte(`
[sync.relay]
enabled = true
url = "https://relay.example.com/"
access_key = "super-secret-relay-key"
max_bytes = "30MB"
`))
	if err != nil {
		t.Fatalf("Parse relay config: %v", err)
	}
	s := c.Settings()
	if !s.Sync.Relay.Enabled || s.Sync.Relay.URL != "https://relay.example.com/" ||
		s.Sync.Relay.AccessKey != "super-secret-relay-key" || s.Sync.Relay.MaxBytes != 30<<20 {
		t.Fatalf("unexpected relay settings: %+v", s.Sync.Relay)
	}
	// AccessKey must never leak in GET /v1/config JSON or Engine settings JSON.
	cfgJSON, err := json.Marshal(Static(c).State())
	if err != nil {
		t.Fatalf("marshal config state: %v", err)
	}
	if strings.Contains(string(cfgJSON), "super-secret-relay-key") {
		t.Fatalf("relay access_key leaked in config state JSON: %s", cfgJSON)
	}
	engJSON, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal engine settings: %v", err)
	}
	if strings.Contains(string(engJSON), "super-secret-relay-key") {
		t.Fatalf("relay access_key leaked in engine settings JSON: %s", engJSON)
	}
	if !Static(c).State().Config.Sync.Relay.AccessKeySet {
		t.Fatal("expected AccessKeySet=true in Manager.State()")
	}

	// Manager.Replace must preserve existing access_key when omitted by callers
	// round-tripping redacted GET /v1/config snapshots, and clear it when explicitly "".
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(`
[sync.relay]
enabled = true
url = "https://relay.example.com"
access_key = "keep-me-secret"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(p, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	st := mgr.State()
	if !st.Config.Sync.Relay.AccessKeySet || st.Config.Sync.Relay.AccessKey != "" {
		t.Fatalf("expected redacted state with AccessKeySet=true, got %+v", st.Config.Sync.Relay)
	}
	// Save an unrelated edit without access_key in TOML: existing key must be preserved.
	st, err = mgr.Replace(st.Revision, []byte(`
device_name = "updated"
[limits]
max_file_bytes = "1GiB"
[sync.relay]
enabled = true
url = "https://relay.example.com"
max_bytes = "1GiB"
`))
	if err != nil {
		t.Fatalf("Replace preserving key: %v", err)
	}
	if !st.Config.Sync.Relay.AccessKeySet || mgr.Current().Sync.Relay.AccessKey != "keep-me-secret" {
		t.Fatalf("expected existing access_key preserved, got key=%q set=%v", mgr.Current().Sync.Relay.AccessKey, st.Config.Sync.Relay.AccessKeySet)
	}
	if len(st.DeprecationWarnings) != 2 || st.Config.Sync.Relay.MaxBytes != 100<<20 {
		t.Fatalf("expected relay cap and both warnings, got %d, %v", st.Config.Sync.Relay.MaxBytes, st.DeprecationWarnings)
	}
	if raw, err := os.ReadFile(p); err != nil || strings.Contains(string(raw), "[limits]") || !strings.Contains(string(raw), "cross_network_file_max_bytes") {
		t.Fatalf("expected canonical configuration, read error %v", err)
	}
	// Explicit empty access_key clears it.
	st, err = mgr.Replace(st.Revision, []byte(`
device_name = "updated"
[sync.relay]
enabled = true
url = "https://relay.example.com"
access_key = ""
`))
	if err != nil {
		t.Fatalf("Replace clearing key: %v", err)
	}
	if st.Config.Sync.Relay.AccessKeySet || mgr.Current().Sync.Relay.AccessKey != "" {
		t.Fatalf("expected access_key cleared, got key=%q set=%v", mgr.Current().Sync.Relay.AccessKey, st.Config.Sync.Relay.AccessKeySet)
	}
}

func TestParseRejects(t *testing.T) {
	for name, in := range map[string]string{
		"unknown key":         `devce_name = "x"`,
		"unknown table":       "[nope]\na = 1",
		"syntax":              `device_name = `,
		"bad url":             `rendezvous_url = "ftp://x"`,
		"relative":            `inbox = "rel/dir"`,
		"over hard cap":       "[sync]\ncross_network_file_max_bytes = \"101MiB\"",
		"below storage floor": "[storage]\nmax_bytes = \"500MiB\"",
		"bad size":            "[limits]\nmax_file_bytes = \"lots\"",
		"wrong type":          "[sync]\nenabled = \"yes\"",
		"old sync key":        "[sync]\ntext = false",
		"other plugin":        "[plugins.instances.\"example.webdav\".sync]\ntext = false",
		"bad threshold":       "[plugins.instances.\"builtin.tailcat\".sync]\nauto_file_max_bytes = -1",
		"text sync":           "[plugins.instances.\"builtin.text\".sync]\ntext = false",
		"negative history":    "[history]\nmax_items = -1",
		"history size":        "[history]\nmax_bytes = \"9GiB\"",
		"negative ttl":        "[history]\nretention_days = -1",
		"bad on_error":        "[plugins]\non_error = \"ignore\"",
		"bad inst err":        "[plugins]\nlua = [\"a.b\"]\n[plugins.instances.\"a.b\"]\non_error = \"x\"",
		"config for unlisted": "[plugins.instances.\"a.b\".config]\nk = 1",
		"config on builtin":   "[plugins.instances.\"builtin.text\".config]\nk = 1",
		"lua enabled key":     "[plugins]\nlua = [\"a.b\"]\n[plugins.instances.\"a.b\"]\nenabled = false",
		"backend on_error":    "[plugins.instances.\"builtin.tailcat\"]\non_error = \"block_sync\"",
		"preview sync":        "[plugins.instances.\"builtin.preview\".sync]\ntext = false",
		"preview on_error":    "[plugins.instances.\"builtin.preview\"]\non_error = \"block_sync\"",
		"preview on text":     "[plugins.instances.\"builtin.text\".preview]\nlink_preview = false",
		"preview bad timeout": "[plugins.instances.\"builtin.preview\".preview]\nrequest_timeout_sec = 99",
		"preview bad domain":  "[plugins.instances.\"builtin.preview\".preview]\nexcluded_domains = [\"bad host\"]",
		"relay bad url":       "[sync.relay]\nenabled = true\nurl = \"ftp://relay.example\"",
		"bad quick panel pos": "[desktop]\nquick_panel_position = \"top\"",
		"bad stack mode":      "[desktop.stack]\ndisplay_mode = \"floating\"",
		"bad mirror http":     "[plugins]\nmirror_url = \"http://plugins.example.com\"",
		"bad mirror creds":    "[plugins]\nmirror_url = \"https://user:pass@plugins.example.com\"",
		"bad mirror query":    "[plugins]\nmirror_url = \"https://plugins.example.com?a=1\"",
		"bad mirror fragment": "[plugins]\nmirror_url = \"https://plugins.example.com#frag\"",
		"bad mirror space":    "[plugins]\nmirror_url = \" https://plugins.uniclipboard.app\"",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestOpenCreatesTemplate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	m, err := Open(p, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Current(), Default()) {
		t.Errorf("template should be a no-op, got %+v", m.Current())
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "device_name") {
		t.Error("template not written")
	}
	// An existing file is never overwritten.
	if err := os.WriteFile(p, []byte(`device_name = "keep"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err = Open(p, t.Logf); err != nil || m.Current().DeviceName != "keep" {
		t.Errorf("existing file: %+v, %v", m.Current(), err)
	}
	// An invalid file at startup is an error: there is nothing to fall back to.
	if err := os.WriteFile(p, []byte(`oops`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(p, t.Logf); err == nil {
		t.Error("expected an error for an invalid file at startup")
	}
}

func TestWatchAppliesSavesAndKeepsLastGood(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	m, err := Open(p, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var notified atomic.Value
	m.OnChange = func(_, cur Config, _ error) {
		calls.Add(1)
		notified.Store(cur.DeviceName)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = m.Watch(ctx) }()
	time.Sleep(100 * time.Millisecond)

	// Save the way many editors do: write a temp file, rename it over.
	save := func(content string) {
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, p); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if ok() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	save(`device_name = "one"`)
	waitFor("first edit", func() bool { return m.Current().DeviceName == "one" })

	save(`device_name = "two" oops`)
	waitFor("error recorded", func() bool { return m.State().Error != "" })
	if m.Current().DeviceName != "one" {
		t.Errorf("bad edit replaced the last good config: %+v", m.Current())
	}

	save(`device_name = "three"`)
	// Current is published before OnChange. Finish counting the previous edit
	// before taking the baseline for the burst.
	waitFor("fix applied", func() bool {
		return notified.Load() == "three" && m.Current().DeviceName == "three" && m.State().Error == ""
	})

	// Bursts of events are coalesced.
	before := calls.Load()
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(p, []byte(`device_name = "burst"`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	waitFor("burst", func() bool { return notified.Load() == "burst" && m.Current().DeviceName == "burst" })
	time.Sleep(300 * time.Millisecond)
	if n := calls.Load() - before; n > 2 {
		t.Errorf("burst of writes caused %d reloads", n)
	}

	// Inbox changes wait for a restart.
	save("[storage]\ninbox = \"" + t.TempDir() + "\"")
	waitFor("inbox edit", func() bool { return reflect.DeepEqual(m.State().RestartRequired, []string{"storage.inbox"}) })
	// Cleanup rules apply live.
	save("[storage]\ninbox = \"\"\nmax_bytes = \"2GiB\"\n[history]\nmax_items = 5\nretention_days = 7")
	waitFor("history edit", func() bool {
		rr := m.State().RestartRequired
		return len(rr) == 0 && m.Current().History.MaxItems == 5
	})
	if s := m.Current().Settings(); s.Storage.MaxBytes != 2<<30 || s.History.MaxItems != 5 || s.History.RetentionDays != 7 {
		t.Errorf("storage and history options = %+v, %+v", s.Storage, s.History)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"5": 5, "1KB": 1 << 10, "2 MiB": 2 << 20, "1gb": 1 << 30} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "MB", "-1", "1.5GB", "9999999999999GB"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q): expected an error", in)
		}
	}
}

func TestBuiltinPreviewDefaultsDisableAndRestart(t *testing.T) {
	if !Default().PluginEnabled("builtin.preview") {
		t.Fatal("builtin.preview must default to enabled")
	}
	off, err := Parse([]byte("[plugins.instances.\"builtin.preview\"]\nenabled = false"))
	if err != nil {
		t.Fatal(err)
	}
	if off.PluginEnabled("builtin.preview") {
		t.Fatal("builtin.preview disabled flag not honoured")
	}
	// Equivalent explicit defaults should not trigger restart_required.
	sameDefaults, err := Parse([]byte(`
[plugins.instances."builtin.preview"]
enabled = true
[plugins.instances."builtin.preview".preview]
link_preview = true
fetch_favicon = true
fetch_thumbnail = true
request_timeout_sec = 8
`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sameDefaults.processorSettingsKey(), Default().processorSettingsKey()) {
		t.Fatal("explicit default preview settings should match implicit defaults")
	}
	changed, err := Parse([]byte(`
[plugins.instances."builtin.preview".preview]
fetch_thumbnail = false
excluded_domains = ["Corp.Example"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(changed.processorSettingsKey(), Default().processorSettingsKey()) {
		t.Fatal("changed preview settings must require restart")
	}
	// Verify Manager.State reports plugins / plugins.settings restart requirements.
	m := Static(Default())
	m.cur = off
	if st := m.State(); len(st.RestartRequired) == 0 || st.RestartRequired[0] != "plugins" {
		t.Fatalf("expected plugins restart requirement, got %v", st.RestartRequired)
	}
	m.cur = changed
	if st := m.State(); len(st.RestartRequired) == 0 || st.RestartRequired[0] != "plugins.settings" {
		t.Fatalf("expected plugins.settings restart requirement, got %v", st.RestartRequired)
	}
}

func TestProcessorSettingsPrecedenceAndRestart(t *testing.T) {
	c, err := Parse([]byte(`
[plugins]
lua = ["a.b", "c.d"]
on_error = "block_sync"
[plugins.instances."c.d"]
on_error = "continue"
[plugins.instances."c.d".config]
tag = "x"
`))
	if err != nil {
		t.Fatal(err)
	}
	if oe, cfg := c.ProcessorSettings("a.b"); oe != "block_sync" || cfg != nil {
		t.Fatalf("global default: %q %v", oe, cfg)
	}
	if oe, cfg := c.ProcessorSettings("c.d"); oe != "continue" || cfg["tag"] != "x" {
		t.Fatalf("instance wins: %q %v", oe, cfg)
	}
	if oe, _ := Default().ProcessorSettings("builtin.classify"); oe != "continue" {
		t.Fatalf("default is %q", oe)
	}
	if reflect.DeepEqual(c.processorSettingsKey(), Default().processorSettingsKey()) {
		t.Fatal("a changed policy must be seen as needing a restart")
	}
}

func TestDesktopNotificationsConfigDefaultsAndOverrides(t *testing.T) {
	def := Default()
	if !def.Desktop.Notifications.EnabledOrDefault() || !def.Desktop.Notifications.DevicePairingEnabled() {
		t.Fatalf("expected desktop notifications enabled by default: %+v", def.Desktop.Notifications)
	}

	c, err := Parse([]byte(`
[desktop.notifications]
enabled = false
device_pairing = true
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Desktop.Notifications.EnabledOrDefault() {
		t.Fatal("expected master notification switch disabled")
	}
	if c.Desktop.Notifications.DevicePairingEnabled() {
		t.Fatal("master switch disabled must disable device pairing notifications")
	}

	c2, err := Parse([]byte(`
[desktop.notifications]
enabled = true
device_pairing = false
`))
	if err != nil {
		t.Fatal(err)
	}
	if !c2.Desktop.Notifications.EnabledOrDefault() {
		t.Fatal("expected master notification switch enabled")
	}
	if c2.Desktop.Notifications.DevicePairingEnabled() {
		t.Fatal("expected device pairing notifications disabled")
	}
}

func TestPluginMirrorURLAppliesWithoutRestart(t *testing.T) {
	for _, mirror := range []string{
		"",
		"https://plugins.uniclipboard.app",
		"https://mirror.example.com/unic-plugins",
		"http://127.0.0.1:8080",
	} {
		c, err := Parse([]byte("[plugins]\nmirror_url = \"" + mirror + "\"\n"))
		if err != nil {
			t.Fatalf("parse mirror_url=%q: %v", mirror, err)
		}
		if c.Plugins.MirrorURL != mirror {
			t.Fatalf("mirror_url = %q, want %q", c.Plugins.MirrorURL, mirror)
		}
		m := Static(Default())
		m.cur = c
		if rr := m.State().RestartRequired; len(rr) != 0 {
			t.Fatalf("mirror_url=%q must not require restart, got %v", mirror, rr)
		}
	}
}

func TestDesktopCueConfigDefaultsOverridesAndValidation(t *testing.T) {
	def := Default()
	if !def.Desktop.Cue.EnabledOrDefault() {
		t.Fatal("expected desktop.cue enabled by default")
	}
	if def.Desktop.Cue.DurationMS != DefaultCueDurationMS || def.Desktop.Cue.DurationOrDefault() != DefaultCueDurationMS {
		t.Fatalf("default duration_ms = %d, want %d", def.Desktop.Cue.DurationMS, DefaultCueDurationMS)
	}
	if def.Desktop.Cue.Shortcut != DefaultCueShortcut {
		t.Fatalf("default shortcut = %q, want %q", def.Desktop.Cue.Shortcut, DefaultCueShortcut)
	}

	// Partial override preserves other defaults.
	c, err := Parse([]byte(`
[desktop.cue]
duration_ms = 7500
`))
	if err != nil {
		t.Fatalf("parse partial desktop.cue: %v", err)
	}
	if !c.Desktop.Cue.EnabledOrDefault() || c.Desktop.Cue.DurationMS != 7500 || c.Desktop.Cue.Shortcut != DefaultCueShortcut {
		t.Fatalf("unexpected partial desktop.cue: %+v", c.Desktop.Cue)
	}

	// Explicit disable and empty shortcut (disables keyboard trigger).
	c2, err := Parse([]byte(`
[desktop.cue]
enabled = false
duration_ms = 2000
shortcut = ""
`))
	if err != nil {
		t.Fatalf("parse disabled desktop.cue: %v", err)
	}
	if c2.Desktop.Cue.EnabledOrDefault() || c2.Desktop.Cue.DurationMS != 2000 || c2.Desktop.Cue.Shortcut != "" {
		t.Fatalf("unexpected disabled desktop.cue: %+v", c2.Desktop.Cue)
	}

	// Valid modifier combo and upper bound.
	c3, err := Parse([]byte(`
[desktop.cue]
enabled = true
duration_ms = 15000
shortcut = "Ctrl+Shift+Space"
`))
	if err != nil {
		t.Fatalf("parse combo desktop.cue: %v", err)
	}
	if !c3.Desktop.Cue.EnabledOrDefault() || c3.Desktop.Cue.DurationMS != 15000 || c3.Desktop.Cue.Shortcut != "Ctrl+Shift+Space" {
		t.Fatalf("unexpected combo desktop.cue: %+v", c3.Desktop.Cue)
	}

	// Changing desktop.cue does not require a service restart.
	m := Static(Default())
	m.cur = c3
	if rr := m.State().RestartRequired; len(rr) != 0 {
		t.Fatalf("desktop.cue changes must not require restart, got %v", rr)
	}

	// Invalid cases must be rejected.
	for name, in := range map[string]string{
		"duration zero":      "[desktop.cue]\nduration_ms = 0",
		"duration too low":   "[desktop.cue]\nduration_ms = 1999",
		"duration too high":  "[desktop.cue]\nduration_ms = 15001",
		"duration negative":  "[desktop.cue]\nduration_ms = -5000",
		"shortcut spaces":    "[desktop.cue]\nshortcut = \"  \"",
		"shortcut trailing+": "[desktop.cue]\nshortcut = \"Ctrl+\"",
		"shortcut leading+":  "[desktop.cue]\nshortcut = \"+Space\"",
		"shortcut bad mod":   "[desktop.cue]\nshortcut = \"Hyper+Space\"",
		"shortcut dup mod":   "[desktop.cue]\nshortcut = \"Ctrl+Control+Space\"",
		"shortcut unknown":   "[desktop.cue]\nshortcut = \"UnknownKey\"",
		"shortcut control":   "[desktop.cue]\nshortcut = \"Space\\n\"",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestTransportPolicyConfig(t *testing.T) {
	def := Default()
	wantDef := TransportPolicy{Enabled: false, P2P: true, Cloud: true, LanDirect: true}
	if def.Sync.TransportPolicy != wantDef {
		t.Fatalf("default TransportPolicy = %+v, want %+v", def.Sync.TransportPolicy, wantDef)
	}
	if got := def.Settings().Sync.TransportPolicy; got != (engineapi.TransportPolicy{P2P: true, Cloud: true, LanDirect: true}) {
		t.Fatalf("default Settings().Sync.TransportPolicy = %+v", got)
	}

	c, err := Parse([]byte(`
[sync.transport_policy]
enabled = true
p2p = false
cloud = true
lan_direct = true
`))
	if err != nil {
		t.Fatalf("parse valid transport_policy: %v", err)
	}
	wantEngine := engineapi.TransportPolicy{Enabled: true, P2P: false, Cloud: true, LanDirect: true}
	if got := c.Settings().Sync.TransportPolicy; got != wantEngine {
		t.Fatalf("Settings().Sync.TransportPolicy = %+v, want %+v", got, wantEngine)
	}

	if _, err := Parse([]byte(`
[sync.transport_policy]
enabled = true
p2p = false
cloud = false
lan_direct = false
`)); err == nil {
		t.Fatal("expected error when transport_policy is enabled with all transports false")
	}
}
