package desktopdemo

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/plugin"
)

func TestLoadDesktopSeedOverlaysEntriesAndTags(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "seed.json")
	payload := `{
		"deviceName": "Studio Mac",
		"selected": "e-code",
		"entries": [
			{
				"id": "e-code",
				"title": "API Handler",
				"text": "func health() {}",
				"source": "linux",
				"date": "今天 09:30",
				"size": "Go · 1 行",
				"sourceAppName": "VS Code",
				"sourceAppId": "com.microsoft.VSCode",
				"sourceAppIcon": "vscode",
				"kind": "code",
				"tags": ["开发"],
				"pinned": true
			},
			{
				"id": "e-img",
				"title": "mockup.png",
				"text": "mockup.png",
				"source": "phone",
				"date": "3 天前 18:10",
				"size": "1440 × 900 · PNG",
				"kind": "image",
				"tags": ["设计"]
			}
		],
		"tags": [
			{"id": "开发", "name": "开发", "color": "green", "sidebar": true},
			{"id": "设计", "name": "设计", "color": "purple", "sidebar": true}
		]
	}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	got, err := LoadDesktopSeed(path, "history", "dark")
	if err != nil {
		t.Fatalf("LoadDesktopSeed: %v", err)
	}
	if got.DeviceName != "Studio Mac" || got.Selected != "e-code" {
		t.Fatalf("unexpected header: device=%q selected=%q", got.DeviceName, got.Selected)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got.Entries))
	}
	if got.Entries[0].Kind != desktopkit.KindCode || got.Entries[0].SourceAppIcon == nil {
		t.Fatalf("expected code entry with resolved vscode icon")
	}
	if !slices.Contains(got.Entries[0].Tags, plugin.TagText) {
		t.Fatalf("expected code entry to include %q tag, got %v", plugin.TagText, got.Entries[0].Tags)
	}
	if got.Entries[1].Kind != desktopkit.KindImage || !slices.Contains(got.Entries[1].Tags, plugin.TagImage) {
		t.Fatalf("expected image entry to include %q tag, got %v", plugin.TagImage, got.Entries[1].Tags)
	}
}
