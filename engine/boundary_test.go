package engine

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// The public engine is what Android, iOS and other hosts will embed. It must
// not depend on anything that only makes sense on a desktop: the GUI toolkit,
// file watching, the configuration file, or the desktop host itself.
func TestPublicEngineHasNoDesktopDependencies(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go tool not available")
	}
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, banned := range []string{"/app/", "egoist/mygo", "fsnotify", "BurntSushi/toml", "internal/session", "internal/tcnet"} {
			if strings.Contains(dep, banned) {
				t.Errorf("the public engine depends on %s", dep)
			}
		}
	}
}

// Transport adapters take specific host operations. Holding the Engine would
// allow the adapter to bypass the owner of any state it needs.
func TestTransportAdaptersHaveNoEngineField(t *testing.T) {
	engine := reflect.TypeFor[Engine]()
	enginePtr := reflect.TypeFor[*Engine]()
	adapters := []reflect.Type{
		reflect.TypeFor[dispatchHost](),
		reflect.TypeFor[pluginBackend](),
		reflect.TypeFor[peerProcBackend](),
		reflect.TypeFor[lanCoordinator](),
		reflect.TypeFor[relayCoordinator](),
	}
	for _, adapter := range adapters {
		for field := range adapter.Fields() {
			if field.Type == engine || field.Type == enginePtr {
				t.Errorf("%s.%s holds the Engine", adapter.Name(), field.Name)
			}
		}
	}
}
