//go:build darwin

package setuphost

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/setupui"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

const (
	macSettingsBundleID = "com.apple.systempreferences"
	guideTrackInterval  = time.Second / 30
	guidePollInterval   = 500 * time.Millisecond
	guideSettingsMisses = 15
	guideSettingsWait   = 10 * time.Second
	guideReturnDelay    = 1400 * time.Millisecond

	kCGWindowListOptionOnScreenOnly     = 1 << 0
	kCGWindowListExcludeDesktopElements = 1 << 4
)

type macGuideAPI struct {
	cgWindowListCopyWindowInfo func(uint32, uint32) objc.ID
	cfRelease                  func(objc.ID)
}

var (
	macGuideOnce sync.Once
	macGuide     macGuideAPI
	macGuideOK   bool
)

func loadMacGuideAPI() bool {
	macGuideOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return
		}
		wSym, err := purego.Dlsym(cg, "CGWindowListCopyWindowInfo")
		if err != nil {
			return
		}
		rSym, err := purego.Dlsym(cf, "CFRelease")
		if err != nil {
			return
		}
		purego.RegisterFunc(&macGuide.cgWindowListCopyWindowInfo, wSym)
		purego.RegisterFunc(&macGuide.cfRelease, rSym)
		macGuideOK = true
	})
	return macGuideOK
}

// AccessibilityGuideConfig configures the macOS floating companion guide window.
type AccessibilityGuideConfig struct {
	Language  string
	Colors    *boardui.ColorTheme
	OnGranted func()
	OnClosed  func()
}

// AccessibilityGuide manages the floating companion window that tracks macOS
// System Settings → Accessibility and lets the user drag Unic into the list.
type AccessibilityGuide struct {
	cfg     AccessibilityGuideConfig
	appPath string
	ctx     context.Context
	cancel  context.CancelFunc
	closed  atomic.Bool

	mu       sync.Mutex
	win      *mygo.Window
	model    *ui.Signal[setupui.GuideModel]
	dockSide setupui.GuideDockSide
	granted  bool
	dragging atomic.Bool
	visible  bool
}

// OpenAccessibilityGuide opens macOS System Settings to Accessibility and
// displays the BoardUI floating companion guide docked beside it.
func OpenAccessibilityGuide(cfg AccessibilityGuideConfig) (*AccessibilityGuide, error) {
	if err := permissionflow.OpenSettings(permissionflow.Accessibility); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &AccessibilityGuide{
		cfg:      cfg,
		appPath:  resolveMacAppPath(),
		ctx:      ctx,
		cancel:   cancel,
		dockSide: setupui.GuideDockRight,
	}

	mygo.RunOnMain(func() {
		g.createWindow()
	})
	go g.trackLoop()
	return g, nil
}

// Close dismisses the floating companion guide window and stops tracking.
// It is safe to call concurrently or re-entrantly (for example from win.OnClosed
// or inside the guide's own ui.View click handler).
func (g *AccessibilityGuide) Close() {
	if g == nil || !g.closed.CompareAndSwap(false, true) {
		return
	}
	g.cancel()
	go mygo.RunOnMain(func() {
		g.mu.Lock()
		win := g.win
		g.win = nil
		g.visible = false
		g.mu.Unlock()
		if win != nil {
			win.Close()
		}
		if g.cfg.OnClosed != nil {
			g.cfg.OnClosed()
		}
	})
}

func (g *AccessibilityGuide) createWindow() {
	g.model = ui.NewSignal(g.guideModel())
	win := windowchrome.NewFramelessWindow(mygo.WindowOptions{
		Title:         "Unic",
		Width:         setupui.GuidePanelWidth,
		Height:        setupui.GuidePanelHeight,
		Panel:         true,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   true,
		DisableResize: true,
		Hidden:        true,
		Content: ui.View(func() {
			setupui.RenderAccessibilityGuide(g.model.Get, setupui.GuideActions{
				Close:  g.Close,
				Skip:   g.Close,
				Return: g.Close,
				DragStart: func() {
					g.dragging.Store(true)
					g.updateView()
				},
				DragDone: func(transfer.Result) {
					g.dragging.Store(false)
					g.updateView()
				},
			})
		}),
	})
	win.OnClosed(func() {
		g.Close()
	})
	g.mu.Lock()
	g.win = win
	g.mu.Unlock()
}

func (g *AccessibilityGuide) guideModel() setupui.GuideModel {
	g.mu.Lock()
	defer g.mu.Unlock()
	return setupui.GuideModel{
		Colors:   g.cfg.Colors,
		Language: g.cfg.Language,
		DockSide: g.dockSide,
		AppPath:  g.appPath,
		Granted:  g.granted,
		Dragging: g.dragging.Load(),
	}
}

func (g *AccessibilityGuide) updateView() {
	if !g.closed.Load() {
		g.model.Set(g.guideModel())
	}
}

type guideTrackState struct {
	started      time.Time
	seen         bool
	seenWindow   bool
	misses       int
	lastSettings setupui.GuideRect
	lastShow     bool
}

type guideTrackAction struct {
	sync  bool
	frame setupui.GuideRect
	show  bool
	stop  bool
}

func (s *guideTrackState) step(now time.Time, pid int32, frontmost, dragging bool, frame setupui.GuideRect, hasWindow bool) guideTrackAction {
	if pid == 0 {
		if s.seen {
			s.misses++
			return guideTrackAction{stop: s.misses >= guideSettingsMisses}
		}
		return guideTrackAction{stop: now.Sub(s.started) > guideSettingsWait}
	}

	s.seen = true
	if hasWindow {
		s.seenWindow, s.misses = true, 0
		show := frontmost || dragging
		if frame != s.lastSettings || show != s.lastShow {
			s.lastSettings, s.lastShow = frame, show
			return guideTrackAction{sync: true, frame: frame, show: show}
		}
		return guideTrackAction{}
	}

	var act guideTrackAction
	if s.lastShow {
		s.lastShow = false
		act.sync, act.frame, act.show = true, s.lastSettings, false
	}
	switch {
	case s.seenWindow && frontmost:
		s.misses++
		act.stop = s.misses >= guideSettingsMisses
	case !s.seenWindow && now.Sub(s.started) > guideSettingsWait:
		act.stop = true
	default:
		s.misses = 0
	}
	return act
}

func (g *AccessibilityGuide) trackLoop() {
	defer g.Close()
	if !loadMacGuideAPI() {
		return
	}

	ticker := time.NewTicker(guideTrackInterval)
	defer ticker.Stop()

	state := guideTrackState{started: time.Now()}
	ticks := 0
	pollEvery := max(1, int(guidePollInterval/guideTrackInterval))

	for {
		if ticks%pollEvery == 0 {
			if st, err := permissionflow.Check(permissionflow.Accessibility); err == nil && st == permissionflow.Granted {
				g.handleGranted()
				return
			}
		}
		ticks++

		pid, frontmost := macSettingsProcess()
		var frame setupui.GuideRect
		var hasWindow bool
		if pid != 0 {
			frame, hasWindow = macSettingsWindowBounds(pid)
		}
		act := state.step(time.Now(), pid, frontmost, g.dragging.Load(), frame, hasWindow)
		if act.sync {
			g.syncPlacement(act.frame, act.show)
		}
		if act.stop {
			return
		}

		select {
		case <-g.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (g *AccessibilityGuide) handleGranted() {
	if g.closed.Load() {
		return
	}
	mygo.RunOnMain(func() {
		if g.closed.Load() {
			return
		}
		g.mu.Lock()
		g.granted = true
		win := g.win
		g.mu.Unlock()
		g.updateView()
		if win != nil {
			win.ShowInactive()
		}
		if g.cfg.OnGranted != nil {
			g.cfg.OnGranted()
		}
	})
	select {
	case <-time.After(guideReturnDelay):
	case <-g.ctx.Done():
	}
}

func (g *AccessibilityGuide) syncPlacement(settings setupui.GuideRect, show bool) {
	if g.closed.Load() {
		return
	}
	mygo.RunOnMain(func() {
		if g.closed.Load() {
			return
		}
		g.mu.Lock()
		win := g.win
		g.mu.Unlock()
		if win == nil {
			return
		}
		if !show {
			g.mu.Lock()
			wasVisible := g.visible
			g.visible = false
			g.mu.Unlock()
			if wasVisible {
				win.Hide()
			}
			return
		}
		workArea := displayWorkAreaFor(settings)
		placement := setupui.ComputeGuidePlacement(settings, workArea, setupui.GuidePanelWidth, setupui.GuidePanelHeight)

		g.mu.Lock()
		sideChanged := g.dockSide != placement.DockSide
		g.dockSide = placement.DockSide
		wasVisible := g.visible
		g.visible = true
		g.mu.Unlock()

		win.SetPosition(placement.X, placement.Y)
		if sideChanged {
			g.updateView()
		}
		if !wasVisible {
			// A nonactivating panel can still take keyboard focus from System Settings.
			win.ShowInactive()
		}
	})
}

func displayWorkAreaFor(r setupui.GuideRect) setupui.GuideRect {
	displays := mygo.Screen.Displays()
	cx := r.X + r.W/2
	cy := r.Y + r.H/2
	for _, d := range displays {
		b := d.Bounds
		if cx >= b.X && cx < b.X+b.Width && cy >= b.Y && cy < b.Y+b.Height {
			wa := d.WorkArea
			return setupui.GuideRect{X: wa.X, Y: wa.Y, W: wa.Width, H: wa.Height}
		}
	}
	if len(displays) > 0 {
		wa := displays[0].WorkArea
		return setupui.GuideRect{X: wa.X, Y: wa.Y, W: wa.Width, H: wa.Height}
	}
	return setupui.GuideRect{X: 0, Y: 28, W: 1440, H: 872}
}

// CheckAccessibilityGranted reports whether macOS Accessibility permission is
// currently granted without prompting the user.
func CheckAccessibilityGranted() bool {
	st, err := permissionflow.Check(permissionflow.Accessibility)
	return err == nil && st == permissionflow.Granted
}

func withAutoreleasePool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	fn()
}

func resolveMacAppPath() string {
	var path string
	withAutoreleasePool(func() {
		bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		if bundle != 0 {
			path = nsStringToGo(bundle.Send(objc.RegisterName("bundlePath")))
		}
	})
	if strings.HasSuffix(path, ".app") {
		return path
	}
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return path
}

func macSettingsProcess() (pid int32, frontmost bool) {
	withAutoreleasePool(func() {
		apps := objc.ID(objc.GetClass("NSRunningApplication")).Send(
			objc.RegisterName("runningApplicationsWithBundleIdentifier:"),
			goToNSString(macSettingsBundleID),
		)
		if apps == 0 || objc.Send[uint](apps, objc.RegisterName("count")) == 0 {
			return
		}
		app := apps.Send(objc.RegisterName("firstObject"))
		if app == 0 {
			return
		}
		pid = objc.Send[int32](app, objc.RegisterName("processIdentifier"))
		front := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace")).Send(objc.RegisterName("frontmostApplication"))
		frontmost = front != 0 && objc.Send[int32](front, objc.RegisterName("processIdentifier")) == pid
	})
	return pid, frontmost
}

type cgWindowKeys struct {
	pid, layer, alpha, bounds, x, y, w, h objc.ID
}

func macSettingsWindowBounds(pid int32) (best setupui.GuideRect, ok bool) {
	withAutoreleasePool(func() {
		list := macGuide.cgWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly|kCGWindowListExcludeDesktopElements, 0)
		if list == 0 {
			return
		}
		defer macGuide.cfRelease(list)

		keys := cgWindowKeys{
			pid:    goToNSString("kCGWindowOwnerPID"),
			layer:  goToNSString("kCGWindowLayer"),
			alpha:  goToNSString("kCGWindowAlpha"),
			bounds: goToNSString("kCGWindowBounds"),
			x:      goToNSString("X"),
			y:      goToNSString("Y"),
			w:      goToNSString("Width"),
			h:      goToNSString("Height"),
		}

		bestArea := 0
		n := objc.Send[uint](list, objc.RegisterName("count"))
		for i := range n {
			rc, valid := parseSettingsWindowEntry(list.Send(objc.RegisterName("objectAtIndex:"), i), pid, keys)
			if !valid {
				continue
			}
			if area := rc.W * rc.H; area > bestArea {
				best = rc
				bestArea = area
			}
		}
		ok = bestArea > 0
	})
	return best, ok
}

func parseSettingsWindowEntry(w objc.ID, pid int32, keys cgWindowKeys) (setupui.GuideRect, bool) {
	vPID := w.Send(objc.RegisterName("objectForKey:"), keys.pid)
	if vPID == 0 || objc.Send[int64](vPID, objc.RegisterName("integerValue")) != int64(pid) {
		return setupui.GuideRect{}, false
	}
	if vLayer := w.Send(objc.RegisterName("objectForKey:"), keys.layer); vLayer != 0 &&
		objc.Send[int64](vLayer, objc.RegisterName("integerValue")) != 0 {
		return setupui.GuideRect{}, false
	}
	if vAlpha := w.Send(objc.RegisterName("objectForKey:"), keys.alpha); vAlpha != 0 &&
		objc.Send[float64](vAlpha, objc.RegisterName("doubleValue")) <= 0.01 {
		return setupui.GuideRect{}, false
	}
	b := w.Send(objc.RegisterName("objectForKey:"), keys.bounds)
	if b == 0 {
		return setupui.GuideRect{}, false
	}
	rc := setupui.GuideRect{
		X: dictInt(b, keys.x),
		Y: dictInt(b, keys.y),
		W: dictInt(b, keys.w),
		H: dictInt(b, keys.h),
	}
	if rc.W < 300 || rc.H < 240 {
		return setupui.GuideRect{}, false
	}
	return rc, true
}

func dictInt(dict, key objc.ID) int {
	v := dict.Send(objc.RegisterName("objectForKey:"), key)
	if v == 0 {
		return 0
	}
	return int(objc.Send[float64](v, objc.RegisterName("doubleValue")))
}

func goToNSString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
}

func nsStringToGo(id objc.ID) string {
	if id == 0 {
		return ""
	}
	ptr := objc.Send[*byte](id, objc.RegisterName("UTF8String"))
	if ptr == nil {
		return ""
	}
	var b []byte
	for i := range uintptr(4096) {
		v := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if v == 0 {
			break
		}
		b = append(b, v)
	}
	return string(b)
}
