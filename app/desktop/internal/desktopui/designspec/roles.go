package designspec

import "github.com/egoist/mygo/ui"

var roleByName = map[string]ui.AccessRole{
	"menu_item":          ui.RoleMenuItem,
	"menu_item_checkbox": ui.RoleMenuItemCheckBox,
	"menu_item_radio":    ui.RoleMenuItemRadio,
	"button":             ui.RoleButton,
	"menu_button":        ui.RoleMenuButton,
	"popup_button":       ui.RolePopUpButton,
	"toggle_button":      ui.RoleToggleButton,
	"switch":             ui.RoleSwitch,
	"checkbox":           ui.RoleCheckBox,
	"radio":              ui.RoleRadio,
	"text_field":         ui.RoleTextField,
	"search":             ui.RoleSearch,
	"slider":             ui.RoleSlider,
	"tab":                ui.RoleTab,
	"link":               ui.RoleLink,
	"disclosure":         ui.RoleDisclosure,
	"combobox":           ui.RoleComboBox,
	"dialog":             ui.RoleDialog,
	"alert_dialog":       ui.RoleAlertDialog,
	"menu":               ui.RoleMenu,
	"popup":              ui.RolePopup,
	"tooltip":            ui.RoleTooltip,
	"toolbar":            ui.RoleToolbar,
	"navigation":         ui.RoleNavigation,
	"heading":            ui.RoleHeading,
	"region":             ui.RoleRegion,
	"text":               ui.RoleText,
	"scroll":             ui.RoleScroll,
}

var nameByRole = func() map[ui.AccessRole]string {
	m := make(map[ui.AccessRole]string, len(roleByName))
	for name, role := range roleByName {
		m[role] = name
	}
	return m
}()

// ParseRole maps a declarative spec role name to a mygo ui.Role.
func ParseRole(name string) (ui.AccessRole, bool) {
	r, ok := roleByName[name]
	return r, ok
}

// RoleName returns a human-readable name for a mygo ui.Role.
func RoleName(r ui.AccessRole) string {
	if s, ok := nameByRole[r]; ok {
		return s
	}
	return "role_other"
}

// IsLeafInteractive reports whether r is a leaf interactive control that should
// participate in sibling overlap, viewport containment, and hit-target checks.
func IsLeafInteractive(r ui.AccessRole) bool {
	switch r {
	case ui.RoleButton,
		ui.RoleMenuButton,
		ui.RolePopUpButton,
		ui.RoleToggleButton,
		ui.RoleSwitch,
		ui.RoleCheckBox,
		ui.RoleRadio,
		ui.RoleTextField,
		ui.RoleSearch,
		ui.RoleSlider,
		ui.RoleTab,
		ui.RoleLink,
		ui.RoleDisclosure,
		ui.RoleComboBox:
		return true
	default:
		return false
	}
}

// IsOverlayContainer reports whether r represents a floating overlay layer
// whose interior controls should be scoped separately from underlying controls.
func IsOverlayContainer(r ui.AccessRole) bool {
	switch r {
	case ui.RoleDialog, ui.RoleAlertDialog, ui.RoleMenu, ui.RolePopup, ui.RoleTooltip:
		return true
	default:
		return false
	}
}

// IsLayoutTrackedRole reports whether r participates in hover layout-shift
// tracking (interactive controls, landmarks/containers, and rendered text).
func IsLayoutTrackedRole(r ui.AccessRole) bool {
	if IsLeafInteractive(r) {
		return true
	}
	switch r {
	case ui.RoleRegion,
		ui.RoleToolbar,
		ui.RoleHeading,
		ui.RoleText,
		ui.RoleTable,
		ui.RoleList,
		ui.RoleScroll,
		ui.RoleColumnHeader:
		return true
	default:
		return false
	}
}
