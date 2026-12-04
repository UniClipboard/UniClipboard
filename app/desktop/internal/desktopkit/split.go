package desktopkit

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
)

type layTokens struct {
	Window     ui.Color // window background behind panes
	View       ui.Color // list/content background
	Card       ui.Color // raised group / card fill
	CardStroke ui.Color // hairline around cards
	Border     ui.Color // dividers
	Shade      ui.Color // quiet fill (tiles, badges, hover)
	Hover      ui.Color
	Fg         ui.Color
	Fg2        ui.Color
	Fg3        ui.Color
	Accent     ui.Color
	Code       ui.Color // dark code card
	Header     ui.Color // toolbar band
	Detail     ui.Color // detail pane background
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
func (k Kit) layStatusColor(t StatusTone) ui.Color {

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
	w, _ := c.Size()
	if contentScale > 0 {
		w /= contentScale
	}
	caption := c.TitleBar()
	integratedCaption := runtime.GOOS == "darwin" && caption.Left > 0
	contentW := max(0, w-sidebarWidth)
	padLeft := float32(16)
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
	// SubtitleMuted softly dims Subtitle during a slow foreground refresh instead of
	// blanking it out and causing header flicker.
	SubtitleMuted bool
	// ToolbarLoading draws a subtle 2-DIP indeterminate progress hairline along the
	// bottom edge of the toolbar while a slow query is in flight.
	ToolbarLoading bool
	// TitleLeading holds navigation controls immediately before the heading.
	TitleLeading func()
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
	// SidebarWidth overrides the default sidebar width (250 DIP standalone, or
	// ActivitySidebarWidth when paired with ActivityRail).
	SidebarWidth float32
	// SidebarHeader holds navigation in the top band above the sidebar body.
	// With leading host controls, it uses the adjacent content toolbar.
	SidebarHeader func()
	// SidebarHidden is the hidden state of the sidebar; the toggle flips it. Nil keeps the
	// sidebar always shown and draws no toggle.
	SidebarHidden *bool
	// SidebarOverlay shows the expanded sidebar over the content, without taking column width.
	SidebarOverlay bool
	// SidebarToggleLabel names the action the toggle performs now ("Hide sidebar" ...);
	// SidebarToggleHint is a display-only shortcut hint appended to its tooltip.
	SidebarToggleLabel, SidebarToggleHint string
	// SidebarBadge draws a corner status dot on the sidebar toggle when the sidebar is hidden.
	SidebarBadge *StatusTone
	Search       func()
	// SearchCentered places Search in the centered omnibar slot of the 52-DIP toolbar
	// between the leading heading and trailing controls (U1 unified search+filter bar).
	SearchCentered bool
	// SearchTakeover expands Search across the narrow toolbar band while keeping host
	// caption controls pinned at the trailing edge.
	SearchTakeover bool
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
	// same pointer to the Panes. Nil disables the adaptive behaviour.
	DetailOpen *bool
	BackLabel  string
	// Drawer renders a full-height global inspector drawer anchored to the trailing window
	// edge (covering the titlebar region cleanly without reflowing the body).
	// Set DrawerInset > 0 (e.g. 8) for a floating inset full-height card (D1-b).
	Drawer       func()
	DrawerOpen   bool
	DrawerLabel  string
	DrawerWidth  float32
	DrawerInset  float32
	DrawerRadius float32
}

// TitleBarHeight returns the exact height of the SplitView's top band so a full-height
// global drawer can align its own top bar seam with the main window toolbar.
func (k Kit) TitleBarHeight(c *ui.Context) float32 {
	caption := c.TitleBar()
	h := float32(52)
	if runtime.GOOS == "darwin" && caption.Left > 0 {
		h = max(h, caption.Height)
	}
	return h
}

// SplitViewResult is the element plus the toolbar interactions of the frame.
type SplitViewResult struct {
	ui.Element
	// SidebarToggled is true on the frame the toggle was activated (the pointer is already flipped).
	SidebarToggled bool
}

type drawerPresentation struct {
	initialized bool
	present     bool
}

// SplitView is the adaptive window layout: a sidebar beside the content whose toolbar band
func (k Kit) SplitView(c *ui.Context, p SplitViewProps, body func()) SplitViewResult {
	t := k.layTok()
	caption := c.TitleBar()
	integratedCaption := runtime.GOOS == "darwin" && caption.Left > 0
	headerHeight := float32(52)
	if integratedCaption {
		headerHeight = max(headerHeight, caption.Height)
	}
	hidden := p.SidebarHidden != nil && *p.SidebarHidden
	overlay := p.SidebarOverlay && p.Sidebar != nil
	w, _ := c.Size()
	if p.ContentScale > 0 {
		w /= p.ContentScale
	}
	single := p.DetailOpen != nil && w < SinglePaneWidth
	detail := single && *p.DetailOpen

	unifiedTop := p.ActivityRail != nil
	railFrame := unifiedTop && !p.ActivityRailHidden

	sidebarW := p.SidebarWidth
	if sidebarW <= 0 {
		switch {
		case unifiedTop && p.ActivityRailHidden:
			sidebarW = UltraNarrowDrawerWidth
		case unifiedTop:
			sidebarW = ActivitySidebarWidth
		default:
			sidebarW = 250
		}
	}

	if p.Sidebar == nil {
		sidebarW = 0
	}
	target := sidebarW
	if hidden || overlay { // an overlay sidebar floats over the content and takes no column
		target = 0
	}

	rootBg := t.Window
	if railFrame {
		rootBg = k.activityRailSurface()
	}
	root := ui.Column(c).Grow(1).MinHeight(0).AlignSelf(ui.Stretch).Clip().Background(rootBg).AlignItems(ui.Stretch)
	motion := ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.EaseOut}

	curW := root.AnimateTo("sidebar", target, motion)

	// M5 Layered Depth Slide state for the overlay sidebar (with exit retention).
	overlayState := ui.Local(root, "split-overlay-presentation", func() drawerPresentation { return drawerPresentation{} })
	overlayOpen := overlay && !hidden
	if !overlayState.initialized {
		initial := float32(0)
		if overlayOpen {
			initial = 1
			overlayState.present = true
		}
		root.Jump("overlay-visibility", initial)
		overlayState.initialized = true
	}
	if !overlay {
		overlayState.present = false
		root.Jump("overlay-visibility", 0)
	}
	overlayTarget := float32(0)
	if overlayOpen {
		overlayState.present = true
		overlayTarget = 1
	}
	overlayDur := 280 * time.Millisecond
	overlayEase := easeDrawerSlide
	if unifiedTop {
		// Proposal 2 (Crisp Edge Slide): snappy deceleration on enter, clean acceleration on exit.
		if overlayOpen {
			overlayDur = 230 * time.Millisecond
			overlayEase = easeOverlayIn
		} else {
			overlayDur = 170 * time.Millisecond
			overlayEase = easeOverlayOut
		}
	} else if !overlayOpen {
		overlayDur = 210 * time.Millisecond
	}
	if c.Preferences().ReduceMotion {
		overlayDur = 0
		root.Jump("overlay-visibility", overlayTarget)
	}
	overlayProgress := root.AnimateTo("overlay-visibility", overlayTarget, ui.Animation{
		Duration: overlayDur,
		Ease:     overlayEase,
	})
	if overlayState.present && !overlayOpen && overlayProgress <= 0.001 {
		overlayState.present = false
		c.Invalidate()
	}

	// M5 Layered Depth Slide state for the global trailing drawer (with exit retention).
	drawerState := ui.Local(root, "split-drawer-presentation", func() drawerPresentation { return drawerPresentation{} })
	drawerOpen := p.Drawer != nil && p.DrawerOpen
	if !drawerState.initialized {
		initial := float32(0)
		if drawerOpen {
			initial = 1
			drawerState.present = true
		}
		root.Jump("drawer-visibility", initial)
		drawerState.initialized = true
	}
	drawerTarget := float32(0)
	if drawerOpen {
		drawerState.present = true
		drawerTarget = 1
	}
	drawerDur := 280 * time.Millisecond
	if !drawerOpen {
		drawerDur = 210 * time.Millisecond
	}
	if c.Preferences().ReduceMotion {
		drawerDur = 0
		root.Jump("drawer-visibility", drawerTarget)
	}
	drawerProgress := root.AnimateTo("drawer-visibility", drawerTarget, ui.Animation{
		Duration: drawerDur,
		Ease:     easeDrawerSlide,
	})
	if drawerState.present && !drawerOpen && drawerProgress <= 0.001 {
		drawerState.present = false
		c.Invalidate()
	}

	var res SplitViewResult
	res.Element = root

	toggle := func() {
		if p.SidebarHidden == nil || p.SidebarToggleLabel == "" {
			return
		}
		tip := p.SidebarToggleLabel
		if p.SidebarToggleHint != "" {
			tip += " (" + p.SidebarToggleHint + ")"
		}
		b := ui.ButtonBase(c.Key("split-toggle")).Label(p.SidebarToggleLabel).Tooltip(tip).
			Size(28, 28).Radius(7).Justify(ui.Center).AlignItems(ui.Center).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
		iconColor := k.Color("foreground-icon-secondary")
		if b.Pressed() {
			b.Background(k.Color("background-tertiary-default"))
			iconColor = k.Color("foreground-icon-primary")
		} else if b.Hovered() {
			b.Background(k.Color("background-secondary-hover"))
			iconColor = k.Color("foreground-icon-primary")
		}
		b.Children(func() { k.Icon(c, IconSidebar, 16).TextColor(iconColor).AccessHidden(true) })
		if p.SidebarBadge != nil && hidden {
			tone := *p.SidebarBadge
			b.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
				pt.Fill(ui.Rect{X: rc.X + rc.W - 8, Y: rc.Y + 3, W: 6.5, H: 6.5}, k.layStatusColor(tone), 3.25)
			})
		}
		if b.Clicked() {
			*p.SidebarHidden = !*p.SidebarHidden
			res.SidebarToggled = true
		}
	}

	sidebar := func(width float32, overlayPanel bool) {
		if p.Sidebar == nil {
			return
		}
		s := k.Surface(c.Key("split-sidebar"), RegionSidebar).Width(width).AlignItems(ui.Stretch).Shrink(0).MinHeight(0)
		s.Clip()
		if overlayPanel {
			s.Role(ui.RoleDialog).Label("Sidebar")
		}
		{

			s.InsetShadow(-1, 0, 0, 0, t.Border)
		}

		if overlayPanel {
			if unifiedTop {
				// Proposal 2 (Crisp Edge Slide): pure horizontal slide inside the
				// rail-clipped overlay container — zero scale distortion or opacity ghosting.
				s.Absolute().Left(0).Top(0).Bottom(0).ZIndex(21)
				shadow := k.Color("drawer-shadow-edge")
				s.Background(k.Color("background-secondary-default")).
					Shadow(12, 0, 30, 0, shadow.Alpha(overlayProgress))
				tx := -sidebarW * (1 - overlayProgress)
				s.Translate(tx, 0)
			} else {
				s.Absolute().Left(0).Top(0).Bottom(0).ZIndex(21)
				shadow := k.Color("drawer-shadow-edge")
				s.Background(k.Color("background-secondary-default")).
					Shadow(12, 0, 32, 0, shadow.Alpha(overlayProgress))
				// M5 Layered Depth Slide transform: -120px slide + 0.98->1 scale + opacity fade.
				tx := -120 * (1 - overlayProgress)
				sc := float32(0.98) + 0.02*overlayProgress
				s.Translate(tx, 0).Scale(sc, sc).Opacity(overlayProgress)
			}
			if !overlayOpen {
				s.PassThrough().AccessHidden(true)
			}
		}
		s.Children(func() {
			// Only the outer viewport changes width. Padding belongs to this
			// fixed-width inner body: padding on the viewport would impose a
			body := ui.Column(c.Key("split-sidebar-body")).Width(sidebarW).MinWidth(sidebarW).Grow(1).MinHeight(0).AccessHidden(hidden)
			if unifiedTop {
				body.Children(func() {
					if overlayPanel && p.ActivityRailHidden {
						// Full-height ultra-narrow merged drawer header: traffic-light clearance,
						// workspace title, and right-aligned collapse toggle.
						hdrPadLeft := float32(14)
						if integratedCaption {
							hdrPadLeft = caption.Left + 10
						}
						ui.Row(c.Key("ultra-drawer-header")).Height(headerHeight).Shrink(0).
							Padding(0, 10, 0, hdrPadLeft).AlignItems(ui.Center).Gap(8).
							Background(k.Color("background-secondary-default")).
							InsetShadow(0, -1, 0, 0, t.Border).DragWindow().Children(func() {
							k.Text(c.Key("ut"), p.Title, TextProps{Role: RoleHeadline, Emphasized: true, Truncate: true}).MinWidth(0).Shrink(1)
							ui.Box(c.Key("usp")).Grow(1).MinWidth(4)
							toggle()
						})
					}
					if p.SidebarHeader != nil {
						// Full-bleed header (e.g. ultra-narrow merged workspace strip).
						p.SidebarHeader()
					}
					ui.Column(c.Key("split-sidebar-inner")).Grow(1).MinHeight(0).Padding(8, 0, 8, 8).AlignItems(ui.Stretch).Children(p.Sidebar)
				})
				return
			}
			leadingTop := p.ToolbarLeadingControls != nil && !integratedCaption && !hidden && !overlay
			if integratedCaption || leadingTop || p.SidebarHeader != nil {
				body.Padding(0, 0, 8, 8)
			} else {
				body.Padding(8, 0, 8, 8)
			}

			body.Children(func() {
				if integratedCaption || (!leadingTop && p.SidebarHeader != nil) {
					bar := ui.Row(c.Key("split-sidebar-caption")).Height(headerHeight).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).DragWindow()
					if p.SidebarHeader != nil {
						if integratedCaption {
							// Center the control between the native traffic lights and the sidebar toggle.
							bar.Padding(0, 44, 0, caption.Left)
						}
						bar.Children(p.SidebarHeader)
					}
				} else if leadingTop {
					ui.Row(c.Key("split-sidebar-caption")).Height(headerHeight).Padding(0, 12, 0, 12).Gap(6).AlignItems(ui.Center).Shrink(0).DragWindow().Children(func() {
						p.ToolbarLeadingControls()
						ui.Spacer(c)
						toggle()
					})
				}
				p.Sidebar()
			})
		})
	}

	toolbar := func() {
		h := headerHeight
		dockedLeading := !unifiedTop && p.ToolbarLeadingControls != nil && !integratedCaption && p.Sidebar != nil && !hidden && !overlay
		hostLeadingW := p.HostLeadingWidth
		if p.ToolbarLeadingControls != nil && hostLeadingW <= 0 {
			hostLeadingW = 144
		}
		if dockedLeading {
			hostLeadingW = 0
		}
		hostTrailingW := p.HostTrailingWidth
		if p.ToolbarTrailing != nil && hostTrailingW <= 0 {
			hostTrailingW = 144
		}
		toolbarSidebarW := target
		if unifiedTop {
			toolbarSidebarW = 0
		}
		tm := ToolbarLayoutWithHost(c, p.ContentScale, toolbarSidebarW, hostLeadingW, hostTrailingW)
		takeover := p.SearchCentered && p.Search != nil && p.SearchTakeover && !drawerOpen
		padLeft := float32(16)
		padRight := float32(16)
		if p.ToolbarTrailing != nil {
			padRight = 8
		}
		if unifiedTop {
			if integratedCaption {
				// Solution A: unified top bar spans the entire window width so
				// traffic lights sit cleanly before the locked sidebar toggle.
				padLeft = caption.Left + 12
			} else if p.ToolbarLeadingControls != nil {
				padLeft = 8
			} else if takeover {
				padLeft = 12
			}
		} else if integratedCaption {
			// As the sidebar moves, controls must continue clearing the real traffic lights.
			padLeft = max(16, caption.Left+48-curW)
		} else if !dockedLeading && p.ToolbarLeadingControls != nil {
			padLeft = 8
		} else if takeover {
			padLeft = 12
		}
		gap := float32(8)
		if tm.Compact {
			gap = 6
		}
		toolbarLabel := p.ToolbarLabel
		if toolbarLabel == "" {
			toolbarLabel = p.Title
		}
		bar := ui.Row(c.Key("split-toolbar")).Height(h).Gap(gap).AlignItems(ui.Center).Role(ui.RoleToolbar).
			Label(toolbarLabel)
		barBg := t.View
		if unifiedTop {
			// Solution A: unified top bar shares the ActivityRail chrome surface
			// so top bar + left rail read as one cohesive outer frame.
			barBg = k.activityRailSurface()
		}
		bar.Padding(0, padRight, 0, padLeft).Background(barBg)
		if !railFrame {
			bar.InsetShadow(0, -1, 0, 0, t.Border)
		}
		bar.DragWindow()
		bar.Children(func() {
			if !dockedLeading && p.ToolbarLeadingControls != nil {
				ui.Row(c.Key("split-host-leading-controls")).Shrink(0).AlignItems(ui.Center).Children(p.ToolbarLeadingControls)
				ui.Box(c.Key("split-host-leading-sep")).Width(1).Height(16).Background(k.Color("separator-border")).Shrink(0).AccessHidden(true)
			}
			if takeover {
				// Narrow Search Takeover: let the unified omnibar claim the toolbar band
				// while host window controls remain pinned at the trailing edge.
				sc := ui.Row(c.Key("split-search")).Grow(1).MinWidth(0).MaxWidth(456).Shrink(1).AlignItems(ui.Center)
				takeoverAnim := ui.Local(sc, "takeover-anim", func() bool { return false })
				if !*takeoverAnim {
					*takeoverAnim = true
					if c.Preferences().ReduceMotion {
						sc.Jump("takeover-p", 1)
					} else {
						sc.Jump("takeover-p", 0)
					}
				}
				takeoverDur := 150 * time.Millisecond
				if c.Preferences().ReduceMotion {
					takeoverDur = 0
					sc.Jump("takeover-p", 1)
				}
				tp := sc.AnimateTo("takeover-p", 1, ui.Animation{Duration: takeoverDur, Ease: ui.EaseOut})
				if tp < 0.999 {
					sc.Opacity(0.55+0.45*tp).Translate(8*(1-tp), 0)
				}
				sc.Children(p.Search)
				closeLabel := p.SearchCloseLabel
				if closeLabel == "" {
					closeLabel = "Close search"
				}
				closeBtn := k.ToolbarIconButton(c.Key("split-search-close"), ToolbarIconButtonProps{
					Icon:    IconDismiss,
					Label:   closeLabel,
					Tooltip: closeLabel + " (Esc)",
				}).KeepFocus()
				if closeBtn.Clicked() && p.OnSearchClose != nil {
					p.OnSearchClose()
				}
				if p.ToolbarTrailing != nil {
					ui.Box(c.Key("split-host-sep")).Width(1).Height(16).Background(k.Color("separator-border")).Shrink(0).AccessHidden(true)
					ui.Row(c.Key("split-host-controls")).Shrink(0).AlignItems(ui.Center).Children(p.ToolbarTrailing)
				}
				k.TopHairlineProgress(c.Key("toolbar-progress"), p.ToolbarLoading)
				return
			}

			if unifiedTop {
				toggle()
			}
			if detail {
				if tm.Compact {
					if k.ToolbarIconButton(c.Key("split-back"), ToolbarIconButtonProps{
						Icon:    IconBack,
						Label:   p.BackLabel,
						Tooltip: p.BackLabel,
					}).Clicked() {
						*p.DetailOpen = false
					}
				} else {
					back := k.Button(c.Key("split-back"), p.BackLabel, ButtonProps{Variant: Subtle, Size: SizeSmall, Icon: IconBack})
					if back.Clicked() {
						*p.DetailOpen = false
					}
				}
			}
			if !unifiedTop && !integratedCaption && !dockedLeading {
				toggle()
			}
			if dockedLeading && p.SidebarHeader != nil {
				p.SidebarHeader()
			}
			if p.TitleLeading != nil {
				p.TitleLeading()
			}
			heading := func() {
				hd := ui.Row(c.Key("split-heading")).Gap(6).AlignItems(ui.Baseline).MinWidth(0).Shrink(1)
				if p.SearchCentered && !tm.Compact {
					hd.MinWidth(68)
				} else if p.SearchCentered && tm.Compact && !tm.Narrow {
					hd.MaxWidth(132)
				}
				hd.Children(func() {
					k.Text(c.Key("t"), p.Title, TextProps{Role: RoleHeadline, Emphasized: true, Truncate: true}).MinWidth(0).Shrink(1)

					if p.Subtitle != "" {
						sub := k.Text(c.Key("s"), p.Subtitle, TextProps{Role: RoleCaption, Tone: ToneSecondary, Truncate: true}).Shrink(0)
						subTarget := float32(1)
						if p.SubtitleMuted {
							subTarget = 0.42
						}
						subAlpha := sub.AnimateTo("sub-a", subTarget, ui.Animation{
							Duration:  140 * time.Millisecond,
							Ease:      ui.EaseOut,
							NonMotion: true,
						})
						if subAlpha < 0.999 {
							sub.Opacity(subAlpha)
						}
					}
				})
			}
			trailingControls := func() {
				if p.ToolbarLeading != nil {
					p.ToolbarLeading()
				}
				if p.Search != nil {
					ui.Row(c.Key("split-search")).Shrink(1).MinWidth(32).Children(p.Search)
				}
				if p.Toolbar != nil {
					ui.Row(c.Key("split-commands")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(p.Toolbar)
				}
			}
			if p.SearchCentered && p.Search != nil {
				heading()
				if !drawerOpen {
					if tm.Narrow {
						// Narrow Idle: give the window a real draggable region and keep the
						// compact search trigger beside view and command controls.
						ui.Box(c.Key("split-spacer")).Grow(1).MinWidth(4)
						trail := ui.Row(c.Key("split-trailing")).Gap(4).AlignItems(ui.Center).Shrink(0)
						if drawerProgress > 0 {
							trail.Opacity(max(0, 1-drawerProgress*1.4))
						}
						trail.Children(func() {
							ui.Row(c.Key("split-search")).Shrink(0).AlignItems(ui.Center).Children(p.Search)
							if p.ToolbarLeading != nil {
								p.ToolbarLeading()
							}
							if p.Toolbar != nil {
								ui.Row(c.Key("split-commands")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(p.Toolbar)
							}
						})
					} else if tm.Compact {
						// Compact Inline: omit double-gap spacers so the inline omnibar keeps
						// comfortable width without clipping or overlap.
						sc := ui.Row(c.Key("split-search")).Grow(1).Width(456).MinWidth(0).MaxWidth(456).Shrink(1).AlignItems(ui.Center)
						if drawerProgress > 0 {
							sc.Opacity(max(0, 1-drawerProgress*1.4))
						}
						sc.Children(p.Search)
						trail := ui.Row(c.Key("split-trailing")).Gap(6).AlignItems(ui.Center).Shrink(0)
						if drawerProgress > 0 {
							trail.Opacity(max(0, 1-drawerProgress*1.4))
						}
						trail.Children(func() {
							if p.ToolbarLeading != nil {
								p.ToolbarLeading()
							}
							if p.Toolbar != nil {
								ui.Row(c.Key("split-commands")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(p.Toolbar)
							}
						})
					} else {
						ui.Box(c.Key("split-sp-l")).Grow(1).MinWidth(6)
						// Allocate the editor before distributing spare width to the spacers.
						sc := ui.Row(c.Key("split-search")).Width(456).MinWidth(0).MaxWidth(456).Shrink(1).AlignItems(ui.Center)
						if drawerProgress > 0 {
							sc.Opacity(max(0, 1-drawerProgress*1.4))
						}
						sc.Children(p.Search)
						ui.Box(c.Key("split-sp-r")).Grow(1).MinWidth(6)
						trail := ui.Row(c.Key("split-trailing")).Gap(6).AlignItems(ui.Center).Shrink(0)
						if drawerProgress > 0 {
							trail.Opacity(max(0, 1-drawerProgress*1.4))
						}
						trail.Children(func() {
							if p.ToolbarLeading != nil {
								p.ToolbarLeading()
							}
							if p.Toolbar != nil {
								ui.Row(c.Key("split-commands")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(p.Toolbar)
							}
						})
					}
				} else {
					ui.Box(c.Key("split-spacer")).Grow(1).MinWidth(0)
				}
			} else {
				// Leading title/count; trailing view/search/actions across all platforms
				// so page titles stay aligned with SearchCentered pages.
				heading()
				ui.Box(c.Key("split-spacer")).Grow(1).MinWidth(0)
				if !drawerOpen && (p.ToolbarLeading != nil || p.Search != nil || p.Toolbar != nil) {
					trail := ui.Row(c.Key("split-trailing")).Gap(8).AlignItems(ui.Center).Shrink(1).MinWidth(0)
					if drawerProgress > 0 {
						trail.Opacity(max(0, 1-drawerProgress*1.4))
					}
					trail.Children(trailingControls)
				}
			}
			if p.ToolbarTrailing != nil {
				ui.Box(c.Key("split-host-sep")).Width(1).Height(16).Background(k.Color("separator-border")).Shrink(0).AccessHidden(true)
				ui.Row(c.Key("split-host-controls")).Shrink(0).AlignItems(ui.Center).Children(p.ToolbarTrailing)
			}
			k.TopHairlineProgress(c.Key("toolbar-progress"), p.ToolbarLoading)

		})
	}

	panes := func() {
		content := k.Surface(c.Key("split-content"), RegionContent).Grow(1).MinWidth(0).MinHeight(0).Clip().AlignItems(ui.Stretch)
		// M5 depth recede: gently scale & dim the main canvas as the floating drawer
		// enters. Proposal 2 (unifiedTop) keeps the main canvas 100% crisp and stationary
		// behind the Crisp Edge Slide overlay sidebar.
		recede := drawerProgress
		if !unifiedTop {
			recede = max(drawerProgress, overlayProgress)
		}
		if recede > 0 {
			sc := float32(1) - 0.012*recede
			content.Scale(sc, sc).Opacity(float32(1) - 0.16*recede)
		}

		content.Children(func() {
			if !unifiedTop {
				toolbar()
			}
			ui.Row(c.Key("split-panes")).Grow(1).MinHeight(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				if body != nil {
					body()
				}
			})
		})
	}

	overlayClip := func(clipLeft, clipTop float32) {
		clip := ui.Box(c.Key("split-overlay-clip")).Absolute().Left(clipLeft).Top(clipTop).Right(0).Bottom(0).Clip().ZIndex(20)
		if !overlayOpen {
			clip.PassThrough()
		}
		clip.Children(func() {
			if overlayOpen {
				alpha := float32(0.06)
				if k.Dark {
					alpha = 0.16
				}
				scrim := ui.ButtonBase(c.Key("split-scrim")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					Background(ui.RGBA(0, 0, 0, alpha*overlayProgress)).ZIndex(20).Label(p.SidebarToggleLabel).TabStop(false)
				if scrim.Clicked() && p.SidebarHidden != nil {
					*p.SidebarHidden = true
					res.SidebarToggled = true
				}
				c.OnWindowShortcut(0, ui.KeyEscape, func() {
					if p.SidebarHidden != nil {
						*p.SidebarHidden = true
						res.SidebarToggled = true
					}
				})
			}
			sidebar(sidebarW, true)
		})
	}

	root.Children(func() {
		if unifiedTop {
			toolbar()
		}

		ui.Row(c.Key("split-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if railFrame {
				p.ActivityRail()
				cornerR := p.WorkspaceCornerRadius
				if cornerR <= 0 {
					cornerR = DefaultWorkspaceCornerRadius(runtime.GOOS)
				}
				ws := ui.Row(c.Key("split-workspace")).Grow(1).MinWidth(0).MinHeight(0).
					AlignItems(ui.Stretch).Background(t.Window).Radius(cornerR, 0, 0, 0).Clip()
				ws.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
					drawWorkspaceFrameBorder(pt, rc, cornerR, t.Border)
				})
				ws.Children(func() {
					if !overlay && p.Sidebar != nil {
						// Keep the viewport mounted at zero width, preserving navigation
						// state and avoiding a structural jump at the end of the motion.
						sidebar(max(0, curW), false)
					}
					panes()
					if overlay && overlayState.present {
						overlayClip(0, 0)
					}
				})
				return
			}
			if !overlay && p.Sidebar != nil {
				// Keep the viewport mounted at zero width, preserving navigation
				// state and avoiding a structural jump at the end of the motion.
				sidebar(max(0, curW), false)
			}
			panes()
		})

		if !railFrame && overlay && overlayState.present {
			if unifiedTop {
				overlayClip(0, 0)
			} else {
				if overlayOpen {
					scrim := ui.ButtonBase(c.Key("split-scrim")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
						Background(ui.Transparent).ZIndex(20).Label(p.SidebarToggleLabel).TabStop(false)
					if scrim.Clicked() && p.SidebarHidden != nil {
						*p.SidebarHidden = true
						res.SidebarToggled = true
					}
					c.OnWindowShortcut(0, ui.KeyEscape, func() {
						if p.SidebarHidden != nil {
							*p.SidebarHidden = true
							res.SidebarToggled = true
						}
					})
				}
				sidebar(sidebarW, true)
			}
		}
		if !unifiedTop && integratedCaption && p.Sidebar != nil {
			// Keep one toggle outside the inert/animated sidebar, as in v1's mac-split-chrome.
			toggleLeft := max(caption.Left+8, curW-40)
			if overlay && overlayProgress > 0 {
				toggleLeft = max(caption.Left+8, sidebarW*overlayProgress-40)
			}
			ui.Row(c.Key("split-native-toggle")).Absolute().Left(toggleLeft).
				Top((headerHeight - 28) / 2).Height(28).ZIndex(22).Children(toggle)
		}
		if p.Drawer != nil && drawerState.present {
			inset := p.DrawerInset
			dw := p.DrawerWidth
			if dw <= 0 {
				dw = 436
			}
			if w > 0 {
				dw = min(dw, max(320, w*0.54))
				if maxW := w - 2*inset; maxW > 0 {
					dw = min(dw, maxW)
				}
			}
			label := p.DrawerLabel
			if label == "" {
				label = "Detail"
			}
			drawer := ui.Column(c.Key("split-drawer")).Absolute().
				Top(inset).Right(inset).Bottom(inset).Width(dw).ZIndex(25).
				Background(k.Color("background-primary-default")).Clip().
				Role(ui.RoleRegion).Label(label).AlignItems(ui.Stretch)
			if inset > 0 {
				rad := p.DrawerRadius
				if rad <= 0 {
					rad = 12
				}
				shadow := k.Color("drawer-shadow-inset")
				drawer.Radius(rad).
					Border(1, k.Color("border-button-default")).
					Shadow(0, 18, 48, 0, shadow.Alpha(drawerProgress))
			} else {
				shadow := k.Color("drawer-shadow-edge")
				drawer.InsetShadow(1, 0, 0, 0, t.Border).
					Shadow(-12, 0, 32, 0, shadow.Alpha(drawerProgress))
			}
			// M5 Layered Depth Slide transform: +120px slide + 0.98->1 scale + opacity fade.
			tx := 120 * (1 - drawerProgress)
			sc := float32(0.98) + 0.02*drawerProgress
			drawer.Translate(tx, 0).Scale(sc, sc).Opacity(drawerProgress)
			if !drawerOpen {
				// Non-interactive and hidden from assistive tree while sliding out,
				// allowing immediate re-selection of any grid card mid-exit.
				drawer.PassThrough().AccessHidden(true)
			}
			drawer.Children(p.Drawer)
		}
	})
	return res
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
func drawWorkspaceFrameBorder(pt *ui.Painter, rc ui.Rect, radius float32, border ui.Color) {
	if rc.W <= 0 || rc.H <= 0 {
		return
	}
	r := min(radius, min(rc.W, rc.H))
	x := rc.X + 0.5
	topY := rc.Y + 0.5
	arcR := max(0, r-0.5)
	const kappa = float32(0.55228475)
	k := arcR * kappa
	var path ui.Path
	path.MoveTo(x, rc.Y+rc.H)
	path.LineTo(x, topY+arcR)
	if arcR > 0 {
		path.CubeTo(x, topY+arcR-k, x+arcR-k, topY, x+arcR, topY)
	}
	path.LineTo(rc.X+rc.W, topY)
	pt.StrokePath(&path, 1, border)
}
