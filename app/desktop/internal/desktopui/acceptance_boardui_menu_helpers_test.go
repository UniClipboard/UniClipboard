package desktopui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func boarduiPopupEntries(tt *ui.Tester) []ui.AccessInfo {
	tree, all := tt.Access(), tt.AccessAll()
	var items []ui.AccessInfo
	for i, node := range all {
		if node.Offscreen || node.Name == "" {
			continue
		}
		switch node.Role {
		case ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio:
			items = append(items, node)
		case ui.RoleListItem:
			if !node.Selectable {
				continue
			}
			// SelectBase exposes a top-level list and the dock places its
			// options inside the toolbar or picker sheet.
			for parent := tree.Nodes[i].Parent; parent >= 0; parent = tree.Nodes[parent].Parent {
				owner := tree.Nodes[parent]
				listPopup := owner.Role == ui.RoleList && owner.Parent < 0 && all[parent].Selectable
				if owner.Role == ui.RolePopup || owner.Role == ui.RoleToolbar || listPopup {
					items = append(items, node)
					break
				}
			}
		}
	}
	return items
}

// boarduiMenuItems reads the actual in-window accessible menu/listbox. It does
// not fabricate a system-menu request or invoke a command behind the view.
func boarduiMenuItems(tt *ui.Tester) []string {
	var items []string
	for _, node := range boarduiPopupEntries(tt) {
		if !slices.Contains(items, node.Name) {
			items = append(items, node.Name)
		}
	}
	return items
}

// boarduiChooseMenu drives visible options and nested menus by pointer. The
// caller's existing state/persistence assertions remain the acceptance verdict.
func boarduiChooseMenu(tt *ui.Tester, path ...string) error {
	if len(path) == 0 {
		return fmt.Errorf("empty menu choice")
	}
	if len(boarduiMenuItems(tt)) == 0 {
		return fmt.Errorf("in-window popup has no accessible menu/listbox items")
	}
	// Failure mode: the history group "今天" or sidebar device name can be
	// identical to an open option. Text-only Click would hit that background
	// label. Resolve a real visible option/menu-item role and use its bounds.
	entry := func(label string) (ui.AccessInfo, error) {
		var matches []ui.AccessInfo
		for _, node := range boarduiPopupEntries(tt) {
			if node.Name == label {
				matches = append(matches, node)
			}
		}
		if len(matches) != 1 {
			return ui.AccessInfo{}, fmt.Errorf("visible popup entry %q matched %d roles", label, len(matches))
		}
		if matches[0].Disabled {
			return ui.AccessInfo{}, fmt.Errorf("popup entry %q is disabled", label)
		}
		if matches[0].Bounds.W <= 0 || matches[0].Bounds.H <= 0 {
			return ui.AccessInfo{}, fmt.Errorf("popup entry %q has no visible bounds", label)
		}
		return matches[0], nil
	}
	for i, label := range path {
		node, err := entry(label)
		if err != nil {
			return err
		}
		point := node.Bounds.Center()
		if i < len(path)-1 {
			tt.MoveTo(point)
			tt.Advance(300 * time.Millisecond)
			if _, err := entry(path[i+1]); err != nil {
				tt.ClickAt(point)
			}
			tt.Advance(300 * time.Millisecond)
		} else {
			tt.ClickAt(point)
		}
	}
	return nil
}

// boarduiTableCell scopes a duplicate visible tag label to its real container
// (table cell or grouped-list row). Scroll only that container when a row is
// outside its viewport. Never send an event to the background sidebar merely
// because its text is identical.
func boarduiTableCell(tt *ui.Tester, containerName, label string) (ui.Rect, error) {
	for attempt := 0; attempt < 4; attempt++ {
		container, ok := tt.AccessByRole(ui.RoleTable, containerName)
		isList := false
		if !ok {
			container, ok = tt.AccessByRole(ui.RoleList, containerName)
			isList = ok
		}
		if !ok {
			return ui.Rect{}, fmt.Errorf("container %q missing", containerName)
		}
		within := func(r ui.Rect) bool {
			return r.X >= container.Bounds.X-.1 && r.X+r.W <= container.Bounds.X+container.Bounds.W+.1 && r.Y >= container.Bounds.Y-.1 && r.Y+r.H <= container.Bounds.Y+container.Bounds.H+.1 && r.W > 0 && r.H > 0
		}
		all := tt.AccessAll()
		if isList {
			for _, item := range all {
				if item.Role == ui.RoleListItem && !item.Offscreen && within(item.Bounds) && item.Name == label {
					// Return the label region on the left half of the row so clicks
					// land on the row body rather than the swatch or trailing switch.
					r := item.Bounds
					return ui.Rect{X: r.X + 44, Y: r.Y, W: max(20, r.W*0.35), H: r.H}, nil
				}
			}
		} else {
			for _, cell := range all {
				if (cell.Role == ui.RoleCell || cell.Role == ui.RoleRowHeader) && !cell.Offscreen && within(cell.Bounds) && (cell.Name == label || strings.HasPrefix(cell.Name, label+" ")) {
					return cell.Bounds, nil
				}
			}
			for _, text := range all {
				if text.Role != ui.RoleText || text.Name != label || text.Offscreen || !within(text.Bounds) {
					continue
				}
				x, y := text.Bounds.X+text.Bounds.W/2, text.Bounds.Y+text.Bounds.H/2
				for _, cell := range all {
					if cell.Role != ui.RoleCell && cell.Role != ui.RoleRowHeader {
						continue
					}
					r := cell.Bounds
					if !cell.Offscreen && within(r) && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
						return r, nil
					}
				}
			}
		}
		if attempt < 3 {
			tt.Scroll(container.Bounds.Center(), 0, container.Bounds.H)
		}
	}
	return ui.Rect{}, fmt.Errorf("visible row %q in %q missing", label, containerName)
}

func boarduiTableClick(tt *ui.Tester, tableName, label string, mods ui.Modifiers, secondary bool) error {
	r, err := boarduiTableCell(tt, tableName, label)
	if err != nil {
		return err
	}
	point := r.Center()
	if secondary {
		tt.RightClickAt(point)
	} else {
		tt.HoldModifiers(mods)
		defer tt.HoldModifiers(0)
		tt.ClickAt(point)
	}
	return nil
}
