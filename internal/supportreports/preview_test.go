package supportreports

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/logarchive"
)

func BenchmarkReportPreview(b *testing.B) {
	dir := b.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		b.Fatal(err)
	}
	line := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"engine.started"}`+"\n",
		time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(logs, "segment-1.jsonl"), []byte(strings.Repeat(line, 10_001)), 0o600); err != nil {
		b.Fatal(err)
	}
	client := New(logarchive.Profile(dir).ReadSegments, dir, App{Platform: "ios", Version: "3.10.0", Build: "273"}, nil)
	b.ReportAllocs()
	for b.Loop() {
		preview, err := client.Preview(b.Context())
		if err != nil || preview.Count != 10_000 || !preview.Partial {
			b.Fatalf("preview must apply its event ceiling: %v", err)
		}
	}
}
