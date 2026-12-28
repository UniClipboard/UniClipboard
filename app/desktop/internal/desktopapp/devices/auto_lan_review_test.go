package devices

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestRestoreLANAction(t *testing.T) {
	source := engineapi.DeviceBinding{InstanceID: string(engineapi.BackendTailcat), State: engineapi.BindingAuthorized, SyncEnabled: true}
	v := desktopmodel.Peer{Revision: 7, Bindings: []engineapi.DeviceBinding{source}}
	a := lanRestoreAction(v)
	if a.LANAction != "" {
		t.Fatal("unexpected restore action")
	}
	v.Bindings = append(v.Bindings, engineapi.DeviceBinding{InstanceID: engineapi.LANInstance, State: engineapi.BindingAuthorized, SyncEnabled: true})
	if lanRestoreAction(v).LANAction != "" {
		t.Fatal("already authorized")
	}
	v.LANRearmID = "old"
	a = lanRestoreAction(v)
	if a.LANAction != "rearm" || a.LANRequestID != "old" || !a.Valid() {
		t.Fatal("missing rearm action")
	}
	v.Bindings[0].SyncEnabled = false
	if lanRestoreAction(v).LANAction != "" {
		t.Fatal("paused source")
	}
}
