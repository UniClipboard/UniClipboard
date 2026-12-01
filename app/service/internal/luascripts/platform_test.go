package luascripts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsPlatformCompatible(t *testing.T) {
	cases := []struct {
		name         string
		hostGOOS     string
		hostGOARCH   string
		nativeGOARCH string
		pinGOOS      string
		pinGOARCH    string
		want         bool
	}{
		{"exact match", "windows", "arm64", "arm64", "windows", "arm64", true},
		{"different os", "windows", "arm64", "arm64", "linux", "arm64", false},
		{"windows arm64 host running amd64 daemon with arm64 plugin", "windows", "amd64", "arm64", "windows", "arm64", true},
		{"windows arm64 host running arm64 daemon with amd64 plugin", "windows", "arm64", "arm64", "windows", "amd64", true},
		{"windows amd64 host rejects arm64 plugin", "windows", "amd64", "amd64", "windows", "arm64", false},
		{"windows arm64 host rejects 386 plugin", "windows", "amd64", "arm64", "windows", "386", false},
		{"linux amd64 rejects arm64 plugin", "linux", "amd64", "amd64", "linux", "arm64", false},
		{"darwin arm64 rejects amd64 plugin", "darwin", "arm64", "arm64", "darwin", "amd64", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPlatformCompatible(tc.hostGOOS, tc.hostGOARCH, tc.nativeGOARCH, tc.pinGOOS, tc.pinGOARCH); got != tc.want {
				t.Fatalf("isPlatformCompatible(%q, %q, %q, %q, %q) = %v, want %v",
					tc.hostGOOS, tc.hostGOARCH, tc.nativeGOARCH, tc.pinGOOS, tc.pinGOARCH, got, tc.want)
			}
		})
	}
}

func TestSpecsAttributesPluginErrorsAccurately(t *testing.T) {
	root := t.TempDir()
	instDir := installedDir(root)
	writeGoPlugin := func(id, commit, goos, goarch string) installedPlugin {
		dir := filepath.Join(instDir, id, commit)
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		spec := "manifest_version = 1\nid = \"" + id + "\"\nversion = \"0.1.0\"\napi_version = 1\nkind = \"go\"\nmodule = \"example.com/" + id + "\"\npackage = \"./cmd\"\ncapabilities = [\"action\"]\n[[actions]]\nid = \"run\"\ntitle = \"Run\"\naccepts = [\"text\"]\n"
		if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(spec), 0o600); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, "bin", "plugin")
		if err := os.WriteFile(bin, []byte("stub"), 0o700); err != nil {
			t.Fatal(err)
		}
		return installedPlugin{
			Repository: "https://github.com/example/" + id,
			Commit:     commit,
			Version:    "0.1.0",
			API:        1,
			Source:     "prebuilt",
			Manifest:   digest([]byte(spec)),
			Digest:     digest([]byte("stub")),
			GOOS:       goos,
			GOARCH:     goarch,
		}
	}

	lock := map[string]installedPlugin{
		"unic.alpha": writeGoPlugin("unic.alpha", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "plan9", "arm64"),
		"unic.beta":  writeGoPlugin("unic.beta", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "plan9", "amd64"),
	}
	raw, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instDir, "installed.lock"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Must attribute unic.alpha's own error deterministically across repeated calls.
	for i := 0; i < 20; i++ {
		_, _, err := Specs(root, []string{"unic.alpha"}, func(string) (string, map[string]any) { return "", nil })
		if err == nil {
			t.Fatal("expected error for platform-mismatched plugin")
		}
		if !strings.Contains(err.Error(), `plugin "unic.alpha" is not usable: plugin unic.alpha was installed for another platform`) {
			t.Fatalf("unexpected error attribution: %v", err)
		}
		coded, ok := err.(startupCoder)
		if !ok || coded.StartupErrorCode() != "plugin_platform_mismatch" {
			t.Fatalf("expected startup code plugin_platform_mismatch, got %#v", err)
		}
	}

	// Missing plugin must not borrow an unrelated installed plugin's error.
	_, _, err = Specs(root, []string{"unic.missing"}, func(string) (string, map[string]any) { return "", nil })
	if err == nil {
		t.Fatal("expected error for missing plugin")
	}
	if !strings.Contains(err.Error(), `plugin "unic.missing" is not installed`) {
		t.Fatalf("expected not installed error, got: %v", err)
	}
	coded, ok := err.(startupCoder)
	if !ok || coded.StartupErrorCode() != "plugin_unavailable" {
		t.Fatalf("expected startup code plugin_unavailable, got %#v", err)
	}
}
