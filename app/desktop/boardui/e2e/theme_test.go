package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Exercise the shared theme through real public controls and application composition.
func scenarioThemeEndToEnd(t *testing.T) {
	if err := boardui.LoadFonts(); err != nil {
		t.Fatal(err)
	}
	light := map[string]s.Color{"accent-500": s.RGB(147, 51, 234), "background-full": s.RGB(250, 245, 255), "text-primary": s.RGB(59, 7, 100)}
	dark := map[string]s.Color{"accent-500": s.RGB(192, 132, 252), "background-full": s.RGB(30, 10, 45), "text-primary": s.RGB(243, 232, 255)}
	theme, err := boardui.NewColorTheme(light, dark)
	if err != nil {
		t.Fatal(err)
	}
	light["accent-500"] = s.RGB(0, 0, 0)
	if _, err := boardui.NewColorTheme(map[string]s.Color{"invalid-token": {}}, nil); err == nil {
		t.Fatal("unknown override accepted")
	}
	themeState := ui.NewSignal(desktopkit.Kit{Colors: theme})
	name := ui.NewSignal("Original")
	clicks := 0
	var observed ui.Theme
	view := func() {
		c := ui.Current()
		ui.DynamicOn(themeState.Get, func(k desktopkit.Kit) {
			k.Apply()
			observed = *c.Theme()
			public := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(12), s.Background(k.Color("background-full"))).Children(func() {
				public.Input(name, boardui.InputProps{Label: "Theme input"})
				public.Button("Save theme", boardui.ButtonProps{}).OnClick(func() { clicks++ })
				k.ActionBar(desktopkit.ActionBarProps{}, func() {
					ui.Text(name).Style(s.TextColor(public.Color("text-primary")))
				})
			})
		})
	}
	tt := ui.NewTester(view, 640, 480)
	tt.SetLocale("en-US")
	mustClick(t, tt, "Theme input")
	tt.Command("selectAll")
	tt.Type("Retained 中文")
	receipt := map[string]map[string]s.Color{}
	for _, isDark := range []bool{false, true, false} {
		k := desktopkit.Kit{Dark: isDark, Colors: theme}
		themeState.Set(k)
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		scheme := "light"
		if isDark {
			scheme = "dark"
		}
		wantAccent := s.RGB(147, 51, 234)
		if isDark {
			wantAccent = dark["accent-500"]
		}
		if observed.Accent != wantAccent || observed.Background != k.Color("background-full") || observed.Text != k.Color("text-primary") {
			t.Fatalf("native theme bypasses overrides: %+v", observed)
		}
		from, _ := (boardui.Kit{Dark: isDark, Colors: theme}).Gradient("button-primary-default")
		if from != wantAccent {
			t.Fatal("primary gradient bypasses accent")
		}
		copy := theme.Tokens(isDark)
		copy["accent-500"] = s.RGB(0, 0, 0)
		if k.Color("accent-500") != wantAccent {
			t.Fatal("theme snapshot aliases state")
		}
		if name.Peek() != "Retained 中文" {
			t.Fatal("theme switch reset caller state")
		}
		mustClick(t, tt, "Save theme")
		capture(t, tt, "theme-"+scheme)
		receipt[scheme] = theme.Tokens(isDark)
	}
	if clicks != 3 {
		t.Fatalf("button activation count: %d", clicks)
	}
	themeState.Set(desktopkit.Kit{})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if observed.Accent != boardui.Token(false, "accent-500") {
		t.Fatal("default theme was mutated")
	}
	capture(t, tt, "theme-default-restored")
	data, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"), "theme-tokens.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
