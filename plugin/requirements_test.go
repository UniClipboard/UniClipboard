package plugin

import (
	"bytes"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestSingleHostRequirement(t *testing.T) {
	for _, req := range []HostRequirements{{MinDesktopVersion: "2.7.0"}, {MinServiceVersion: "2.7.0"}} {
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(req); err != nil {
			t.Fatal(err)
		}
		var decoded map[string]string
		if _, err := toml.Decode(buf.String(), &decoded); err != nil || len(decoded) != 1 || decoded["min_desktop_version"]+decoded["min_service_version"] != "2.7.0" {
			t.Fatalf("invalid manifest %q: %v", buf.String(), err)
		}
	}
}
