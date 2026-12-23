package desktopkeys

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	PanelPaste           = "quickPanel.paste"
	PanelPlain           = "quickPanel.pastePlain"
	PanelKeep            = "quickPanel.pasteKeepOpen"
	PanelCopy            = "quickPanel.copy"
	PanelPasteEmpty      = "quickPanel.pasteEmpty"
	PanelPlainEmpty      = "quickPanel.pastePlainEmpty"
	PanelDelete          = "quickPanel.delete"
	PanelOpen            = "quickPanel.open"
	PanelMain            = "quickPanel.main"
	PanelSettings        = "quickPanel.settings"
	PanelDismiss         = "quickPanel.dismiss"
	PanelEscape          = "quickPanel.escape"
	PanelTab             = "quickPanel.tab"
	PanelReverseTab      = "quickPanel.reverseTab"
	PanelPrevious        = "quickPanel.previous"
	PanelNext            = "quickPanel.next"
	PanelPageUp          = "quickPanel.pageUp"
	PanelPageDown        = "quickPanel.pageDown"
	PanelFirst           = "quickPanel.first"
	PanelLast            = "quickPanel.last"
	PanelLeft            = "quickPanel.left"
	PanelRight           = "quickPanel.right"
	PanelBackspace       = "quickPanel.removeFilter"
	PanelPreview         = "quickPanel.preview"
	PanelActualSize      = "quickPanel.actualSize"
	PanelScrollUp        = "quickPanel.scrollUp"
	PanelScrollDown      = "quickPanel.scrollDown"
	PanelPreviewPageUp   = "quickPanel.previewPageUp"
	PanelPreviewPageDown = "quickPanel.previewPageDown"
	PanelSelect          = "quickPanel.select"
	PanelExtendUp        = "quickPanel.extendUp"
	PanelExtendDown      = "quickPanel.extendDown"
	PanelSeparator       = "quickPanel.separator"
)

// PanelResult identifies a visible slot, independent of the current grid page.
func PanelResult(index int, plain bool) string {
	if plain {
		return "quickPanel.plainResult" + strconv.Itoa(index+1)
	}
	return "quickPanel.result" + strconv.Itoa(index+1)
}

func panelActions(goos string) []Action {
	plain := []string{"shift+enter"}
	remove := []string{"mod+shift+backspace"}
	if goos == "linux" {
		plain = append(plain, "alt+enter")
		remove = append(remove, "alt+backspace")
	}
	actions := []Action{
		{PanelPaste, Panel, "粘贴或确认", []string{"enter"}},
		{PanelPlain, Panel, "纯文本粘贴（多选时启动悬浮）", plain},
		{PanelKeep, Panel, "粘贴并保持面板", []string{"mod+enter", "mod+shift+enter"}},
		{PanelCopy, Panel, "复制到剪贴板", []string{"mod+c"}},
		{PanelPasteEmpty, Panel, "搜索为空时粘贴", []string{"mod+v"}},
		{PanelPlainEmpty, Panel, "搜索为空时纯文本粘贴", []string{"mod+shift+v"}},
		{PanelDelete, Panel, "删除", remove},
		{PanelOpen, Panel, "打开链接或文件", []string{"mod+o"}},
		{PanelMain, Panel, "打开主窗口", []string{"mod+shift+o"}},
		{PanelSettings, Panel, "设置…", []string{"mod+comma"}},
		{PanelDismiss, Panel, "关闭快捷面板", []string{"mod+q"}},
		{PanelEscape, Panel, "返回或关闭快捷面板", []string{"escape"}},
		{PanelTab, Panel, "接受建议或切换类型", []string{"tab"}},
		{PanelReverseTab, Panel, "上一条建议或上一类型", []string{"shift+tab"}},
		{PanelBackspace, Panel, "移除最后一个筛选条件", []string{"backspace"}},
		{PanelPrevious, Panel, "上一项", []string{"arrowup", "ctrl+p"}},
		{PanelNext, Panel, "下一项", []string{"arrowdown", "ctrl+n"}},
		{PanelPageUp, Panel, "向上翻页", []string{"pageup"}},
		{PanelPageDown, Panel, "向下翻页", []string{"pagedown"}},
		{PanelFirst, Panel, "第一项", []string{"home", "alt+home", "mod+home"}},
		{PanelLast, Panel, "最后一项", []string{"end", "alt+end", "mod+end"}},
		{PanelLeft, Panel, "向左移动或返回上级菜单", []string{"arrowleft", "alt+arrowleft"}},
		{PanelRight, Panel, "向右移动或打开子菜单", []string{"arrowright", "alt+arrowright"}},
		{PanelPreview, Panel, "显示或隐藏预览", []string{"ctrl+space", "alt+space"}},
		{PanelActualSize, Panel, "切换图片原始大小", []string{"mod+0", "alt+0"}},
		{PanelScrollUp, Panel, "向上滚动预览", []string{"alt+arrowup"}},
		{PanelScrollDown, Panel, "向下滚动预览", []string{"alt+arrowdown"}},
		{PanelPreviewPageUp, Panel, "预览向上翻页", []string{"shift+pageup"}},
		{PanelPreviewPageDown, Panel, "预览向下翻页", []string{"shift+pagedown"}},
		{PanelSelect, Panel, "选中或取消选中当前项", []string{"space", "shift+space"}},
		{PanelExtendUp, Panel, "向上扩展选择", []string{"shift+arrowup"}},
		{PanelExtendDown, Panel, "向下扩展选择", []string{"shift+arrowdown"}},
		{PanelSeparator, Panel, "切换合并分隔符", []string{"alt+s"}},
	}
	for i := range 9 {
		actions = append(actions, Action{PanelResult(i, false), Panel, "粘贴或选择第 %d 项", []string{"mod+" + strconv.Itoa(i+1)}})
	}
	for i := range 10 {
		var keys []string
		digit := strconv.Itoa((i + 1) % 10)
		if i < 9 {
			keys = []string{"mod+shift+" + digit}
		}
		if goos == "linux" {
			keys = append(keys, "ctrl+alt+"+digit)
		}
		if len(keys) > 0 {
			actions = append(actions, Action{PanelResult(i, true), Panel, "纯文本粘贴第 %d 项", keys})
		}
	}
	return actions
}

// ResolvePanelDefaults keeps saved global and panel shortcuts usable when a
// previously hard-coded binding becomes a default. Never persist the derived
// entries. The editor checks new assignments against the currently visible keys.
func ResolvePanelDefaults(overrides map[string][]string) map[string][]string {
	if len(overrides) == 0 {
		return overrides
	}
	claimed := make(map[string]bool)
	actions := ActionsForPlatform()
	for i, a := range actions {
		if a.ID == PanelPaste {
			actions = actions[i:]
			break
		}
		if a.Scope != Panel && a.Scope != Global {
			continue
		}
		for _, key := range overrides[a.ID] {
			normalized, err := Normalize(key)
			if err != nil {
				continue
			}
			for j, step := range strings.Fields(Physical(normalized)) {
				if j == 0 || a.Scope == Global {
					claimed[step] = true
				}
			}
		}
	}
	if len(claimed) == 0 {
		return overrides
	}
	var resolved map[string][]string
	for _, a := range actions {
		if _, set := overrides[a.ID]; set {
			continue
		}
		used := func(key string) bool { return claimed[Physical(key)] }
		if slices.ContainsFunc(a.Defaults, used) {
			if resolved == nil {
				resolved = maps.Clone(overrides)
			}
			resolved[a.ID] = slices.DeleteFunc(slices.Clone(a.Defaults), used)
		}
	}
	if resolved != nil {
		return resolved
	}
	return overrides
}
