package nativekey

import (
	"strconv"

	"golang.org/x/sys/windows"
)

var names = [256]string{
	windows.VK_BACK: "backspace", windows.VK_TAB: "tab", windows.VK_RETURN: "enter",
	windows.VK_ESCAPE: "escape", windows.VK_SPACE: "space", windows.VK_PRIOR: "pageup",
	windows.VK_NEXT: "pagedown", windows.VK_END: "end", windows.VK_HOME: "home",
	windows.VK_LEFT: "arrowleft", windows.VK_UP: "arrowup", windows.VK_RIGHT: "arrowright", windows.VK_DOWN: "arrowdown",
	windows.VK_INSERT: "insert", windows.VK_DELETE: "delete",
	windows.VK_OEM_1: "semicolon", windows.VK_OEM_PLUS: "equal", windows.VK_OEM_COMMA: "comma",
	windows.VK_OEM_MINUS: "minus", windows.VK_OEM_PERIOD: "period", windows.VK_OEM_2: "slash",
	windows.VK_OEM_3: "backquote", windows.VK_OEM_4: "bracketleft", windows.VK_OEM_5: "backslash",
	windows.VK_OEM_6: "bracketright", windows.VK_OEM_7: "quote",
	windows.VK_OEM_102: "backslash", windows.VK_SEPARATOR: "comma",
	windows.VK_DIVIDE: "slash", windows.VK_SUBTRACT: "minus", windows.VK_DECIMAL: "period",
	windows.VK_ADD: "equal", windows.VK_MULTIPLY: "8",
}

func init() {
	for i := range 26 {
		names['A'+i] = string(rune('a' + i))
	}
	for i := range 10 {
		names['0'+i] = strconv.Itoa(i)
		names[windows.VK_NUMPAD0+i] = names['0'+i]
	}
	for i := range 12 {
		names[windows.VK_F1+i] = "f" + strconv.Itoa(i+1)
	}
}

func WindowsName(code uint32) string {
	if code >= 256 {
		return ""
	}
	return names[code]
}

// WindowsCode picks the main keyboard key. The hook also accepts keypad aliases.
func WindowsCode(name string) uintptr {
	if name == "" {
		return 0
	}
	for code, key := range &names {
		if (code < windows.VK_NUMPAD0 || code > windows.VK_DIVIDE) && key == name {
			return uintptr(code)
		}
	}
	return 0
}
