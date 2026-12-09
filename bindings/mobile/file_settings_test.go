package mobile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCrossNetworkFileLimit(t *testing.T) {
	for _, test := range []struct {
		name string
		json string
		want int64
	}{
		{"omitted", `{"limits":{"max_total_bytes":4294967296}}`, 100 << 20},
		{"legacy unlimited", `{"limits":{"max_file_bytes":0,"max_total_bytes":4294967296}}`, 100 << 20},
		{"legacy limit", `{"limits":{"max_file_bytes":10485760,"max_total_bytes":4294967296}}`, 10 << 20},
		{"explicit zero", `{"sync":{"cross_network_file_max_bytes":0},"limits":{"max_file_bytes":10485760}}`, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), mobileSettingsFilename)
			if err := os.WriteFile(path, []byte(test.json), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, err := loadSettingsOrDefault(path, engineConfigDTO{})
			if err != nil || settings.Sync.CrossNetworkFileMaxBytes != test.want {
				t.Fatalf("load file limit = %d, err = %v, want %d", settings.Sync.CrossNetworkFileMaxBytes, err, test.want)
			}
		})
	}
}
