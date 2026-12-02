package logarchive

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportIncludesHangSnapshotsAndSkipsSymlinks(t *testing.T) {
	profile := t.TempDir()
	logsDir := filepath.Join(profile, "logs")
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "segment-100.jsonl"), []byte(`{"msg":"engine.started"}`+"\n"), 0600); err != nil {
		t.Fatalf("write segment: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "hang-200.txt"), []byte("service_probe=ok\nstatus_probe=timeout\n"), 0600); err != nil {
		t.Fatalf("write hang snapshot: %v", err)
	}
	// Symlink masquerading as hang snapshot must be skipped.
	outside := filepath.Join(profile, "secret.txt")
	if err := os.WriteFile(outside, []byte("secret-canary"), 0600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	_ = os.Symlink(outside, filepath.Join(logsDir, "hang-300.txt"))

	outZip := filepath.Join(t.TempDir(), "diag.zip")
	if _, err := Export(context.Background(), profile, outZip, "unic-desktop", nil); err != nil {
		t.Fatalf("Export: %v", err)
	}

	r, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer func() { _ = r.Close() }()

	names := map[string]bool{}
	var manifest logArchiveManifest
	for _, f := range r.File {
		names[f.Name] = true
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open manifest: %v", err)
			}
			err = json.NewDecoder(rc).Decode(&manifest)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("decode manifest: %v", err)
			}
		}
	}
	if !names["logs/engine/segment-100.jsonl"] {
		t.Fatalf("missing engine segment in archive: %v", names)
	}
	if !names["logs/hang/hang-200.txt"] {
		t.Fatalf("missing hang snapshot in archive: %v", names)
	}
	if names["logs/hang/hang-300.txt"] {
		t.Fatalf("symlink hang snapshot must not be exported: %v", names)
	}
	if manifest.EngineLogs.IncludedFiles != 1 {
		t.Fatalf("expected EngineLogs.IncludedFiles=1, got %d", manifest.EngineLogs.IncludedFiles)
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("expected 2 files in manifest.Files, got %d (%+v)", len(manifest.Files), manifest.Files)
	}
	foundHang := false
	for _, f := range manifest.Files {
		if strings.HasPrefix(f.Name, "logs/hang/") && len(f.SHA256) == 64 {
			foundHang = true
		}
	}
	if !foundHang {
		t.Fatalf("expected hang file with sha256 in manifest.Files: %+v", manifest.Files)
	}
}
