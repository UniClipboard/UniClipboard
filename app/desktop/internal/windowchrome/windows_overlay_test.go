package windowchrome

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestNeedsWindowsPlainTransparentOverlay(t *testing.T) {
	cases := []struct {
		name string
		opts mygo.WindowOptions
		want bool
	}{
		{
			name: "cue floating pill panel",
			opts: mygo.WindowOptions{
				Frameless:     true,
				Panel:         true,
				Transparent:   true,
				DisableShadow: true,
				DisableResize: true,
			},
			want: true,
		},
		{
			name: "quick panel opaque",
			opts: mygo.WindowOptions{
				Frameless:     true,
				DisableResize: true,
			},
			want: false,
		},
		{
			name: "transparent with system shadow",
			opts: mygo.WindowOptions{
				Frameless:   true,
				Transparent: true,
			},
			want: false,
		},
		{
			name: "transparent with vibrancy",
			opts: mygo.WindowOptions{
				Frameless:     true,
				Transparent:   true,
				DisableShadow: true,
				Vibrancy:      mygo.VibrancyAcrylic,
			},
			want: false,
		},
		{
			name: "framed window",
			opts: mygo.WindowOptions{
				Transparent:   true,
				DisableShadow: true,
			},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsWindowsPlainTransparentOverlay(tc.opts); got != tc.want {
				t.Fatalf("needsWindowsPlainTransparentOverlay(%+v) = %v, want %v", tc.opts, got, tc.want)
			}
		})
	}
}

func TestPlainOverlayWindowStyle(t *testing.T) {
	const wsClipChildren uintptr = 0x02000000
	const wsVisible uintptr = 0x10000000

	initial := winStyleCaption | winStyleThickFrame | wsClipChildren | wsVisible
	got := plainOverlayWindowStyle(initial, true)
	want := winStylePopup | wsClipChildren | wsVisible
	if got != want {
		t.Fatalf("plainOverlayWindowStyle(%#x, true) = %#x, want %#x", initial, got, want)
	}
	if got&winStyleCaption != 0 {
		t.Fatalf("expected WS_CAPTION cleared, got %#x", got)
	}
	if got&winStyleThickFrame != 0 {
		t.Fatalf("expected WS_THICKFRAME cleared, got %#x", got)
	}
	if got&winStylePopup == 0 {
		t.Fatalf("expected WS_POPUP set, got %#x", got)
	}

	if unchanged := plainOverlayWindowStyle(initial, false); unchanged != initial {
		t.Fatalf("plainOverlayWindowStyle(%#x, false) = %#x, want unchanged %#x", initial, unchanged, initial)
	}
}
