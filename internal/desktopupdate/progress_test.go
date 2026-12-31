package desktopupdate

import (
	"crypto/sha256"
	"os"
	"slices"
	"testing"
)

func TestProgressTracksRetainedBytes(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "archive")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var got []int64
	s := archiveStage{file: &temporaryFile{File: f}, digest: sha256.New(), limit: 4, report: func(n, total int64) {
		if total != 4 {
			t.Fatal(total)
		}
		got = append(got, n)
	}}
	write := func(data string) {
		t.Helper()
		if _, err := s.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	s.progress()
	write("a")
	write("bcd")
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	write("abcd")
	if !slices.Equal(got, []int64{0, 1, 4, 0, 4}) {
		t.Fatal(got)
	}
}

func BenchmarkDownloadProgress(b *testing.B) {
	s := archiveStage{limit: 512 << 20, report: func(int64, int64) {}}
	for b.Loop() {
		s.size += 32 << 10
		if s.size > s.limit {
			s.size = 0
		}
		s.progress()
	}
}
