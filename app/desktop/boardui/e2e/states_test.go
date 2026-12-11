package e2e_test

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// This complete gallery uses the public component API. Check every pinned
// Button variant/size through real pointer and key input before adding controls.
func scenarioStatesEndToEnd(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			name := fmt.Sprintf("states-%t-%gx", dark, scale)
			t.Run(name, func(t *testing.T) {
				if err := boardui.LoadFonts(); err != nil {
					t.Fatal(err)
				}
				k := boardui.Kit{Dark: dark}
				count := 0
				text := ui.NewSignal("中文 日本語 한국어 🙂")
				role := ui.NewSignal("member")
				open := ui.NewSignal(false)
				view := func() {
					k.Apply()
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(8), s.Background(boardui.Token(dark, "background-full"))).Children(func() {
						for _, size := range []string{"medium", "small", "xs"} {
							for _, variant := range []string{"primary", "secondary", "ghost", "danger"} {
								id := size + "-" + variant
								ui.Row().Key(id).Style(s.Gap(12), s.Align(s.Center)).Children(func() {
									k.Button(id, boardui.ButtonProps{Size: size, Variant: variant}).OnClick(func() { count++ })
									k.Button("", boardui.ButtonProps{Size: size, Variant: variant, Icon: "settings", Label: "Add " + id})
									k.Button("Disabled "+id, boardui.ButtonProps{Size: size, Variant: variant, Disabled: true})
								})
							}
						}
						k.Input(text, boardui.InputProps{Label: "Gallery input", Description: "Mixed-script text", Size: "small"})
						k.Select(boardui.SelectProps{Label: "Gallery select", Value: role, Open: open, Size: "sm", Items: []boardui.SelectItem{{Value: "member", Label: "Member"}, {Value: "blocked", Label: "Blocked", Disabled: true}, {Value: "admin", Label: "Admin"}}})
					})
				}
				tt := ui.NewTester(view, 1000, 760)
				tt.SetLocale("en-US")
				tt.SetScale(scale)
				capture(t, tt, name+"-default")
				for _, size := range []string{"medium", "small", "xs"} {
					for _, variant := range []string{"primary", "secondary", "ghost", "danger"} {
						id := size + "-" + variant
						a := mustAccess(t, tt, ui.RoleButton, id)
						expected := map[string]float32{"medium": 36, "small": 32, "xs": 24}[size]
						if a.Bounds.H != expected {
							t.Fatalf("%s height=%v want %v", id, a.Bounds.H, expected)
						}
						if !mustAccess(t, tt, ui.RoleButton, "Disabled "+id).Disabled {
							t.Fatalf("disabled %s exposed enabled", id)
						}
						mustAccess(t, tt, ui.RoleButton, "Add "+id)
						point := ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2}
						tt.MoveTo(point)
						tt.Advance(200 * time.Millisecond)
						capture(t, tt, name+"-"+id+"-hover")
						tt.Press(point, 0)
						tt.Advance(220 * time.Millisecond)
						capture(t, tt, name+"-"+id+"-pressed")
						tt.Release(point)
						tt.Advance(420 * time.Millisecond)
					}
				}
				if count != 12 {
					t.Fatalf("button activation count=%d", count)
				}
				// Keyboard focus, disabled skip and selection are full view interactions.
				mustClick(t, tt, "Gallery select")
				tt.Key(0, ui.KeyEnd)
				tt.Key(0, ui.KeyEnter)
				if role.Peek() != "admin" {
					t.Fatalf("disabled skip/End selection=%s", role.Peek())
				}
				tt.Key(0, ui.KeyTab)
				capture(t, tt, name+"-focus")
				tt.Advance(time.Second)
				capture(t, tt, name+"-settled")
			})
		}
	}
	scenarioNarrowReducedMotionEndToEnd(t)
}
