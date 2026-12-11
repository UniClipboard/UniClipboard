package desktopkit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionSheetDoneEscapeFocus(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		for _, variant := range []SheetVariant{SheetManagement, SheetTask} {
			open := ui.NewSignal(false)
			done, closed := 0, 0
			outside := 0
			view := func() {
				k.Apply()
				ui.Column().Style(style.Padding(20), style.Gap(8)).Children(func() {
					ui.ButtonBase().Key("opener").Label("Open").Style(style.Padding(8)).Children(func() { ui.Text("Open") }).OnClick(func() {
						open.Set(true)
					})
					ui.ButtonBase().Key("other").Label("Other").Style(style.Padding(8)).Children(func() { ui.Text("Other") }).OnClick(func() {
						outside++
					})
					k.Sheet(SheetProps{
						Variant: variant, Open: open, Title: "Devices", Done: "Done",
						Header: func() { ui.Text("filter") },
						Footer: func() { ui.Text("3 devices") },
						OnDone: func() { done++ }, OnClosed: func() { closed++ },
					}, func() { ui.Text("body row") })
				})
			}
			tt := compositionTester(t, view, 900, 700)
			if tt.HasText("body row") {
				t.Fatal("sheet visible while closed")
			}
			if err := tt.Click("Open"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			for _, s := range []string{"Devices", "filter", "body row", "3 devices", "Done"} {
				if !tt.HasText(s) {
					t.Fatalf("missing %q: %v", s, tt.Texts())
				}
			}
			// Tab must stay inside the sheet.
			for i := 0; i < 6; i++ {
				tt.Key(0, ui.KeyTab)
				if tt.Focused("Other") || tt.Focused("Open") {
					t.Fatal("focus escaped the sheet")
				}
			}
			if err := tt.Click("Done"); err != nil || done != 1 || open.Peek() {
				t.Fatalf("done: %v count=%d open=%v", err, done, open.Peek())
			}
			if closed != 0 || !tt.HasText("body row") {
				t.Fatal("Done removed the sheet before the exit finished")
			}
			tt.Advance(350 * time.Millisecond)
			if closed != 1 || tt.HasText("body row") || !tt.Focused("Open") {
				t.Fatalf("Done exit count=%d focus restored=%t", closed, tt.Focused("Open"))
			}
			if err := tt.Click("Open"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			tt.Key(0, ui.KeyEscape)
			if open.Peek() {
				t.Fatal("Escape did not request closure")
			}
			// The fixed BoardUI exit lasts 300ms; keep scope until it finishes.
			tt.Advance(350 * time.Millisecond)
			if closed != 2 || tt.HasText("body row") {
				t.Fatal("Escape did not close the sheet")
			}
			if !tt.Focused("Open") {
				t.Fatal("focus did not return to the opener")
			}
		}
	})
}
