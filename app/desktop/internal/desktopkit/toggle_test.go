package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionToggleControls(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		tg, sw, cb := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
		val := ui.NewSignal(5.0)
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(20), s.Gap(8)).Children(func() {
				k.ToggleButton(tg, "Tog", ToggleButtonProps{})
				k.Switch(sw, SwitchProps{Label: "Sw"})
				k.Checkbox(cb, CheckboxProps{Label: "Cb"})
				k.Slider(val, SliderProps{Label: "Sl", Min: 0, Max: 10, Step: 1})
			})
		}
		tt := compositionTester(t, view, 300, 300)
		for name, p := range map[string]*ui.Signal[bool]{"Tog": tg, "Sw": sw, "Cb": cb} {
			if err := tt.Click(name); err != nil || !p.Peek() {
				t.Fatalf("%s click: %v %v", name, err, p.Peek())
			}
			tt.Key(0, ui.KeySpace)
			if p.Peek() {
				t.Fatalf("%s space did not toggle off", name)
			}
		}
		_ = tt.Click("Sl")
		before := val.Peek()
		tt.Key(0, ui.KeyRight)
		if val.Peek() <= before {
			t.Fatalf("slider right: %v -> %v", before, val.Peek())
		}
	})
}

func scenarioCompositionToggleDisabled(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		sw, cb, tg := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(20), s.Gap(8)).Children(func() {
				k.ToggleButton(tg, "Tog", ToggleButtonProps{Disabled: true})
				k.Switch(sw, SwitchProps{Label: "Sw", Disabled: true})
				k.Checkbox(cb, CheckboxProps{Label: "Cb", Disabled: true})
			})
		}
		tt := compositionTester(t, view, 300, 200)
		for _, n := range []string{"Tog", "Sw", "Cb"} {
			_ = tt.Click(n)
		}
		if sw.Peek() || cb.Peek() || tg.Peek() {
			t.Fatal("disabled control toggled")
		}
	})
}
