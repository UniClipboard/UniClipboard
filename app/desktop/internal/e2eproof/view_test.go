package e2eproof

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPopupEntries(t *testing.T) {
	list := func(name string) {
		ui.Column().Role(ui.RoleListBox).Label(name + " list").Children(func() {
			ui.Box().Role(ui.RoleOption).Label(name).Style(s.Width(80), s.Height(20))
		})
	}
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			list("top")
			ui.Column().Role(ui.RoleGroup).Label("page").Children(func() { list("inline") })
			ui.Column().Role(ui.RolePopup).Label("picker").Children(func() { list("popup") })
			ui.Column().Role(ui.RoleToolbar).Label("dock").Children(func() { list("toolbar") })
			ui.Column().Style(s.Height(20), s.Overflow(s.Clip)).Children(func() {
				for _, name := range []string{"visible", "hidden"} {
					ui.Box().Role(ui.RoleMenuItem).Label(name).Style(s.Width(80), s.Height(20), s.NoShrink(true))
				}
			})
		})
	}, 240, 200)
	defer tt.Close()
	var names []string
	for _, node := range PopupEntries(tt) {
		names = append(names, node.Name)
	}
	if !slices.Equal(names, []string{"top", "popup", "toolbar", "visible"}) {
		t.Fatalf("popup entries = %v", names)
	}
}
