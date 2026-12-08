package desktopdemo

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	api "github.com/uniclipboard/unic/internal/localapi"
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
	got, err := loadSeed(path, "dark")
	if err != nil {
		t.Fatalf("LoadDesktopSeed: %v", err)
	}
	if got.Status.Name != "Studio Mac" || got.Selected != "e-code" {
		t.Fatalf("unexpected header: device=%q selected=%q", got.Status.Name, got.Selected)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got.Entries))
	}
	client := api.NewClientWithHandler(demoapi.New(got, ""))
	code, err := client.GetHistory(t.Context(), "e-code")
	if err != nil || code.Kind != "text" || code.SourceApplication == nil || len(code.SourceApplication.IconPNG) == 0 {
		t.Fatalf("code entry did not retain its application icon: %v", err)
	}
	if !slices.Contains(code.Tags, plugin.TagText) {
		t.Fatalf("code entry did not include %q: %v", plugin.TagText, code.Tags)
	}
	image, err := client.GetHistory(t.Context(), "e-img")
	if err != nil || image.Kind != "image" || !slices.Contains(image.Tags, plugin.TagImage) {
		t.Fatalf("image entry did not retain its content kind and tag: %v", err)
	}
}
