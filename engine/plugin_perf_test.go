package engine_test

import (
	"context"
	"os"
	"testing"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

func TestAuditPluginPerfHostRegistrationAndQuery(t *testing.T) {
	ctx := context.Background()
	e, err := engine.New(ctx, engine.Options{Audit: &api.AuditOptions{Enabled: true}, DataDir: testDataDir(t)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = e.Close(ctx) }()

	if !e.RegisterHostProcess("gui", os.Getpid()) {
		t.Fatal("RegisterHostProcess(gui) = false, want true")
	}
	res, err := e.GetAuditPluginPerf(ctx, api.AuditPluginPerfQuery{Window: "15m", Runtime: "core"})
	if err != nil {
		t.Fatalf("GetAuditPluginPerf(core): %v", err)
	}
	if res.Window != "15m" {
		t.Fatalf("Window = %q, want 15m", res.Window)
	}
	var sawDaemon, sawGUI bool
	for _, row := range res.Plugins {
		if row.Runtime != "core" {
			t.Fatalf("unexpected non-core row in runtime=core query: %+v", row)
		}
		switch row.ID {
		case "system.unicd":
			sawDaemon = true
		case "system.gui":
			sawGUI = true
		}
	}
	if !sawDaemon || !sawGUI {
		t.Fatalf("missing expected core series (daemon=%t gui=%t): %+v", sawDaemon, sawGUI, res.Plugins)
	}
}
