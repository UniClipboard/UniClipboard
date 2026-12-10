package clipboardintegration

import (
	"errors"
	"testing"

	"github.com/uniclipboard/unic/internal/clip"
)

func TestApplyFileReadbackFailure(t *testing.T) {
	t.Parallel()

	want := clip.Snapshot{Files: []clip.File{{Path: "expected"}}}
	matching := clip.Snapshot{Files: want.Files, CopyID: "generation"}
	for _, tc := range []struct {
		name    string
		back    clip.Snapshot
		readErr error
		reason  string
	}{
		{name: "matching", back: matching},
		{name: "read error", readErr: errors.New("read failed"), reason: "readback_failed"},
		{name: "generation", back: clip.Snapshot{Files: want.Files, CopyID: "new"}, reason: "readback_generation_changed"},
		{name: "file count", back: clip.Snapshot{CopyID: matching.CopyID}, reason: "readback_file_count_mismatch"},
		{name: "file path", back: clip.Snapshot{Files: []clip.File{{Path: "different"}}, CopyID: matching.CopyID}, reason: "readback_file_path_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := applyReadbackFailure(want, tc.back, matching.CopyID, "", nil, tc.readErr); got != tc.reason {
				t.Errorf("read-back failure = %q, want %q", got, tc.reason)
			}
		})
	}
}
