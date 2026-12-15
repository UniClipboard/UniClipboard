package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

func TestStopExternalPluginLiveAndRestart(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)

	in := chanInstanceID("example.livestop")
	var enabled bool
	if err := n.e.StartExternalPlugin(bg, in, DefaultSettings().BackendPolicies[api.BackendTailcat], func() error {
		enabled = true
		return nil
	}); err != nil {
		t.Fatalf("StartExternalPlugin(1): %v", err)
	}
	if !enabled {
		t.Fatal("commit callback did not run on start")
	}

	// Stop live without restarting Engine.
	if err := n.e.StopExternalPlugin(bg, "example.livestop", func() error {
		enabled = false
		return nil
	}); err != nil {
		t.Fatalf("StopExternalPlugin: %v", err)
	}
	if enabled {
		t.Fatal("commit callback did not run on stop")
	}
	if n.e.deliv.ChannelBackend("example.livestop") != nil {
		t.Fatal("stopped backend must be removed from syncBackends")
	}

	// Start live again: verifies dirLock was released and re-registration succeeds.
	if err := n.e.StartExternalPlugin(bg, in, DefaultSettings().BackendPolicies[api.BackendTailcat], func() error {
		enabled = true
		return nil
	}); err != nil {
		t.Fatalf("StartExternalPlugin(2) after live stop: %v", err)
	}
	if !enabled || n.e.deliv.ChannelBackend("example.livestop") == nil {
		t.Fatal("backend should be active again after second live start")
	}
}
