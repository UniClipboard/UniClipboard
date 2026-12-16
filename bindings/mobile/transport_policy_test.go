package mobile

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestMobileTransportPolicyPersistenceAndExtensionSharing(t *testing.T) {
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgJSON, _ := json.Marshal(map[string]any{
		"data_dir":    dataDir,
		"device_name": "PolicyPhone",
	})
	eng, err := NewEngine(string(cfgJSON))
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	rawState, err := eng.GetState()
	if err != nil {
		t.Fatal(err)
	}
	var st engine.State
	if err := json.Unmarshal([]byte(rawState), &st); err != nil {
		t.Fatal(err)
	}
	wantDefault := engineapi.TransportPolicy{Enabled: false, P2P: true, Cloud: true, LanDirect: true}
	if st.Settings.Value.Sync.TransportPolicy != wantDefault {
		t.Fatalf("default TransportPolicy = %+v, want %+v", st.Settings.Value.Sync.TransportPolicy, wantDefault)
	}

	// Invalid policy (enabled with no transports selected) must be rejected.
	badVal := st.Settings.Value
	badVal.Sync.TransportPolicy = engineapi.TransportPolicy{Enabled: true}
	badReq, _ := json.Marshal(map[string]any{
		"expected_revision": st.Settings.Revision,
		"value":             badVal,
	})
	if _, err := eng.UpdateSettings(string(badReq)); err == nil || !strings.Contains(err.Error(), "invalid_argument") {
		t.Fatalf("expected invalid_argument for empty transport policy, got %v", err)
	}

	// Persist a mixed combination (Cloud + LAN Direct).
	wantPolicy := engineapi.TransportPolicy{Enabled: true, P2P: false, Cloud: true, LanDirect: true}
	val := st.Settings.Value
	val.Sync.TransportPolicy = wantPolicy
	updReq, _ := json.Marshal(map[string]any{
		"expected_revision": st.Settings.Revision,
		"value":             val,
	})
	updRaw, err := eng.UpdateSettings(string(updReq))
	if err != nil {
		t.Fatalf("UpdateSettings(set transport policy): %v", err)
	}
	var updSt engine.SettingsState
	if err := json.Unmarshal([]byte(updRaw), &updSt); err != nil {
		t.Fatal(err)
	}
	if updSt.Value.Sync.TransportPolicy != wantPolicy {
		t.Fatalf("updated TransportPolicy = %+v, want %+v", updSt.Value.Sync.TransportPolicy, wantPolicy)
	}

	// Partial bridge payload omitting transport_policy must preserve the stored policy.
	partialReq, _ := json.Marshal(map[string]any{
		"expected_revision": updSt.Revision,
		"value": map[string]any{
			"device_name": "PolicyPhoneRenamed",
			"storage":     updSt.Value.Storage,
			"history":     updSt.Value.History,
			"limits":      updSt.Value.Limits,
			"sync": map[string]any{
				"enabled":       true,
				"automatic":     true,
				"files":         true,
				"introductions": true,
			},
		},
	})
	partialRaw, err := eng.UpdateSettings(string(partialReq))
	if err != nil {
		t.Fatalf("UpdateSettings(partial): %v", err)
	}
	var partialSt engine.SettingsState
	if err := json.Unmarshal([]byte(partialRaw), &partialSt); err != nil {
		t.Fatal(err)
	}
	if partialSt.Value.Sync.TransportPolicy != wantPolicy {
		t.Fatalf("partial update dropped TransportPolicy: got %+v, want %+v", partialSt.Value.Sync.TransportPolicy, wantPolicy)
	}

	if err := eng.Close(nil); err != nil {
		t.Fatalf("Close main engine: %v", err)
	}

	// Re-open simulating app restart.
	restarted, err := NewEngine(string(cfgJSON))
	if err != nil {
		t.Fatalf("NewEngine(restart): %v", err)
	}
	rawRestarted, err := restarted.GetState()
	if err != nil {
		t.Fatal(err)
	}
	var stRestarted engine.State
	if err := json.Unmarshal([]byte(rawRestarted), &stRestarted); err != nil {
		t.Fatal(err)
	}
	if stRestarted.Settings.Value.Sync.TransportPolicy != wantPolicy {
		t.Fatalf("restarted TransportPolicy = %+v, want %+v", stRestarted.Settings.Value.Sync.TransportPolicy, wantPolicy)
	}
	if err := restarted.Close(nil); err != nil {
		t.Fatalf("Close restarted engine: %v", err)
	}

	// Re-open simulating iOS Keyboard Extension sharing the same App Group data_dir.
	extCfgJSON, _ := json.Marshal(map[string]any{
		"data_dir":       dataDir,
		"device_name":    "PolicyPhone",
		"extension_mode": true,
	})
	extEng, err := NewEngine(string(extCfgJSON))
	if err != nil {
		t.Fatalf("NewEngine(extension_mode): %v", err)
	}
	defer func() { _ = extEng.Close(nil) }()
	rawExt, err := extEng.GetState()
	if err != nil {
		t.Fatal(err)
	}
	var stExt engine.State
	if err := json.Unmarshal([]byte(rawExt), &stExt); err != nil {
		t.Fatal(err)
	}
	if stExt.Settings.Value.Sync.TransportPolicy != wantPolicy {
		t.Fatalf("extension_mode TransportPolicy = %+v, want %+v", stExt.Settings.Value.Sync.TransportPolicy, wantPolicy)
	}
}
