// Package showcase composes the independent BoardUI fixture. It owns synthetic
// form data only and never connects to a service or system clipboard.
package showcase

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// App owns form state. Native controls own focus and editor state.
type App struct {
	Dark                                            bool
	Colors                                          *boardui.ColorTheme
	Open, RoleOpen                                  *ui.Signal[bool]
	Name, Password, ReadOnly, Disabled, Role, Error *ui.Signal[string]
	Saved                                           int
}

func New() *App {
	if err := boardui.LoadFonts(); err != nil {
		panic(err)
	}
	return &App{
		Open: ui.NewSignal(false), RoleOpen: ui.NewSignal(false),
		Name: ui.NewSignal("Maya Chen"), Password: ui.NewSignal("secret"),
		ReadOnly: ui.NewSignal("Managed by workspace"), Disabled: ui.NewSignal("Not available"),
		Role: ui.NewSignal("member"), Error: ui.NewSignal(""),
	}
}

// View is shared by the standalone native demo and the complete software E2E.
func (a *App) View() {
	k := boardui.Kit{Dark: a.Dark, Colors: a.Colors}
	k.Apply()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Background(k.Color("background-full"))).Children(func() {
		k.Button("Open settings", boardui.ButtonProps{}).OnClick(func() { a.Open.Set(true) })
	})
	ui.Watch(a.Open.Get, func(open, _ bool) {
		if !open {
			a.RoleOpen.Set(false)
		}
	})
	k.Dialog(boardui.DialogProps{Open: a.Open, Title: "Workspace settings", Description: "Manage your profile and workspace access.", Width: 480}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
			k.Input(a.Name, boardui.InputProps{Label: "Name", Description: "Your display name.", ErrorText: a.Error.Get, Required: true,
				OnChange: func() {
					if strings.TrimSpace(a.Name.Peek()) != "" {
						a.Error.Set("")
					}
				},
			})
			k.Input(a.Password, boardui.InputProps{Label: "Password", Password: true})
			k.Input(a.ReadOnly, boardui.InputProps{Label: "Read-only", ReadOnly: true})
			k.Input(a.Disabled, boardui.InputProps{Label: "Disabled", Disabled: true})
			k.Select(boardui.SelectProps{Label: "Role", Value: a.Role, Open: a.RoleOpen, Items: []boardui.SelectItem{{Value: "member", Label: "Member"}, {Value: "admin", Label: "Administrator"}, {Value: "viewer", Label: "Viewer"}}})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(12), s.MarginTop(8)).Children(func() {
				k.Button("Cancel", boardui.ButtonProps{Variant: "secondary"}).OnClick(func() { a.Open.Set(false) })
				k.Button("Save changes", boardui.ButtonProps{}).OnClick(func() {
					if strings.TrimSpace(a.Name.Peek()) == "" {
						a.Error.Set("Name is required.")
						return
					}
					a.Saved++
					a.Open.Set(false)
				})
			})
		})
	})
}
