package localcontent

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathSourceAllowsMoveAndDeleteWhileReading(t *testing.T) {
	for _, test := range []struct {
		name     string
		move     bool
		longPath bool
	}{
		{name: "move", move: true},
		{name: "delete"},
		{name: "move-long-path", move: true, longPath: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if test.longPath {
				dir = filepath.Join(dir, strings.Repeat("long-path-", 24))
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			source := filepath.Join(dir, "剪贴板 file.txt")
			const body = "clipboard file"
			if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			reader, _, err := (PathSource{Path: source}).Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()

			if test.move {
				err = os.Rename(source, filepath.Join(dir, "moved.txt"))
			} else {
				err = os.Remove(source)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != body {
				t.Fatalf("read %q, want %q", got, body)
			}
		})
	}
}
