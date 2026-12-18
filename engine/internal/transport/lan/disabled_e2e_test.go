//go:build unic_e2e

package lan

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
)

// Keep the disabled plugin out of the absent-mode test binary.
func TestIndependentLANDisabled(t *testing.T) {
	list, ids, err := plugins.Configure[*tailcat.Plugin]([]api.PluginInstance{{Plugin: tailcat.New(), Builtin: true, Disabled: true}}, nil, nil, nil)
	if err != nil || len(list) != 1 || len(ids) != 0 {
		t.Fatal("unexpected enabled backend")
	}
	reg := &plugins.Registry[*tailcat.Plugin]{}
	manager := plugins.NewManager(plugins.ManagerConfig[*tailcat.Plugin, struct{}]{
		Registry: reg, Host: plugins.BackendHost[*tailcat.Plugin, struct{}]{SetBackendsLocked: func(active []*tailcat.Plugin) {
			if len(active) != 0 {
				t.Fatal("disabled backend activated")
			}
		}},
	})
	if err := manager.Load(t.Context(), list); err != nil || len(reg.Ordered) != 0 {
		t.Fatal("unexpected plugin startup")
	}
	t.Log("configured=1 enabled=0 active=0")
	runIndependentLAN(t)
}
