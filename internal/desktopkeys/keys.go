// Package desktopkeys defines the persisted desktop shortcut actions.
package desktopkeys

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	ZoomIn         = "global.zoomIn"
	ZoomOut        = "global.zoomOut"
	PanelWindowIn  = "quickPanel.windowIncrease"
	PanelWindowOut = "quickPanel.windowDecrease"
	PanelTextIn    = "quickPanel.textIncrease"
	PanelTextOut   = "quickPanel.textDecrease"
	Global         = "global"
	TogglePanel    = "global.toggleQuickPanel"
	ShowMain       = "global.showMainWindow"
	ShowFavorites  = "global.showFavoritePanel"
	ToggleStack    = "global.toggleFloatingStack"
	Window         = "window"
	History        = "history"
	Panel          = "panel"
	Stack          = "stack"

	// TogglePanelKeepFocus is Windows only and has no default binding.
	TogglePanelKeepFocus = "global.toggleQuickPanelKeepFocus"

	StackPrev  = "stack.prev"
	StackNext  = "stack.next"
	StackPaste = "stack.paste"
	StackExit  = "stack.exit"

	Settings             = "nav.settings"
	Sidebar              = "nav.toggleSidebar"
	Favorite             = "clipboard.favorite"
	Search               = "clipboard.search"
	All                  = "nav.allHistory"
	Favorites            = "nav.favorites"
	Devices              = "nav.devices"
	Plugins              = "nav.plugins"
	Audit                = "nav.audit"
	Layout               = "clipboard.toggleLayout"
	Tags                 = "clipboard.editTags"
	Actions              = "clipboard.actions"
	Send                 = "clipboard.send"
	PanelFavorite        = "quickPanel.favorite"
	PanelFavoritesFilter = "quickPanel.favoritesFilter"
	PanelActions         = "quickPanel.actions"
	PanelSend            = "quickPanel.send"
	PanelClear           = "quickPanel.clear"
)

type Action struct {
	ID, Scope, Label string
	Defaults         []string
}

var platformActions = buildActionsForPlatform()

func ActionsForPlatform() []Action {
	return platformActions
}

func buildActionsForPlatform() []Action {
	return buildActionsForGOOS(runtime.GOOS)
}

func buildActionsForGOOS(goos string) []Action {
	sidebar := "super+ctrl+s"
	if goos == "linux" {
		sidebar = "ctrl+b"
	}
	toggleStack := "ctrl+alt+c"
	stackPaste := "ctrl+alt+shift+v"
	if goos == "darwin" {
		toggleStack = "super+ctrl+c"
		stackPaste = "super+ctrl+shift+v"
	}
	actions := []Action{
		{TogglePanel, Global, "打开快捷面板", nil},
		{ShowMain, Global, "打开主窗口", nil},
		{ShowFavorites, Global, "打开快捷面板并筛选已收藏", nil},
		{ToggleStack, Global, "悬浮收集 / 顺序粘贴", []string{toggleStack}},
		{Settings, Window, "切换设置页", []string{"mod+comma"}},
		{ZoomIn, Window, "放大主界面", []string{"mod+equal", "mod+shift+equal"}},
		{ZoomOut, Window, "缩小主界面", []string{"mod+minus"}},
		{Sidebar, History, "切换侧栏", []string{sidebar}},
		{All, Window, "打开全部历史", []string{"mod+1"}},
		{Devices, Window, "管理设备…", []string{"mod+2"}},
		{Plugins, Window, "插件", []string{"mod+3"}},
		{Audit, Window, "审计日志", []string{"mod+4"}},
		{Favorites, Window, "打开已收藏", []string{"mod+shift+f"}},
		{Favorite, History, "切换收藏", []string{"f"}},
		{Search, History, "聚焦历史搜索框", []string{"mod+f"}},
		{Layout, History, "切换列表和网格", []string{"mod+shift+g"}},
		{Tags, History, "编辑标签", []string{"t"}},
		{Actions, History, "动作", []string{"mod+k"}},
		{Send, History, "发送到设备", []string{"mod+shift+d"}},
		{PanelFavorite, Panel, "切换收藏", []string{"mod+shift+f"}},
		{PanelFavoritesFilter, Panel, "切换仅看已收藏", []string{"mod+f"}},
		{PanelActions, Panel, "打开动作菜单", []string{"mod+k"}},
		{PanelSend, Panel, "发送到设备", []string{"mod+shift+d"}},
		{PanelClear, Panel, "清空搜索和筛选", []string{"mod+backspace"}},
		{StackPrev, Stack, "上一张", []string{"shift+arrowleft", "shift+arrowup"}},
		{StackNext, Stack, "下一张", []string{"shift+arrowright", "shift+arrowdown"}},
		{StackPaste, Stack, "粘贴当前项", []string{stackPaste}},
		{StackExit, Stack, "退出悬浮", []string{"escape"}},
	}
	if goos == "windows" {
		actions = slices.Insert(actions, 1, Action{TogglePanelKeepFocus, Global, "打开快捷面板并保持原窗口焦点", nil})
	}
	if goos == "linux" {
		actions = append(actions,
			Action{PanelWindowIn, Panel, "放大快捷面板窗口", []string{"ctrl+equal"}},
			Action{PanelWindowOut, Panel, "缩小快捷面板窗口", []string{"ctrl+minus"}},
			Action{PanelTextIn, Panel, "放大快捷面板文字", []string{"ctrl+shift+equal"}},
			Action{PanelTextOut, Panel, "缩小快捷面板文字", []string{"ctrl+shift+minus"}},
		)
	}
	return append(actions, panelActions(goos)...)
}

func Bindings(overrides map[string][]string, action Action) []string {
	if keys, ok := overrides[action.ID]; ok {
		return keys
	}
	return action.Defaults
}

// NamedKeys matches the keyboard keys exposed by mygo's logical-key events.
var NamedKeys = []string{
	"enter", "escape", "backspace", "tab", "space", "delete", "insert", "home", "end", "pageup", "pagedown",
	"arrowleft", "arrowright", "arrowup", "arrowdown", "minus", "equal", "comma", "period", "slash", "semicolon",
	"quote", "bracketleft", "bracketright", "backslash", "backquote",
	"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12",
}

var punctuationNames = map[string]string{
	"-": "minus", "=": "equal", ",": "comma", ".": "period", "/": "slash", ";": "semicolon", "'": "quote",
	"[": "bracketleft", "]": "bracketright", "\\": "backslash", "`": "backquote",
}

func Accelerator(stroke string) string {
	keyStart := strings.LastIndexByte(stroke, '+') + 1
	mods, key := stroke[:keyStart], stroke[keyStart:]
	for symbol, name := range punctuationNames {
		if key == name {
			key = symbol
			break
		}
	}
	return mods + strings.TrimPrefix(key, "arrow")
}

func modifierName(name string) string {
	switch name {
	case "meta", "command", "cmd", "win", "super":
		return "super"
	case "control", "ctrl":
		return "ctrl"
	case "option", "alt":
		return "alt"
	case "cmdorctrl", "commandorcontrol", "mod":
		return "mod"
	case "shift":
		return "shift"
	}
	return ""
}

func keyName(key string) (string, error) {
	if name, ok := punctuationNames[key]; ok {
		return name, nil
	}
	if (len(key) == 1 && strings.IndexByte("abcdefghijklmnopqrstuvwxyz0123456789", key[0]) >= 0) || slices.Contains(NamedKeys, key) {
		return key, nil
	}
	return "", fmt.Errorf("unsupported shortcut key %q", key)
}

// Hold describes a single key observed by Helper without claiming an accelerator.
type Hold struct {
	Key      string
	Duration time.Duration
}

// ParseHold returns a zero Hold for ordinary strokes and sequences. Keep these
// grammars separate so a hold can never reach a native accelerator or a portal.
func ParseHold(binding string) (Hold, error) {
	kind, raw, ok := strings.Cut(strings.TrimSpace(binding), ":")
	if !ok || !strings.EqualFold(kind, "hold") {
		return Hold{}, nil
	}
	key, duration, ok := strings.Cut(raw, ":")
	if !ok || key == "" {
		return Hold{}, errors.New("expected hold:<single key>:<duration>")
	}
	key = strings.ToLower(key)
	if mod := modifierName(key); mod != "" {
		key = mod
		if key == "mod" {
			key = platformMod()
		}
	} else {
		var err error
		key, err = keyName(key)
		if err != nil {
			return Hold{}, err
		}
	}
	d, err := time.ParseDuration(duration)
	if err != nil || d <= 0 {
		return Hold{}, errors.New("hold duration must be positive with a unit such as 2s or 750ms")
	}
	return Hold{Key: key, Duration: d}, nil
}

func Normalize(binding string) (string, error) {
	strokes := strings.Fields(strings.ToLower(binding))
	if len(strokes) < 1 || len(strokes) > 2 {
		return "", fmt.Errorf("shortcut requires one or two key combinations")
	}
	for i, stroke := range strokes {
		parts := strings.Split(stroke, "+")
		key, err := keyName(parts[len(parts)-1])
		if err != nil {
			return "", err
		}
		seen := map[string]bool{}
		for _, raw := range parts[:len(parts)-1] {
			part := modifierName(raw)
			if part == "" {
				return "", fmt.Errorf("unsupported shortcut modifier %q", raw)
			}
			if seen[part] {
				return "", fmt.Errorf("repeated shortcut modifier %q", part)
			}
			seen[part] = true
		}
		var normalized []string
		for _, mod := range []string{"ctrl", "alt", "shift", "super", "mod"} {
			if seen[mod] {
				normalized = append(normalized, mod)
			}
		}
		strokes[i] = strings.Join(append(normalized, key), "+")
	}
	return strings.Join(strokes, " "), nil
}

func platformMod() string {
	if runtime.GOOS == "darwin" {
		return "super"
	}
	return "ctrl"
}

func Physical(binding string) string {
	strokes := strings.Fields(binding)
	for i, stroke := range strokes {
		parts := strings.Split(stroke, "+")
		for j := range len(parts) - 1 {
			if parts[j] == "mod" {
				parts[j] = platformMod()
			}
		}
		normalized, _ := Normalize(strings.Join(parts, "+"))
		strokes[i] = normalized
	}
	return strings.Join(strokes, " ")
}

// Overlap reports whether normalized bindings can prevent one another
// from firing. The tray claims each step of a global sequence from the OS.
func Overlap(scope, key, otherScope, otherKey string) bool {
	if scope != otherScope && (scope == Global || otherScope == Global) {
		for _, stroke := range strings.Fields(key) {
			if slices.Contains(strings.Fields(otherKey), stroke) {
				return true
			}
		}
		return false
	}
	if (scope == Panel) != (otherScope == Panel) {
		return false
	}
	if (scope == Stack) != (otherScope == Stack) {
		return false
	}
	return key == otherKey || strings.HasPrefix(key, otherKey+" ") || strings.HasPrefix(otherKey, key+" ")
}

// Validate rejects ambiguous bindings within the main window or the panel.
// Commands in the two separate windows may intentionally share a binding.
func Validate(overrides map[string][]string, panelDefault string) error {
	return validateActions(ActionsForPlatform(), overrides, panelDefault)
}

func validateActions(actions []Action, overrides map[string][]string, panelDefault string) error {
	for id, values := range overrides {
		if !slices.ContainsFunc(actions, func(a Action) bool { return a.ID == id }) || len(values) > 8 {
			return fmt.Errorf("unsupported shortcut action or too many bindings for %q", id)
		}
	}
	holds := make(map[string]string)
	var used []binding
	for _, action := range actions {
		values := Bindings(overrides, action)
		if _, ok := overrides[action.ID]; !ok && action.ID == TogglePanel && panelDefault != "" {
			values = []string{panelDefault}
		}
		for _, value := range values {
			if err := validateBinding(action, value, holds, &used); err != nil {
				return err
			}
		}
	}
	for _, b := range used {
		if b.scope == Global && len(holds) > 0 {
			for stroke := range strings.FieldsSeq(b.key) {
				if id := holds[stroke]; id != "" {
					return fmt.Errorf("%s: shortcut conflicts with a hold for %s", b.id, id)
				}
			}
		}
	}
	return nil
}

type binding struct{ scope, key, id string }

func validateBinding(action Action, value string, holds map[string]string, used *[]binding) error {
	hold, err := ParseHold(value)
	if err != nil {
		return fmt.Errorf("%s: %w", action.ID, err)
	}
	if hold.Key != "" {
		if action.Scope != Global {
			return fmt.Errorf("%s: holds require a global action", action.ID)
		}
		if other := holds[hold.Key]; other != "" {
			return fmt.Errorf("%s: key already has a hold binding for %s", action.ID, other)
		}
		holds[hold.Key] = action.ID
		return nil
	}
	normalized, err := Normalize(value)
	if err != nil {
		return fmt.Errorf("%s: %w", action.ID, err)
	}
	key := Physical(normalized)
	if key == "" || strings.Contains(key, "  ") || strings.HasPrefix(key, " ") || strings.HasSuffix(key, " ") {
		return fmt.Errorf("repeated platform modifier for %s", action.ID)
	}
	for _, other := range *used {
		if other.id != action.ID && Overlap(action.Scope, key, other.scope, other.key) {
			return fmt.Errorf("shortcut %q conflicts with %s", value, other.id)
		}
	}
	*used = append(*used, binding{action.Scope, key, action.ID})
	return nil
}
