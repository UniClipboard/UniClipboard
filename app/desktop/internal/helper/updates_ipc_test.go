package helper

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestTrayRuntimeUpdateCommands(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	mgr, err := config.Open(cfgPath, nil)
	if err != nil {
		t.Fatal(err)
	}

	checked := 0
	current := desktopmodel.UpdateStatus{
		Supported:          true,
		Owner:              "direct",
		AutoCheckUpdate:    true,
		AutoDownloadUpdate: false,
	}
	r := &trayRuntime{
		ctx:         ctx,
		cancel:      cancel,
		dir:         t.TempDir(),
		socket:      filepath.Join(t.TempDir(), "unic.sock"),
		settings:    mgr,
		nativeReady: make(chan struct{}),
		state:       host.RoleStatus{Updates: current},
		checkUpdates: func(context.Context) (desktopmodel.UpdateStatus, error) {
			checked++
			return current, nil
		},
		updatePrefs: func(req desktopmodel.UpdatePrefsRequest) desktopmodel.UpdateStatus {
			if req.AutoCheckUpdate != nil {
				current.AutoCheckUpdate = *req.AutoCheckUpdate
			}
			if req.AutoDownloadUpdate != nil {
				current.AutoDownloadUpdate = *req.AutoDownloadUpdate
			}
			return current
		},
	}
	close(r.nativeReady)

	if _, err := r.handler(ctx, "check-updates", nil); err != nil {
		t.Fatalf("check-updates failed: %v", err)
	}
	if checked != 1 {
		t.Fatalf("checked = %d, want 1", checked)
	}

	off := false
	on := true
	raw, err := json.Marshal(desktopmodel.UpdatePrefsRequest{AutoCheckUpdate: &off, AutoDownloadUpdate: &on})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.handler(ctx, "set-update-prefs", raw)
	if err != nil {
		t.Fatalf("set-update-prefs failed: %v", err)
	}
	got, ok := reply.(desktopmodel.UpdateStatus)
	if !ok {
		t.Fatalf("unexpected reply type %T", reply)
	}
	if got.AutoCheckUpdate || !got.AutoDownloadUpdate {
		t.Fatalf("unexpected reply status: %+v", got)
	}
	st := r.status()
	if st.Updates.AutoCheckUpdate || !st.Updates.AutoDownloadUpdate || !st.Updates.Supported || st.Updates.Owner != "direct" {
		t.Fatalf("tray status did not reflect updated prefs: %+v", st.Updates)
	}
}
