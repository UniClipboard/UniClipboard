package window

import (
	"slices"
	"strconv"
	"testing"
)

func TestPreviewWindowPrioritizesVisibleRows(t *testing.T) {
	for _, tc := range []struct {
		quick bool
		want  []string
	}{
		{true, []string{"5", "6", "7", "2", "3", "4", "8", "9", "10"}},
		{false, []string{"5", "6", "7", "0", "1", "2", "3", "4", "8", "9", "10", "11", "12"}},
	} {
		s := newSession(t.Context(), nil, tc.quick)
		s.Details.Visible(5, 7, 13, strconv.Itoa)
		if !slices.Equal(s.Details.Window, tc.want) {
			t.Fatalf("quick=%t: preview window %v, want %v", tc.quick, s.Details.Window, tc.want)
		}
		s.Details.Visible(-1, -1, 13, strconv.Itoa)
		if len(s.Details.Window) != 0 {
			t.Fatal("empty viewport retained neighbors")
		}
		s.Close()
	}
}
