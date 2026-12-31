package desktopkit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type WorkspaceMetrics struct {
	Viewport, Width, Reflow float32
	Overlay, RailHidden     bool
}

func ScaledWidth(width, scale float32) float32 {
	if scale > 0 {
		return width / scale
	}
	return width
}

func (chrome ShellChrome) Measure(width, scale, minimum float32, dockHidden bool) WorkspaceMetrics {
	viewport := ScaledWidth(width, scale)
	dock := max(SidebarOverlayWidth, chrome.ActivityRailWidth+chrome.SidebarWidth+minimum)
	layout := WorkspaceMetrics{Viewport: viewport, Overlay: viewport < dock, RailHidden: viewport < UltraNarrowWidth}
	layout.Width = viewport
	if !layout.RailHidden {
		layout.Width -= chrome.ActivityRailWidth
	}
	if !layout.Overlay && !dockHidden {
		layout.Width -= chrome.SidebarWidth
	}
	layout.Reflow = layout.Width
	if layout.Overlay && !dockHidden {
		layout.Reflow = min(layout.Reflow, dock-chrome.ActivityRailWidth-chrome.SidebarWidth)
	}
	if layout.RailHidden {
		layout.Reflow = min(layout.Reflow, UltraNarrowWidth-chrome.ActivityRailWidth)
	}
	return layout
}

func (k Kit) WithWorkspace(metrics *ui.Signal[WorkspaceMetrics]) Kit {
	k.workspace = metrics
	return k
}

func (k Kit) ReflowWidth(measured float32) float32 {
	if k.workspace == nil {
		return measured
	}
	limit := k.workspace.Get().Reflow
	if measured <= 0 {
		return limit
	}
	return min(limit, measured)
}

func (k Kit) SinglePane() bool {
	if k.workspace != nil {
		return k.workspace.Get().Viewport < SinglePaneWidth
	}
	return ui.Current().Size().Get().Width < SinglePaneWidth
}

type SplitMetrics struct {
	Single, Compact bool
}

func SplitDensity(available, minimum, preferred float32) SplitMetrics {
	return SplitMetrics{Single: available > 0 && available < minimum, Compact: available > 0 && available < preferred}
}

func (metrics ToolbarMetrics) CommandText(label string, essential bool) string {
	if metrics.Narrow || metrics.Compact && !essential {
		return ""
	}
	return label
}

type ToolbarGroup struct {
	overflow func() bool
	controls func()
	focused  string
}

func NewToolbarGroup(overflow func() bool, controls func(*ToolbarGroup)) *ToolbarGroup {
	group := &ToolbarGroup{overflow: overflow}
	group.controls = func() { controls(group) }
	return group
}

func (group *ToolbarGroup) Control(key string, control ui.Element) ui.Element {
	if group.focused == key {
		control.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	return control.Key(key).OnFocus(func(focused bool) {
		if focused {
			group.focused = key
		} else if group.focused == key {
			group.focused = ""
		}
	})
}

func (group *ToolbarGroup) Inline() {
	ui.Show(func() bool { return !group.overflow() }, group.controls)
}

func (group *ToolbarGroup) OverflowRow() {
	ui.Show(group.overflow, func() {
		ui.Row().Key("overflow").Style(style.Wrap(true), style.MinWidth(0), style.Gap(6), style.Padding(8, 16), style.Align(style.Center)).Children(group.controls)
	})
}

type CardGrid struct {
	Basis, Gap float32
}

func (grid CardGrid) Width(columns int) float32 {
	return float32(columns)*grid.Basis + float32(columns-1)*grid.Gap
}

func (grid CardGrid) Columns(width float32) int {
	return max(1, int((width+grid.Gap)/(grid.Basis+grid.Gap)))
}

func (grid CardGrid) Row() ui.Element {
	return ui.Row().Style(style.Wrap(true), style.Gap(grid.Gap), style.Align(style.Stretch), style.MinWidth(0))
}

func (grid CardGrid) Cell() style.Attr {
	return style.Of(style.Basis(grid.Basis), style.Grow(1), style.Shrink(1), style.MinWidth(0))
}
