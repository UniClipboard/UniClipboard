package desktopkeys

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/internal/preferences"
)

const (
	Default          = "default"
	Vim              = "vim"
	Normal           = "normal"
	Insert           = "insert"
	Visual           = "visual"
	PanelTag         = "quickPanel.tagSearch"
	PanelDevice      = "quickPanel.deviceSearch"
	PanelEraseWord   = "quickPanel.eraseWord"
	PanelEraseStart  = "quickPanel.eraseStart"
	PanelCancelInput = "quickPanel.cancelInput"
	PanelInsert      = "quickPanel.enterInsert"
	PanelVisual      = "quickPanel.enterVisual"
	PanelAppend      = "quickPanel.append"
	PanelStart       = "quickPanel.insertStart"
	PanelChange      = "quickPanel.changeSearch"
	PanelReverse     = "quickPanel.reverse"
	PanelAll         = "quickPanel.selectVisible"
	PanelHalfUp      = "quickPanel.halfUp"
	PanelHalfDown    = "quickPanel.halfDown"
	PanelHelp        = "quickPanel.help"
)

func LayoutID(d preferences.Desktop) string {
	if d.QuickPanelLayout == "" {
		return Default
	}
	return d.QuickPanelLayout
}

func LayoutModes(d preferences.Desktop) []string {
	id := LayoutID(d)
	if id == Vim || d.QuickPanelLayouts[id].Extends == Vim {
		return []string{Normal, Insert, Visual}
	}
	return []string{Default}
}

// LayoutActions returns a fresh catalogue only for opt-in layouts.
// Inheritance starts from platform defaults, never another user's edits.
func LayoutActions(d preferences.Desktop, mode string) []Action {
	var actions []Action
	for _, a := range ActionsForPlatform() {
		if a.Scope == Panel {
			actions = append(actions, a)
		}
	}
	if mode != Default {
		keys := vimKeys(mode)
		for i := range actions {
			actions[i].Defaults = keys[actions[i].ID]
		}
		var extra []Action
		for _, a := range []Action{
			{PanelTag, Panel, "搜索标签", nil}, {PanelDevice, Panel, "搜索设备", nil},
			{PanelEraseWord, Panel, "删除前一个单词", nil}, {PanelEraseStart, Panel, "删除到开头", nil}, {PanelCancelInput, Panel, "退出输入或复制选中文字", nil},
			{PanelInsert, Panel, "进入输入模式", nil}, {PanelVisual, Panel, "进入多选模式", nil},
			{PanelAppend, Panel, "在末尾搜索", nil}, {PanelStart, Panel, "在开头输入", nil},
			{PanelChange, Panel, "重新输入搜索", nil}, {PanelReverse, Panel, "反转选择顺序", nil},
			{PanelAll, Panel, "选择可见项", nil}, {PanelHalfUp, Panel, "向上半页", nil},
			{PanelHalfDown, Panel, "向下半页", nil}, {PanelHelp, Panel, "快捷键帮助", nil},
		} {
			if k, ok := keys[a.ID]; ok {
				a.Defaults = k
				extra = append(extra, a)
			}
		}
		actions = append(extra, actions...)
	}
	overrides := d.QuickPanelLayouts[LayoutID(d)].Modes[mode]
	for i, a := range actions {
		actions[i].Defaults = Bindings(overrides, a)
	}
	return actions
}

func vimKeys(mode string) map[string][]string {
	k := map[string][]string{
		PanelEscape: {"escape", "ctrl+bracketleft"}, PanelPaste: {"enter"}, PanelPlain: {"shift+enter"},
		PanelKeep: {"mod+enter"}, PanelTab: {"tab"}, PanelReverseTab: {"shift+tab"}, PanelBackspace: {"backspace"},
		PanelNext: {"ctrl+n", "arrowdown"}, PanelPrevious: {"ctrl+p", "arrowup"},
		PanelLeft: {"arrowleft"}, PanelRight: {"arrowright"},
	}
	if mode == Insert {
		k[PanelEraseWord] = []string{"ctrl+w"}
		k[PanelEraseStart] = []string{"ctrl+u"}
		k[PanelCancelInput] = []string{"ctrl+c"}
		return k
	}
	k[PanelLeft] = []string{"h", "shift+h", "arrowleft"}
	k[PanelRight] = []string{"l", "arrowright"}
	k[PanelNext] = []string{"j", "arrowdown"}
	k[PanelPrevious] = []string{"k", "arrowup"}
	k[PanelPaste] = []string{"p", "enter"}
	k[PanelPlain] = []string{"shift+p", "shift+enter"}
	for id, key := range map[string]string{
		PanelTag: "shift+3", PanelDevice: "shift+2", PanelInsert: "i", PanelStart: "shift+i", PanelAppend: "slash", PanelCopy: "y", PanelDismiss: "q",
		PanelFirst: "g g", PanelLast: "shift+g", PanelHalfDown: "ctrl+d", PanelHalfUp: "ctrl+u",
		PanelPageDown: "ctrl+f", PanelPageUp: "ctrl+b", PanelActions: "shift+semicolon", PanelHelp: "shift+slash",
		PanelScrollDown: "ctrl+e", PanelScrollUp: "ctrl+y", PanelActualSize: "z",
		PanelClear: "x", PanelMain: "g m", PanelSettings: "g s", PanelKeep: "g p",
		PanelFavorite: "f", PanelFavoritesFilter: "shift+f", PanelOpen: "o",
	} {
		k[id] = []string{key}
	}
	k[PanelAppend] = append(k[PanelAppend], "shift+a")
	k[PanelActions] = append(k[PanelActions], "shift+l")
	for i := range 9 {
		k[PanelResult(i, false)] = []string{strconv.Itoa(i + 1)}
	}
	if mode == Visual {
		k[PanelSelect] = []string{"space"}
		k[PanelExtendDown] = []string{"shift+j"}
		k[PanelExtendUp] = []string{"shift+k"}
		k[PanelReverse] = []string{"r"}
		k[PanelAll] = []string{"a"}
		k[PanelSeparator] = []string{"s"}
	} else {
		k[PanelVisual] = []string{"v"}
		k[PanelChange] = []string{"c c"}
		k[PanelDelete] = []string{"d d"}
		k[PanelSend] = []string{"s"}
		k[PanelPreview] = []string{"space"}
		k[PanelScrollDown] = []string{"shift+j", "ctrl+e"}
		k[PanelScrollUp] = []string{"shift+k", "ctrl+y"}
	}
	return k
}

func ValidateLayouts(d preferences.Desktop) error {
	if (d.QuickPanelLayout == "" || d.QuickPanelLayout == Default) && len(d.QuickPanelLayouts) == 0 {
		return nil
	}
	id := LayoutID(d)
	if id != Default && id != Vim && d.QuickPanelLayouts[id].Extends == "" {
		return fmt.Errorf("unknown layout %q", id)
	}
	if id == Vim {
		if _, ok := d.QuickPanelLayouts[id]; !ok {
			if err := validateLayout(d); err != nil {
				return err
			}
		}
	}
	for name, l := range d.QuickPanelLayouts {
		if strings.TrimSpace(name) == "" || name == Default || (name == Vim && l.Extends != "") || (name != Vim && l.Extends != Default && l.Extends != Vim) {
			return fmt.Errorf("invalid layout or base %q", name)
		}
		d.QuickPanelLayout = name
		if err := validateLayout(d); err != nil {
			return err
		}
	}
	return nil
}

func validateLayout(d preferences.Desktop) error {
	id := LayoutID(d)
	modes := LayoutModes(d)
	for m := range d.QuickPanelLayouts[id].Modes {
		if !slices.Contains(modes, m) {
			return fmt.Errorf("unknown mode %q in %s", m, id)
		}
	}
	for _, m := range modes {
		actions := LayoutActions(d, m)
		overrides := map[string][]string{}
		for key, values := range d.QuickPanelLayouts[id].Modes[m] {
			if err := validateAlternatives(id, m, key, values); err != nil {
				return err
			}
			overrides[key] = values
		}
		for _, a := range ActionsForPlatform() {
			if a.Scope == Global {
				a.Defaults = Bindings(d.Shortcuts, a)
				actions = append(actions, a)
				if keys, ok := d.Shortcuts[a.ID]; ok {
					overrides[a.ID] = keys
				}
			}
		}
		if err := validateActions(actions, overrides, d.QuickPanelShortcutForPlatform()); err != nil {
			return fmt.Errorf("%s.%s: %w", id, m, err)
		}
	}
	return nil
}

func validateAlternatives(id, mode, key string, values []string) error {
	if len(values) > 8 || !strings.HasPrefix(key, "quickPanel.") {
		return fmt.Errorf("invalid panel action %q", key)
	}
	// Even two alternatives of the same action cannot shadow each other.
	for i, value := range values {
		norm, err := Normalize(value)
		if err != nil {
			return err
		}
		for _, previous := range values[:i] {
			prev, _ := Normalize(previous)
			if Overlap(Panel, Physical(prev), Panel, Physical(norm)) {
				return fmt.Errorf("overlapping bindings for %s.%s: %s", id, mode, key)
			}
		}
	}
	return nil
}
