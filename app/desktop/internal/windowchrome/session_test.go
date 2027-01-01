package windowchrome

import (
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
)

func TestPanelMaterial(t *testing.T) {
	for kind, radius := range map[desktopkit.PanelKind]int{
		desktopkit.ClipboardPanel: 0, desktopkit.ClipboardFlyout: defaultCornerRadius, desktopkit.RadarPanel: 26,
	} {
		if material, r := panelMaterial("darwin", kind, false); material != mygo.VibrancyNone || r != radius {
			t.Errorf("pre-26 panel %d: got (%q, %d)", kind, material, r)
		}
	}
	for _, tc := range []struct {
		platform string
		kind     desktopkit.PanelKind
		material mygo.Vibrancy
		radius   int
	}{
		{"windows", desktopkit.ClipboardPanel, mygo.VibrancyAcrylic, 8},
		{"windows", desktopkit.ClipboardFlyout, mygo.VibrancyAcrylic, 8},
		{"windows", desktopkit.RadarPanel, mygo.VibrancyAcrylic, 8},
		{"darwin", desktopkit.ClipboardPanel, mygo.VibrancyGlass, defaultCornerRadius},
		{"darwin", desktopkit.ClipboardFlyout, mygo.VibrancyNone, defaultCornerRadius},
		{"darwin", desktopkit.RadarPanel, mygo.VibrancyGlass, 26},
		{"linux", desktopkit.ClipboardPanel, mygo.VibrancyNone, 0},
		{"linux", desktopkit.ClipboardFlyout, mygo.VibrancyNone, defaultCornerRadius},
		{"linux", desktopkit.RadarPanel, mygo.VibrancyNone, 0},
	} {
		material, radius := panelMaterial(tc.platform, tc.kind, true)
		if material != tc.material || radius != tc.radius {
			t.Errorf("%s panel %d: got (%q, %d), want (%q, %d)", tc.platform, tc.kind, material, radius, tc.material, tc.radius)
		}
	}
}

func TestClampCornerRadii(t *testing.T) {
	cases := []struct {
		name  string
		radii [4]float32
		w, h  float64
		want  [4]float64
	}{
		{
			name:  "zero-radii",
			radii: [4]float32{0, 0, 0, 0},
			w:     800,
			h:     600,
			want:  [4]float64{0, 0, 0, 0},
		},
		{
			name:  "floating-uniform",
			radii: [4]float32{12, 12, 12, 12},
			w:     800,
			h:     600,
			want:  [4]float64{12, 12, 12, 12},
		},
		{
			name:  "clamped-to-half-min-dimension",
			radii: [4]float32{24, 12, 30, 8},
			w:     20,
			h:     40,
			want:  [4]float64{10, 10, 10, 8},
		},
		{
			name:  "zero-or-negative-size",
			radii: [4]float32{12, 12, 12, 12},
			w:     0,
			h:     600,
			want:  [4]float64{0, 0, 0, 0},
		},
		{
			name:  "nan-and-negative-radii",
			radii: [4]float32{-4, float32(math.NaN()), float32(math.Inf(1)), 6},
			w:     100,
			h:     100,
			want:  [4]float64{0, 0, 0, 6},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampCornerRadii(tc.radii, tc.w, tc.h); got != tc.want {
				t.Fatalf("clampCornerRadii(%v, %v, %v) = %v, want %v", tc.radii, tc.w, tc.h, got, tc.want)
			}
		})
	}

	// Verify all 16 combinations of tiled/non-tiled corners produce non-overlapping clamped radii.
	for mask := 0; mask < 16; mask++ {
		tiled := EdgeFlags{
			Top:    mask&1 != 0,
			Right:  mask&2 != 0,
			Bottom: mask&4 != 0,
			Left:   mask&8 != 0,
		}
		radii := ResolveCornerRadii(false, false, tiled, 12)
		got := clampCornerRadii(radii, 200, 100)
		for i := range 4 {
			if radii[i] == 0 && got[i] != 0 {
				t.Fatalf("mask=%d corner %d expected 0, got %v", mask, i, got[i])
			}
			if radii[i] > 0 && got[i] != 12 {
				t.Fatalf("mask=%d corner %d expected 12, got %v", mask, i, got[i])
			}
		}
	}
}

func TestApplyRootFrameClippingModes(t *testing.T) {
	renderCornerAlpha := func(transparent, boxClip bool, radii [4]float32, drawBorder bool) (cornerA uint8, edgePixel color.RGBA) {
		tt := ui.NewTesterWith(func() {
			theme := ui.LightTheme()
			theme.Background = s.RGB(255, 255, 255)
			ui.Current().SetTheme(theme)
			root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255)))
			applyRootFrame(root, 1, radii, drawBorder, transparent, false, boxClip)
		}, 120, 80, ui.TesterOptions{})
		defer tt.Close()
		img := tt.Image()
		corner := img.RGBAAt(0, 0)
		midTop := img.RGBAAt(60, 0)
		return corner.A, midTop
	}

	// GPU / legacy transparent UI-root clip: corner is transparent (alpha == 0) while top edge has border.
	cornerA, midTop := renderCornerAlpha(true, false, [4]float32{12, 12, 12, 12}, true)
	if cornerA != 0 {
		t.Fatalf("expected transparent corner alpha=0 when boxClip=false, got %d", cornerA)
	}
	if midTop.R == 255 && midTop.G == 255 && midTop.B == 255 {
		t.Fatalf("expected 1px border tint on top edge, got pure white %+v", midTop)
	}

	// CPU/Cairo GtkBox clip mode: root stays opaque (alpha == 255) so CAIRO_OPERATOR_SOURCE + GtkBox clip avoids double-AA halo, while border still renders.
	cornerA, midTop = renderCornerAlpha(true, true, [4]float32{12, 12, 12, 12}, true)
	if cornerA != 255 {
		t.Fatalf("expected opaque corner alpha=255 when boxClip=true, got %d", cornerA)
	}
	if midTop.R == 255 && midTop.G == 255 && midTop.B == 255 {
		t.Fatalf("expected 1px border tint on top edge when boxClip=true, got pure white %+v", midTop)
	}

	// Non-transparent / XShape mode: corner stays opaque.
	cornerA, _ = renderCornerAlpha(false, false, [4]float32{12, 12, 12, 12}, true)
	if cornerA != 255 {
		t.Fatalf("expected opaque corner alpha=255 when transparent=false, got %d", cornerA)
	}
}

func TestControlsFollowMaximizedState(t *testing.T) {
	maximized := false
	toggles := 0
	tt := ui.NewTesterWith(func() {
		Controls(Actions{
			IsMaximized: func() bool { return maximized },
			ToggleMaximize: func() {
				maximized = !maximized
				toggles++
			},
		}, "zh-CN")
	}, 240, 60, ui.TesterOptions{})
	defer tt.Close()

	if err := tt.Click("最大化"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("还原"); !ok || toggles != 1 {
		t.Fatalf("maximize control did not update its label, toggles = %d", toggles)
	}
	tt.Key(0, ui.KeySpace)
	if _, ok := tt.Find("最大化"); !ok || toggles != 2 {
		t.Fatalf("the focused control did not restore through Space, toggles = %d", toggles)
	}
}

func TestResolveWorkspaceCornerRadius(t *testing.T) {
	cases := []struct {
		name       string
		platform   string
		liveRadius float32
		caps       SessionCaps
		want       float32
	}{
		{name: "macOS 26 live", platform: "darwin", liveRadius: 16, want: 16},
		{name: "macOS 15 live", platform: "darwin", liveRadius: 10, want: 10},
		{name: "macOS fallback", platform: "darwin", liveRadius: 0, want: 10},
		{name: "Windows 11 live", platform: "windows", liveRadius: 8, want: 8},
		{name: "Windows fallback", platform: "windows", liveRadius: 0, want: 8},
		{name: "Linux CSD caps", platform: "linux", liveRadius: 0, caps: SessionCaps{CornerRadius: 12}, want: 12},
		{name: "Linux fallback", platform: "linux", liveRadius: 0, want: 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveWorkspaceCornerRadius(tc.platform, tc.liveRadius, tc.caps); got != tc.want {
				t.Fatalf("ResolveWorkspaceCornerRadius(%q, %v, %+v) = %v, want %v", tc.platform, tc.liveRadius, tc.caps, got, tc.want)
			}
		})
	}
}

func TestApplyFloatingLinuxCaps(t *testing.T) {
	waylandSSD := ResolveSessionCapsWithProbe("linux", display.Wayland, false, mygo.WindowButtons{}, true, false, false)
	if waylandSSD.WindowBorder {
		t.Fatalf("expected non-floating Wayland SSD WindowBorder=false")
	}

	nonFloating := applyFloatingLinuxCaps(waylandSSD, false)
	if nonFloating.WindowBorder {
		t.Fatalf("expected non-floating caps to preserve WindowBorder=false")
	}

	floating := applyFloatingLinuxCaps(waylandSSD, true)
	if !floating.WindowBorder {
		t.Fatalf("expected floating Wayland SSD WindowBorder=true")
	}
	if !floating.SupportsRoundedSurface || floating.CornerRadius != defaultCornerRadius {
		t.Fatalf("expected floating Wayland SSD rounded surface radius=%v, got supports=%v radius=%v",
			defaultCornerRadius, floating.SupportsRoundedSurface, floating.CornerRadius)
	}

	waylandCSD := ResolveSessionCapsWithProbe("linux", display.Wayland, false, mygo.WindowButtons{End: []string{"close"}}, false, false, false)
	floatingCSD := applyFloatingLinuxCaps(waylandCSD, true)
	if !floatingCSD.WindowBorder {
		t.Fatalf("expected floating Wayland CSD WindowBorder=true")
	}
}

func TestCaptionButtonHeight(t *testing.T) {
	if captionButtonHeightDIP != 30 {
		t.Fatalf("captionButtonHeightDIP = %v, want 30", captionButtonHeightDIP)
	}
}
