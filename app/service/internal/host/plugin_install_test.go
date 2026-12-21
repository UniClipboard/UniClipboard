package host

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestBindingFailureRestoresPluginOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := []byte("# preserve this comment\n[plugins]\norder=[\"example.first\",\"example.last\"]\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := config.Open(path, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{cfg: m}
	failure := errors.New("backend binding failed")
	for _, id := range []string{"example.first", "example.new"} {
		err = n.withInstallEnablement(id, func(enable func() error) error {
			if err := enable(); err != nil {
				return err
			}
			if !slices.Contains(m.Current().ExternalPlugins(), id) {
				t.Fatal("plugin not enabled")
			}
			return failure
		})
		if !errors.Is(err, failure) {
			t.Fatalf("binding: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatal("binding failure changed configured order or file bytes")
		}
	}
}
