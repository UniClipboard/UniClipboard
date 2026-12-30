package desktopkit

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type layTokens struct {
	Window     style.Color // window background behind panes
	View       style.Color // list/content background
	Card       style.Color // raised group / card fill
	CardStroke style.Color // hairline around cards
	Border     style.Color // dividers
	Shade      style.Color // quiet fill (tiles, badges, hover)
	Hover      style.Color
	Fg         style.Color
	Fg2        style.Color
	Fg3        style.Color
	Accent     style.Color
	Code       style.Color // dark code card
	Header     style.Color // toolbar band
	Detail     style.Color // detail pane background
}

func (k Kit) layTok() layTokens {
	canvas := k.workspaceCanvas()
	return layTokens{
		Window: canvas, View: canvas, Card: k.CardSurface(),
		CardStroke: k.Color("separator-border"), Border: k.Color("separator-border"), Shade: k.Color("background-tertiary-default"),
		Hover: k.Color("background-secondary-hover"), Fg: k.Color("text-primary"), Fg2: k.Color("text-secondary"), Fg3: k.Color("text-tertiary"),
		Accent: k.Color("accent-500"), Code: k.Color("accent-950"), Header: k.Color("background-secondary-default"), Detail: canvas,
	}
}

// layStatusColor is the colour of a status dot / status text.
func (k Kit) layStatusColor(t StatusTone) style.Color {
	switch t {
	case StatusPositive:
		return k.Color("notification-success-foreground")
	case StatusInfo:
		return k.Color("accent-500")
	case StatusWarning:

		return k.Color("status-yellow-text")
	case StatusCritical:
		return k.Color("text-error-primary")
	}
	return k.layTok().Fg3
}

// layRadius is the corner radius of cards and groups.
func (k Kit) layRadius() float32 {
	return 12
}

// SidebarOverlayWidth is the scaled window width below which the sidebar
// collapses by default and switches to an overlay drawer so list/detail panes
// and the toolbar retain comfortable width.
const SidebarOverlayWidth = 900

// SinglePaneWidth is the window width below which a SplitView with DetailOpen shows the list
// and the detail one at a time (the list, or the detail with a back button).
const SinglePaneWidth = 760

// Toolbar responsive width thresholds (evaluated against effective toolbar content
// width excluding host window chrome and docked sidebar).
const (
	ToolbarCompactWidth     = 600
	ToolbarNarrowWidth      = 480
	ToolbarUltraNarrowWidth = 360
)

// ToolbarMetrics describes the responsive density tier of a SplitView toolbar for the
// current viewport, content scale, docked sidebar width, and host caption chrome.
type ToolbarMetrics struct {
	AvailWidth  float32
	Compact     bool
	Narrow      bool
	UltraNarrow bool
}

func (metrics ToolbarMetrics) Fits(extra float32) bool {
	return metrics.AvailWidth >= ToolbarCompactWidth+extra
}

func HostControlWidth(controls func(), width float32) float32 {
	if controls == nil {
		return 0
	}
	if width <= 0 {
		return 144
	}
	return width
}

// ToolbarLayout computes deterministic toolbar width metrics shared by SplitView and its callers.
func ToolbarLayout(c *ui.Context, contentScale, sidebarWidth float32, hasHostTrailing bool) ToolbarMetrics {
	hostTrailingW := float32(0)
	if hasHostTrailing {
		hostTrailingW = 144
	}
	return ToolbarLayoutWithHost(c, contentScale, sidebarWidth, 0, hostTrailingW)
}

// ToolbarLayoutWithHost computes toolbar width metrics accounting for leading and trailing host window controls.
func ToolbarLayoutWithHost(c *ui.Context, contentScale, sidebarWidth, hostLeadingW, hostTrailingW float32) ToolbarMetrics {
	w := ScaledWidth(c.Size().Get().Width, contentScale)
	caption := c.TitleBar().Get()
	integratedCaption := runtime.GOOS == "darwin" && caption.Left > 0
	contentW := max(0, w-sidebarWidth)
	padLeft := DefaultShellChrome().ToolbarPadLeft
	padRight := float32(16)
	if integratedCaption {
		padLeft = max(16, caption.Left+48-sidebarWidth)
	} else if hostLeadingW > 0 {
		padLeft = 8
	}
	if hostTrailingW > 0 {
		padRight = 8
	}
	avail := max(0, contentW-padLeft-padRight-hostLeadingW-hostTrailingW)
	return ToolbarDensity(avail)
}

func ToolbarDensity(avail float32) ToolbarMetrics {
	return ToolbarMetrics{
		AvailWidth:  avail,
		Compact:     avail < ToolbarCompactWidth,
		Narrow:      avail < ToolbarNarrowWidth,
		UltraNarrow: avail < ToolbarUltraNarrowWidth,
	}
}

type SplitViewProps struct {
	// ContentScale converts the physical view width to the scaled layout width.
	// Zero preserves unscaled layout.
	ContentScale float32
	// Title of the content at the leading end of the toolbar band; Subtitle is secondary
	// text after it, e.g. the item count. ToolbarLabel sets the accessible label of
	// the toolbar itself (defaults to Title when empty).
	Title, Subtitle, ToolbarLabel string
	ReadSubtitle                  func() string
	ReadTitle                     func() string
	// SubtitleMuted softly dims Subtitle during a slow foreground refresh instead of
	// blanking it out and causing header flicker.
	SubtitleMuted     bool
	ReadSubtitleMuted func() bool
	// ToolbarLoading draws a subtle 2-DIP indeterminate progress hairline along the
	// bottom edge of the toolbar while a slow query is in flight.
	ToolbarLoading     bool
	ReadToolbarLoading func() bool
	// TitleLeading holds navigation controls immediately before the heading.
	TitleLeading func()
	// EnterWorkspace starts a paint-only transition on page changes.
	EnterWorkspace bool
	// ActivityRail renders a persistent leading workspace rail below a full-width
	// unified top chrome bar (Solution A). When non-nil, the toolbar spans the entire
	// window width so macOS traffic lights never cross a vertical divider, and the
	// ActivityRail + contextual Sidebar start cleanly below the top bar.
	ActivityRail       func()
	ActivityRailWidth  float32
	ActivityRailHidden bool
	// WorkspaceCornerRadius overrides the top-left inner corner radius of the
	// workspace container nested inside the unified top bar + ActivityRail frame.
	// Zero falls back to DefaultWorkspaceCornerRadius(runtime.GOOS).
	WorkspaceCornerRadius float32
	// Sidebar is drawn on the sidebar window region. Leave nil for a window without one.
	Sidebar func()
	// SidebarWidth overrides the default sidebar width (ShellChrome.StandaloneSidebarWidth
	// standalone, or ShellChrome.SidebarWidth when paired with ActivityRail).
	SidebarWidth float32
	// SidebarHeader holds navigation in the top band above the sidebar body.
	// With leading host controls, it uses the adjacent content toolbar.
	SidebarHeader func()
	// SidebarHidden reads the sidebar state. Nil keeps the sidebar visible and omits the toggle.
	SidebarHidden   func() bool
	OnSidebarHidden func(bool)
	// SidebarOverlay shows the expanded sidebar over the content, without taking column width.
	SidebarOverlay bool
	// SidebarToggleLabel names the action the toggle performs now ("Hide sidebar" ...);
	// SidebarToggleHint is a display-only shortcut hint appended to its tooltip.
	SidebarToggleLabel, SidebarToggleHint string
	// SidebarBadge draws a corner status dot on the sidebar toggle when the sidebar is hidden.
	SidebarBadge func() *StatusTone
	Search       func()
	// SearchCentered places Search in the centered omnibar slot of the unified toolbar
	// between the leading heading and trailing controls (U1 unified search+filter bar).
	SearchCentered bool
	// SearchTakeover expands Search across the narrow toolbar band while keeping host
	// caption controls pinned at the trailing edge.
	SearchTakeover     bool
	ReadSearchTakeover func() bool
	// SearchCloseLabel names the collapse button shown beside Search during SearchTakeover.
	SearchCloseLabel string
	// OnSearchClose is invoked when the SearchTakeover collapse button is clicked.
	OnSearchClose func()
	// ToolbarLeading holds controls just before the trailing commands, e.g. the list / grid switch.
	ToolbarLeading func()
	// Toolbar holds controls at the trailing end of the toolbar band, after the search field.
	Toolbar func()
	// ToolbarTrailing holds host-supplied controls after application commands.
	ToolbarTrailing func()
	// ToolbarLeadingControls holds host-supplied controls at the leading edge
	// of the top bar (for Linux layouts placing window buttons on the left).
	ToolbarLeadingControls func()
	// HostLeadingWidth and HostTrailingWidth supply exact host control clearances.
	HostLeadingWidth, HostTrailingWidth float32
	// DetailOpen is the explicit detail navigation: below SinglePaneWidth the list and the
	// detail share one pane and a back button (labelled BackLabel) closes the detail. Pass the
	// same reader to the Panes. Nil disables the adaptive behaviour.
	DetailOpen   func() bool
	BackLabel    string
	OnDetailBack func()
	// Drawer renders a full-height global inspector drawer anchored to the trailing window
	// edge (covering the titlebar region cleanly without reflowing the body).
	// Set DrawerInset > 0 (e.g. 8) for a floating inset full-height card (D1-b).
	Drawer       func()
	DrawerOpen   func() bool
	DrawerLabel  string
	DrawerWidth  float32
	DrawerInset  float32
	DrawerRadius float32
}

// TitleBarHeight returns the exact height of the SplitView's top band so a full-height
// global drawer can align its own top bar seam with the main window toolbar.
func (k Kit) TitleBarHeight() float32 {
	return splitTitleBarHeight(k.ShellChrome(), ui.Current().TitleBar().Get())
}

func splitTitleBarHeight(chrome ShellChrome, caption ui.TitleBar) float32 {
	h := chrome.TitleBarHeight
	if runtime.GOOS == "darwin" && caption.Left > 0 {
		h = max(h, caption.Height)
	}
	return h
}

// SplitView is the adaptive window layout for the sidebar, toolbar and workspace.
type splitToolbarMode struct {
	docked, integrated, takeover, drawer, detail bool
	compact, narrow                              bool
}

// splitLayout shares window measurements and animation state across the
// toolbar, sidebar, and workspace mounted by one SplitView.
type splitLayout struct {
	kit     Kit
	props   SplitViewProps
	tokens  layTokens
	context *ui.Context
	body    func()

	unifiedTop                                   bool
	dockedWidth, overlayProgress, drawerProgress func() float32
	trailingOpacity                              style.Attr
	heading, sidebar, panes                      *ui.Animated
}

func (k Kit) SplitView(p SplitViewProps, body func()) ui.Element {
	layout := &splitLayout{
		kit: k, props: p, tokens: k.layTok(), context: ui.Current(), body: body,
		unifiedTop: p.ActivityRail != nil,
	}
	rootBg := func() style.Color {
		if layout.railFrame() {
			return k.activityRailSurface()
		}
		return layout.tokens.Window
	}
	root := ui.Column().Style(style.Grow(1), style.MinHeight(0), style.AlignSelf(style.Stretch), style.Overflow(style.Clip), style.Background(rootBg), style.Align(style.Stretch))
	layout.startEntry()
	layout.startAnimations()
	root.Children(layout.render)
	return root
}

func (l *splitLayout) railFrame() bool {
	if l.unifiedTop && l.kit.workspace != nil {
		return !l.kit.workspace.Get().RailHidden
	}
	return l.unifiedTop && !l.props.ActivityRailHidden
}

func (l *splitLayout) sidebarOverlay() bool {
	if l.props.Sidebar == nil {
		return false
	}
	if l.unifiedTop && l.kit.workspace != nil {
		return l.kit.workspace.Get().Overlay
	}
	return l.props.SidebarOverlay
}

func (l *splitLayout) preferredSidebarWidth() float32 {
	chrome := l.kit.ShellChrome()
	switch p := l.props; {
	case p.Sidebar == nil:
		return 0
	case p.SidebarWidth > 0:
		return p.SidebarWidth
	case l.unifiedTop && !l.railFrame():
		return chrome.UltraNarrowDrawerWidth
	case l.unifiedTop:
		return chrome.SidebarWidth
	default:
		return chrome.StandaloneSidebarWidth
	}
}

func (l *splitLayout) title() string {
	if l.props.ReadTitle != nil {
		return l.props.ReadTitle()
	}
	return l.props.Title
}

func (l *splitLayout) caption() ui.TitleBar { return l.context.TitleBar().Get() }
func (l *splitLayout) band() float32        { return splitTitleBarHeight(l.kit.ShellChrome(), l.caption()) }
func (l *splitLayout) integrated() bool     { return runtime.GOOS == "darwin" && l.caption().Left > 0 }

func (l *splitLayout) windowWidth() float32 {
	return ScaledWidth(l.context.Size().Get().Width, l.props.ContentScale)
}

func (l *splitLayout) sidebarHidden() bool {
	return l.props.SidebarHidden != nil && l.props.SidebarHidden()
}

func (l *splitLayout) setSidebarHidden(next bool) {
	if l.props.OnSidebarHidden != nil {
		l.props.OnSidebarHidden(next)
	}
}

func (l *splitLayout) targetSidebarWidth() float32 {
	if l.sidebarHidden() || l.sidebarOverlay() {
		return 0
	}
	return l.preferredSidebarWidth()
}

func (l *splitLayout) dockedLeading() bool {
	p := l.props
	return !l.unifiedTop && p.ToolbarLeadingControls != nil && !l.integrated() && p.Sidebar != nil && !l.sidebarHidden() && !l.sidebarOverlay()
}

func (l *splitLayout) overlayOpen() bool    { return l.sidebarOverlay() && !l.sidebarHidden() }
func (l *splitLayout) overlayHidden() bool  { return !l.overlayOpen() }
func (l *splitLayout) overlayVisible() bool { return l.overlayOpen() || l.overlayProgress() > 0.001 }

func (l *splitLayout) drawerOpen() bool {
	p := l.props
	return p.Drawer != nil && p.DrawerOpen != nil && p.DrawerOpen()
}

func (l *splitLayout) drawerHidden() bool  { return !l.drawerOpen() }
func (l *splitLayout) drawerVisible() bool { return l.drawerOpen() || l.drawerProgress() > 0.001 }

func (l *splitLayout) startAnimations() {
	l.dockedWidth = l.targetSidebarWidth
	l.overlayProgress = func() float32 { return 0 }
	if l.props.Sidebar != nil && l.props.SidebarHidden != nil {
		width := ui.NewAnimated(ui.Untrack(l.targetSidebarWidth), ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.EaseOut})
		l.dockedWidth = func() float32 { return max(0, width.Get()) }
		pos := ui.NewAnimated(openFraction(ui.Untrack(l.overlayOpen)), ui.Animation{})
		type target struct{ overlay, hidden bool }
		ui.Watch(func() target { return target{l.sidebarOverlay(), l.sidebarHidden()} }, func(next, prev target) {
			if next.overlay != prev.overlay {
				width.Jump(l.targetSidebarWidth())
				pos.Jump(openFraction(l.overlayOpen()))
				return
			}
			if !next.overlay {
				width.Set(l.targetSidebarWidth())
				return
			}
			open := !next.hidden
			animation := ui.Animation{Duration: 210 * time.Millisecond, Ease: easeDrawerSlide}
			switch {
			case l.unifiedTop && open:
				animation = ui.Animation{Duration: 230 * time.Millisecond, Ease: easeOverlayIn}
			case l.unifiedTop:
				animation = ui.Animation{Duration: 170 * time.Millisecond, Ease: easeOverlayOut}
			case open:
				animation.Duration = 280 * time.Millisecond
			}
			pos.Animate(openFraction(open), animation)
		})
		l.overlayProgress = pos.Get
	} else if l.props.Sidebar != nil {
		l.overlayProgress = func() float32 { return openFraction(l.overlayOpen()) }
	}
	l.drawerProgress = func() float32 { return 0 }
	if l.props.Drawer != nil {
		pos := ui.NewAnimated(openFraction(ui.Untrack(l.drawerOpen)), ui.Animation{})
		ui.Watch(l.drawerOpen, func(open, _ bool) {
			duration := 210 * time.Millisecond
			if open {
				duration = 280 * time.Millisecond
			}
			pos.Animate(openFraction(open), ui.Animation{Duration: duration, Ease: easeDrawerSlide})
		})
		l.drawerProgress = pos.Get
	}
	l.trailingOpacity = ui.LiveOpacity(func() float32 { return entryOpacity(l.heading) * max(0, 1-l.drawerProgress()*1.4) })
}

func (l *splitLayout) render() {
	if l.unifiedTop {
		l.renderToolbar()
	}
	ui.Row().Key("split-body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(l.renderWorkspace)
	if l.props.Sidebar != nil {
		ui.Show(func() bool { return !l.railFrame() && l.overlayVisible() }, func() {
			if l.unifiedTop {
				l.renderOverlayClip()
			} else {
				l.renderOverlayScrim(0)
				l.renderOverlaySidebar()
			}
		})
	}
	if !l.unifiedTop && l.props.Sidebar != nil {
		ui.Show(l.integrated, l.renderNativeToggle)
	}
	if l.props.Drawer != nil {
		ui.Show(l.drawerVisible, l.renderDrawer)
	}
}

func (l *splitLayout) renderOverlayScrim(alpha float32) {
	ui.Show(l.overlayOpen, func() {
		ui.ButtonBase().Key("split-scrim").
			Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Background(func() style.Color { return style.RGBA(0, 0, 0, alpha*l.overlayProgress()) }), style.ZIndex(20)).
			Label(l.props.SidebarToggleLabel).TabStop(false).OnClick(func() { l.setSidebarHidden(true) })
		ui.Shortcut(0, ui.KeyEscape, func() { l.setSidebarHidden(true) })
	})
}

func (l *splitLayout) renderOverlaySidebar() {
	l.renderSidebar(l.preferredSidebarWidth, true)
}

func (l *splitLayout) renderOverlayClip() {
	alpha := float32(0.06)
	if l.kit.Dark {
		alpha = 0.16
	}
	ui.Box().Key("split-overlay-clip").
		Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Overflow(style.Clip), style.ZIndex(20)).
		PassThrough(l.overlayHidden).Children(func() {
		l.renderOverlayScrim(alpha)
		l.renderOverlaySidebar()
	})
}

func (l *splitLayout) renderSidebar(width func() float32, overlayPanel bool) {
	p, k, t := l.props, l.kit, l.tokens
	if p.Sidebar == nil {
		return
	}
	s := k.Surface(RegionSidebar).Style(style.Width(width), style.Align(style.Stretch), style.NoShrink(true), style.MinHeight(0))
	s.Style(style.Overflow(style.Clip))
	if overlayPanel {
		s.Role(ui.RoleDialog).Label("Sidebar")
	}
	inset := style.BoxShadow{X: -1, Color: t.Border, Inset: true}
	if overlayPanel {
		s.Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.ZIndex(21),
			style.Background(k.Color("background-secondary-default")))
		shadow := k.Color("drawer-shadow-edge")
		if l.unifiedTop {
			// The crisp-edge overlay slides horizontally without scaling the workspace.
			s.Style(ui.LivePose(func() style.Transform {
				return style.Transform{X: -l.preferredSidebarWidth() * (1 - l.overlayProgress())}
			}), style.Shadow(func() []style.BoxShadow {
				return []style.BoxShadow{{X: 12, Blur: 30, Color: shadow.Alpha(l.overlayProgress())}, inset}
			}))
		} else {
			s.Style(drawerPose(l.overlayProgress, -120),
				style.Shadow(func() []style.BoxShadow {
					return []style.BoxShadow{{X: 12, Blur: 32, Color: shadow.Alpha(l.overlayProgress())}, inset}
				}), ui.LiveOpacity(l.overlayProgress))
		}
		s.IgnoreInput(l.overlayHidden).AccessHidden(l.overlayHidden)
	} else {
		s.Style(style.Shadow(inset)).IgnoreInput(l.sidebarHidden)
	}

	s.Children(func() {
		// Only the outer viewport changes width. Padding belongs to this
		// fixed-width inner body: padding on the viewport would impose a
		body := ui.Column().Key("split-sidebar-body").Style(style.Width(l.preferredSidebarWidth), style.MinWidth(l.preferredSidebarWidth), style.Grow(1), style.MinHeight(0)).AccessHidden(l.sidebarHidden)
		if l.unifiedTop {
			body.Children(func() { l.renderRailSidebar(overlayPanel) })
			return
		}
		body.Style(style.Padding(0, 0, 8, 8), style.PaddingTop(func() float32 {
			if l.integrated() || l.dockedLeading() || p.SidebarHeader != nil {
				return 0
			}
			return 8
		}))
		body.Children(func() {
			ui.DynamicOn(func() uint8 {
				switch {
				case l.integrated() || (!l.dockedLeading() && p.SidebarHeader != nil):
					return 1
				case l.dockedLeading():
					return 2
				default:
					return 0
				}
			}, l.renderClassicSidebarCaption)
			p.Sidebar()
		})

	})
}

func (l *splitLayout) renderRailSidebar(overlayPanel bool) {
	p, k, t := l.props, l.kit, l.tokens
	if overlayPanel && !l.railFrame() {
		// Full-height ultra-narrow merged drawer header: traffic-light clearance,
		// workspace title, and right-aligned collapse toggle.
		hdrPadLeft := func() float32 {
			if l.integrated() {
				return l.caption().Left + 10
			}
			return 14
		}
		ui.Row().Key("ultra-drawer-header").Style(style.Height(l.band), style.NoShrink(true), style.Padding(0, 10, 0, 0), style.PaddingLeft(hdrPadLeft), style.Align(style.Center), style.Gap(8), style.Background(k.Color("background-secondary-default")), style.Shadow(style.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: t.Border, Inset: true})).DragWindow().Children(func() {
			title := func(text string) {
				k.Text(text, TextProps{Role: RoleHeadline, Emphasized: true, Truncate: true}).Style(style.MinWidth(0), style.Shrink(1))
			}
			if p.ReadTitle != nil {
				ui.DynamicOn(l.title, title)
			} else {
				title(p.Title)
			}
			ui.Box().Key("usp").Style(style.Grow(1), style.MinWidth(4))
			l.renderToggle()
		})
	}
	if p.SidebarHeader != nil {
		// Full-bleed header (e.g. ultra-narrow merged workspace strip).
		p.SidebarHeader()
	}
	fadeEntry(ui.Column().Key("split-sidebar-inner"), l.sidebar).Style(style.Grow(1), style.MinHeight(0), style.Padding(8, 0, 8, 8), style.Align(style.Stretch)).Children(p.Sidebar)
}

func (l *splitLayout) renderClassicSidebarCaption(mode uint8) {
	p := l.props
	switch mode {
	case 1:
		bar := ui.Row().Key("split-sidebar-caption").
			Style(style.Height(l.band), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).DragWindow()
		if p.SidebarHeader != nil {
			bar.Style(style.Dynamic(func() style.Attr {
				if l.integrated() {
					return style.Padding(0, 44, 0, l.caption().Left)
				}
				return style.Padding(0)
			})).Children(p.SidebarHeader)
		}
	case 2:
		ui.Row().Key("split-sidebar-caption").
			Style(style.Height(l.band), style.Padding(0, 12), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).
			DragWindow().Children(func() {
			p.ToolbarLeadingControls()
			ui.Spacer()
			l.renderToggle()
		})
	}
}

func (l *splitLayout) renderToggle() {
	p, k := l.props, l.kit
	if p.SidebarHidden == nil || p.SidebarToggleLabel == "" {
		return
	}
	tip := p.SidebarToggleLabel
	if p.SidebarToggleHint != "" {
		tip += " (" + p.SidebarToggleHint + ")"
	}
	b := ui.ButtonBase().Key("split-toggle").Label(p.SidebarToggleLabel).Tooltip(tip).
		Style(style.Width(28), style.Height(28), style.Radius(7), style.Justify(style.Center), style.Align(style.Center)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	b.Style(
		style.TextColor(k.Color("foreground-icon-secondary")),
		style.Hover(style.Background(k.Color("background-secondary-hover")), style.TextColor(k.Color("foreground-icon-primary"))),
		style.Pressed(style.Background(k.Color("background-tertiary-default")), style.TextColor(k.Color("foreground-icon-primary"))),
	).Children(func() { k.Icon(IconSidebar, 16).AccessHidden(true) })
	if p.SidebarBadge != nil {
		type badge struct {
			tone    StatusTone
			visible bool
		}
		var current badge
		ui.Watch(func() badge {
			if l.sidebarHidden() {
				if tone := p.SidebarBadge(); tone != nil {
					return badge{*tone, true}
				}
			}
			return badge{}
		}, func(next, _ badge) {
			current = next
			b.Repaint()
		})
		b.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			if current.visible {
				pt.Fill(ui.Rect{X: rc.X + rc.W - 8, Y: rc.Y + 3, W: 6.5, H: 6.5}, k.layStatusColor(current.tone), 3.25)
			}
		})
	}
	b.OnClick(func() { l.setSidebarHidden(!l.sidebarHidden()) })
}

// Keep half the compact gap clear while search slides in beside its close button.
const compactToolbarGap = 6

func (l *splitLayout) renderToolbar() {
	p, k, t := l.props, l.kit, l.tokens
	hostTrailingW := HostControlWidth(p.ToolbarTrailing, p.HostTrailingWidth)
	tm := ui.NewMemo(func() splitToolbarMode { return l.measureToolbar(hostTrailingW) })
	padRight := float32(16)
	if p.ToolbarTrailing != nil {
		padRight = 8
	}
	padLeft := func() float32 {
		mode := tm.Get()
		switch {
		case l.unifiedTop && mode.integrated:
			// Native traffic lights sit before the locked sidebar toggle.
			return l.caption().Left + 12
		case !l.unifiedTop && mode.integrated:
			return max(16, l.caption().Left+48-l.dockedWidth())
		case !mode.docked && p.ToolbarLeadingControls != nil:
			return 8
		case mode.takeover:
			return 12
		default:
			return l.kit.ShellChrome().ToolbarPadLeft
		}
	}
	gap := func() float32 {
		if tm.Get().compact {
			return compactToolbarGap
		}
		return 8
	}

	toolbarLabel := l.title
	if p.ToolbarLabel != "" {
		toolbarLabel = func() string { return p.ToolbarLabel }
	}
	bar := ui.Row().Key("split-toolbar").Style(style.Height(l.band), style.Gap(gap), style.Align(style.Center)).Role(ui.RoleToolbar).
		Label(toolbarLabel)
	barBg := t.View
	if l.unifiedTop {
		// Solution A: unified top bar shares the ActivityRail chrome surface
		// so top bar + left rail read as one cohesive outer frame.
		barBg = k.activityRailSurface()
	}
	bar.Style(style.Padding(0, padRight, 0, 0), style.PaddingLeft(padLeft)).Style(style.Background(barBg))
	bar.Style(style.Dynamic(func() style.Attr {
		if l.railFrame() {
			return style.Of()
		}
		return style.Shadow(style.BoxShadow{Y: -1, Color: t.Border, Inset: true})
	}))
	bar.DragWindow()
	bar.Children(func() {
		ui.DynamicOn(tm.Get, l.renderToolbarContents)
		if p.ToolbarTrailing != nil {
			ui.Box().Key("split-host-sep").Style(style.Width(1), style.Height(16), style.Background(k.Color("separator-border")), style.NoShrink(true)).AccessHidden(true)
			ui.Row().Key("split-host-controls").Style(style.NoShrink(true), style.Align(style.Center)).Children(p.ToolbarTrailing)
		}
		if p.ReadToolbarLoading == nil {
			k.TopHairlineProgress(p.ToolbarLoading)
		} else {
			ui.Show(p.ReadToolbarLoading, func() { k.TopHairlineProgress(true) })
		}

	})
}

func (l *splitLayout) renderToolbarContents(mode splitToolbarMode) {
	p, k := l.props, l.kit
	if !mode.docked && p.ToolbarLeadingControls != nil {
		ui.Row().Key("split-host-leading-controls").Style(style.NoShrink(true), style.Align(style.Center)).Children(p.ToolbarLeadingControls)
		ui.Box().Key("split-host-leading-sep").Style(style.Width(1), style.Height(16), style.Background(k.Color("separator-border")), style.NoShrink(true)).AccessHidden(true)
	}
	if mode.takeover {
		// Narrow Search Takeover: let the unified omnibar claim the toolbar band
		// while host window controls remain pinned at the trailing edge.
		sc := ui.Row().Key("split-search").Style(style.Grow(1), style.MinWidth(0), style.MaxWidth(456), style.Shrink(1), style.Align(style.Center))
		tp := ui.NewAnimated(0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
		tp.Set(1)
		sc.Style(ui.LiveOpacity(func() float32 { return 0.55 + 0.45*tp.Get() }),
			ui.LivePose(func() style.Transform { return style.Transform{X: (compactToolbarGap / 2) * (1 - tp.Get())} }))

		sc.Children(p.Search)
		closeLabel := p.SearchCloseLabel
		if closeLabel == "" {
			closeLabel = "Close search"
		}
		closeBtn := k.ToolbarIconButton(ToolbarIconButtonProps{
			Icon:    IconDismiss,
			Label:   closeLabel,
			Tooltip: closeLabel + " (Esc)",
		}).KeepFocus()
		closeBtn.OnClick(p.OnSearchClose)
		return
	}

	l.renderToolbarTitleControls(mode)
	l.renderToolbarHeading(mode)
	if p.SearchCentered && p.Search != nil {
		renderCenteredToolbarSearch(p, mode, l.trailingOpacity)
		return
	}
	renderTrailingToolbarSearch(p, mode.drawer, l.trailingOpacity, func() { renderSplitToolbarControls(p) })
}

func (l *splitLayout) measureToolbar(hostTrailingW float32) splitToolbarMode {
	p := l.props
	docked := l.dockedLeading()
	hostLeadingW := HostControlWidth(p.ToolbarLeadingControls, p.HostLeadingWidth)
	if docked {
		hostLeadingW = 0
	}
	toolbarSidebarW := l.targetSidebarWidth()
	if l.unifiedTop {
		toolbarSidebarW = 0
	}
	tm := ToolbarLayoutWithHost(l.context, p.ContentScale, toolbarSidebarW, hostLeadingW, hostTrailingW)
	drawer := l.drawerOpen()
	takeover := p.SearchTakeover
	if p.ReadSearchTakeover != nil {
		takeover = p.ReadSearchTakeover()
	}
	return splitToolbarMode{
		docked: docked, integrated: l.integrated(), drawer: drawer, detail: p.DetailOpen != nil && l.windowWidth() < SinglePaneWidth && p.DetailOpen(),
		takeover: p.SearchCentered && p.Search != nil && takeover && !drawer,
		compact:  tm.Compact, narrow: tm.Narrow,
	}
}

func (l *splitLayout) renderToolbarTitleControls(mode splitToolbarMode) {
	p, k := l.props, l.kit
	if l.unifiedTop {
		l.renderToggle()
	}
	if mode.detail {
		if mode.compact {
			k.ToolbarIconButton(ToolbarIconButtonProps{
				Icon:    IconBack,
				Label:   p.BackLabel,
				Tooltip: p.BackLabel,
			}).OnClick(p.OnDetailBack)
		} else {
			back := k.Button(p.BackLabel, ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: IconBack})
			back.OnClick(p.OnDetailBack)
		}
	}
	if !l.unifiedTop && !mode.integrated && !mode.docked {
		l.renderToggle()
	}
	if mode.docked && p.SidebarHeader != nil {
		p.SidebarHeader()
	}
	if p.TitleLeading != nil {
		p.TitleLeading()
	}
}

func (l *splitLayout) renderToolbarHeading(mode splitToolbarMode) {
	p, k := l.props, l.kit
	hd := fadeEntry(ui.Row().Key("split-heading"), l.heading).Style(style.Gap(6), style.Align(style.Baseline), style.MinWidth(0), style.Shrink(1))
	if p.SearchCentered && !mode.compact {
		hd.Style(style.MinWidth(68))
	} else if p.SearchCentered && mode.compact && !mode.narrow {
		hd.Style(style.MaxWidth(132))
	}
	hd.Children(func() {
		title := func(text string) {
			k.Text(text, TextProps{Role: RoleHeadline, Emphasized: true, Truncate: true}).Style(style.MinWidth(0), style.Shrink(1))
		}
		if p.ReadTitle != nil {
			ui.DynamicOn(l.title, title)
		} else {
			title(p.Title)
		}
		if mode.narrow && p.Search == nil && p.Toolbar != nil {
			// Leave space for the title and fixed commands before a secondary count.
			return
		}

		makeSubtitle := func(text string) {
			if text == "" {
				return
			}
			sub := k.Text(text, TextProps{Role: RoleCaption, Tone: ToneSecondary, Truncate: true}).Style(style.NoShrink(true))
			subTarget := float32(1)
			if p.SubtitleMuted {
				subTarget = 0.42
			}
			if p.ReadSubtitleMuted == nil {
				sub.Style(ui.LiveOpacity(subTarget))
			} else {
				alpha := ui.AnimateTo(func() float32 {
					if p.ReadSubtitleMuted() {
						return .42
					}
					return 1
				}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
				sub.Style(ui.LiveOpacity(alpha))
			}
		}
		if p.ReadSubtitle == nil {
			makeSubtitle(p.Subtitle)
		} else {
			ui.DynamicOn(p.ReadSubtitle, makeSubtitle)
		}
	})
}

func renderSplitToolbarControls(p SplitViewProps) {
	if p.ToolbarLeading != nil {
		p.ToolbarLeading()
	}
	if p.Search != nil {
		ui.Row().Key("split-search").Style(style.Shrink(1), style.MinWidth(32)).Children(p.Search)
	}
	if p.Toolbar != nil {
		ui.Row().Key("split-commands").Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(p.Toolbar)
	}
}

func (l *splitLayout) renderPanes() {
	content := l.kit.Surface(RegionContent).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip), style.Align(style.Stretch))
	// M5 depth recede: gently scale & dim the main canvas as the floating drawer
	// enters. The unified toolbar keeps the main canvas 100% crisp and stationary
	// behind the Crisp Edge Slide overlay sidebar.
	recede := func() float32 {
		if l.unifiedTop {
			return l.drawerProgress()
		}
		return max(l.drawerProgress(), l.overlayProgress())
	}
	content.Style(ui.LivePose(func() style.Transform { return style.Transform{Scale: 1 - 0.012*recede()} }),
		ui.LiveOpacity(func() float32 { return 1 - 0.16*recede() }))

	content.Children(func() {
		if !l.unifiedTop {
			l.renderToolbar()
		}
		l.enterPanes(ui.Row().Key("split-panes")).Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
			if l.body != nil {
				l.body()
			}
		})
	})
}

func (l *splitLayout) renderWorkspace() {
	p, t := l.props, l.tokens
	dock := func() {
		if p.Sidebar != nil {
			ui.Show(func() bool { return !l.sidebarOverlay() }, func() { l.renderSidebar(l.dockedWidth, false) })
		}
	}
	if l.unifiedTop {
		ui.Show(l.railFrame, p.ActivityRail)
		cornerR := p.WorkspaceCornerRadius
		if cornerR <= 0 {
			cornerR = DefaultWorkspaceCornerRadius(runtime.GOOS)
		}
		ws := ui.Row().Key("split-workspace").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch), style.Background(t.Window), style.Overflow(style.Clip), style.Dynamic(func() style.Attr {
			if l.railFrame() {
				return style.Radius(cornerR, 0, 0, 0)
			}
			return style.Of()
		}))
		ws.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			if l.railFrame() {
				drawWorkspaceFrameBorder(pt, rc, cornerR, t.Border)
			}
		})
		ws.Children(func() {
			dock()
			l.renderPanes()
			ui.Show(func() bool { return l.railFrame() && l.overlayVisible() }, l.renderOverlayClip)
		})
		return
	}
	dock()
	l.renderPanes()
}

func (l *splitLayout) renderNativeToggle() {
	// Keep a toggle outside the inert sidebar.
	toggleLeft := func() float32 {
		left := l.caption().Left + 8
		if l.sidebarOverlay() && l.overlayProgress() > 0 {
			return max(left, l.preferredSidebarWidth()*l.overlayProgress()-40)
		}
		return max(left, l.dockedWidth()-40)
	}
	ui.Row().Key("split-native-toggle").Style(style.Position(style.Absolute), style.Left(toggleLeft),
		style.Top(func() float32 { return (l.band() - 28) / 2 }), style.Height(28), style.ZIndex(22)).Children(l.renderToggle)
}

func (l *splitLayout) renderDrawer() {
	p, k, t := l.props, l.kit, l.tokens
	inset := p.DrawerInset
	width := func() float32 {
		dw, w := p.DrawerWidth, l.windowWidth()
		if dw <= 0 {
			dw = 436
		}
		if w > 0 {
			dw = min(dw, max(320, w*0.54))
			if maxW := w - 2*inset; maxW > 0 {
				dw = min(dw, maxW)
			}
		}
		return dw
	}
	label := p.DrawerLabel
	if label == "" {
		label = "Detail"
	}
	drawer := ui.Column().Key("split-drawer").Style(style.Position(style.Absolute), style.Top(inset), style.Right(inset), style.Bottom(inset), style.Width(width), style.ZIndex(25), style.Background(k.Color("background-primary-default")), style.Overflow(style.Clip), style.Align(style.Stretch)).Role(ui.RoleRegion).Label(label)
	if inset > 0 {
		rad := p.DrawerRadius
		if rad <= 0 {
			rad = 12
		}
		shadow := k.Color("drawer-shadow-inset")
		drawer.Style(style.Radius(rad), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")),
			style.Shadow(func() style.BoxShadow {
				return style.BoxShadow{Y: 18, Blur: 48, Color: shadow.Alpha(l.drawerProgress())}
			}))
	} else {
		shadow := k.Color("drawer-shadow-edge")
		drawer.Style(style.Shadow(func() []style.BoxShadow {
			return []style.BoxShadow{
				{X: -12, Blur: 32, Color: shadow.Alpha(l.drawerProgress())},
				{X: 1, Color: t.Border, Inset: true},
			}
		}))
	}
	drawer.Style(drawerPose(l.drawerProgress, 120), ui.LiveOpacity(l.drawerProgress)).
		IgnoreInput(l.drawerHidden).AccessHidden(l.drawerHidden).Children(p.Drawer)
}

func renderCenteredToolbarSearch(p SplitViewProps, mode splitToolbarMode, opacity style.Attr) {
	switch {
	case mode.drawer:
		ui.Box().Key("split-spacer").Style(style.Grow(1), style.MinWidth(0))
	case mode.narrow:
		// Leave a draggable region beside the compact search trigger.
		ui.Box().Key("split-spacer").Style(style.Grow(1), style.MinWidth(4))
		renderToolbarCommands(p, 4, opacity, true)
	case mode.compact:
		// Omit the two spacers so the inline editor has room.
		ui.Row().Key("split-search").Style(style.Grow(1), style.Width(456), style.MinWidth(0), style.MaxWidth(456), style.Shrink(1), style.Align(style.Center), opacity).
			Children(p.Search)
		renderToolbarCommands(p, 6, opacity, false)
	default:
		ui.Box().Key("split-sp-l").Style(style.Grow(1), style.MinWidth(6))
		ui.Row().Key("split-search").Style(style.Width(456), style.MinWidth(0), style.MaxWidth(456), style.Shrink(1), style.Align(style.Center), opacity).
			Children(p.Search)
		ui.Box().Key("split-sp-r").Style(style.Grow(1), style.MinWidth(6))
		renderToolbarCommands(p, 6, opacity, false)
	}
}

func renderToolbarCommands(p SplitViewProps, gap float32, opacity style.Attr, search bool) {
	ui.Row().Key("split-trailing").Style(style.Gap(gap), style.Align(style.Center), style.NoShrink(true), opacity).Children(func() {
		if search {
			ui.Row().Key("split-search").Style(style.NoShrink(true), style.Align(style.Center)).Children(p.Search)
		}
		if p.ToolbarLeading != nil {
			p.ToolbarLeading()
		}
		if p.Toolbar != nil {
			ui.Row().Key("split-commands").Style(style.Gap(gap), style.Align(style.Center), style.NoShrink(true)).Children(p.Toolbar)
		}
	})
}

func renderTrailingToolbarSearch(p SplitViewProps, drawer bool, opacity style.Attr, controls func()) {
	ui.Box().Key("split-spacer").Style(style.Grow(1), style.MinWidth(0))
	if !drawer && (p.ToolbarLeading != nil || p.Search != nil || p.Toolbar != nil) {
		// Only a search field can shrink. Fixed commands must clear the caption buttons.
		ui.Row().Key("split-trailing").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(p.Search == nil), style.MinWidth(0), opacity).
			Children(controls)
	}
}

func openFraction(open bool) float32 {
	if open {
		return 1
	}
	return 0
}

func drawerPose(progress func() float32, travel float32) style.Attr {
	return ui.LivePose(func() style.Transform {
		p := progress()
		return style.Transform{X: travel * (1 - p), Scale: 0.98 + 0.02*p}
	})
}

// DefaultWorkspaceCornerRadius returns the platform-aligned workspace corner radius
// in DIPs when the host window does not report a live OS corner radius.
func DefaultWorkspaceCornerRadius(goos string) float32 {
	switch goos {
	case "darwin":
		return 10
	case "windows":
		return 8
	case "linux":
		return 12
	default:
		return 10
	}
}

// drawWorkspaceFrameBorder strokes a continuous 1-DIP hairline along the left edge,
// top-left rounded corner, and top edge of the workspace container nested inside the
// unified top bar + ActivityRail L-frame.
func drawWorkspaceFrameBorder(pt *ui.Painter, rc ui.Rect, radius float32, border style.Color) {
	if rc.W <= 0 || rc.H <= 0 {
		return
	}
	lineWidth := min(float32(1), min(rc.W, rc.H))
	r := min(max(radius, lineWidth), min(rc.W, rc.H))
	// A single L-shaped stroke requires a mask as large as the workspace.
	// Use rectangles for the straight edges and rasterize just the corner.
	pt.Fill(ui.Rect{X: rc.X, Y: rc.Y + r, W: lineWidth, H: rc.H - r}, border, 0)
	pt.Fill(ui.Rect{X: rc.X + r, Y: rc.Y, W: rc.W - r, H: lineWidth}, border, 0)
	if radius <= 0 {
		pt.Fill(ui.Rect{X: rc.X, Y: rc.Y, W: r, H: r}, border, 0)
		return
	}
	x := rc.X + lineWidth/2
	topY := rc.Y + lineWidth/2
	arcR := r - lineWidth/2
	const kappa = float32(0.55228475)
	k := arcR * kappa
	var path ui.Path
	path.MoveTo(x, topY+arcR)
	path.CubeTo(x, topY+arcR-k, x+arcR-k, topY, x+arcR, topY)
	pt.StrokePath(&path, lineWidth, border)
}
