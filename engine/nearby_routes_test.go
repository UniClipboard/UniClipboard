package engine_test

import (
	"os"
	"testing"

	"github.com/uniclipboard/unic/engine"
)

// A ticket stays in process. No file marker contains pairing material.
func TestNearbyAlternateEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires multicast")
	}
	dir := t.TempDir()
	routes := &nearbyRoutes{plugin: engine.NearbyTCPForTest(), ticket: make(chan string, 1)}
	for _, role := range []string{"mac", "ios"} {
		t.Run(role, func(t *testing.T) { t.Parallel(); runNearbySide(t, dir, role, "mac", routes, nil) })
	}
}
