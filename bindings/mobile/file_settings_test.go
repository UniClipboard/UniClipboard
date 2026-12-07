package mobile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPerFileLimit(t *testing.T) {
	for _, test := range []struct {
		name string
		json string
		want int64
	}{
		{"omitted", `{"limits":{"max_total_bytes":4294967296}}`, 1 << 30},
		{"unlimited", `{"limits":{"max_file_bytes":0,"max_total_bytes":4294967296}}`, 0},
		{"saved", `{"limits":{"max_file_bytes":104857600,"max_total_bytes":4294967296}}`, 100 << 20},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), mobileSettingsFilename)
			if err := os.WriteFile(path, []byte(test.json), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, err := loadSettingsOrDefault(path, engineConfigDTO{})
			if err != nil || settings.Limits.MaxFileBytes != test.want {
				t.Fatalf("load limits = %+v, err = %v, want file limit %d", settings.Limits, err, test.want)
			}
		})
	}
}
