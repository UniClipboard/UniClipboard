package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
)

// Tabs and panes; the layout follows prototype/gui.html.
const (
	tabHistory = iota
	tabDevices
	tabActivity
	tabAdd
	tabSettings
)

const (
	addShow = iota // 让设备加入本机: show a pairing code
	addJoin        // 加入其他设备: enter one
)

const (
	joinCode = iota
	joinAddr
)

// gui is a client of the daemon: all state it shows comes over the socket.
type gui struct {
	c                 *api.Client
	win               *mygo.Window
	legacyRevision    *ui.Signal[uint64]
	legacyViewContext *ui.Context

	mu       sync.Mutex // guards the fields below; the view and goroutines both touch them
	status   api.Status
	daemonUp bool
	clip     string // summary of the clipboard
	log      []string

	// The code this device shows.
	showing  bool // the pane showing it is on screen; set by the view
	code     api.Code
	hasCode  bool
	codeBusy bool
	codeErr  string // reason, see api.ReasonOf; "" when fine

	// Joining another device.
	joinBusy bool
	joinMsg  string // what joinBusy is doing
	joinErr  string
	joinWait *api.PairResult // found the device; waiting for it to approve this one
	joinDone string          // name of the device just joined

	// Owned by the main thread.
	tab, addMode, joinMode      int
	codeInput, addrInput        string
	revealAddr, addrOpen        bool
	pairingTicket               string
	ticketBusy                  bool
	confirmRemove               string
	history                     []api.HistoryItem
	historyPreviews             map[string]string
	historyCursor, historyError string
	historyBusy, historyLoaded  bool
	historyTag                  string
	cleanupUI                   cleanupUIState
	loginEnabled                bool
	loginError                  string
	clipboardUnavailable        bool
	shortcut                    host.ShortcutStatus
	updates                     desktopui.UpdateStatus
}

// The E2E build overrides both initial and post-startup window dimensions.
var desktopWindowWidth, desktopWindowHeight = 1100, 720

func runGUI(settings *config.Manager) error {
	c, err := host.Client()
	if err != nil {
		return err
	}
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}

	flow, err := setupflow.Open(dir)
	if err != nil {
		return err
	}
	ctx, cancel := host.RoleContext()
	defer cancel()
	ctx, closeStartupLog := observability.WithStartupLog(ctx, dir, observability.StartupGUI)
	defer closeStartupLog()
	g := &gui{c: c}
	startup := startDesktopStartupClient(ctx, dir, host.StartupKind(flow))
	session := &desktopSession{g: g, ctx: ctx, settings: settings, flow: flow, dir: dir, startup: startup}
	closeOnly := false
	forcedQuit := false
	quitting := false
	session.closeWindow = func() {
		closeOnly = true
		mygo.App.Quit()
	}
	ready := make(chan struct{})
	handler := func(ctx context.Context, command string, raw json.RawMessage) (any, error) {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		switch command {
		case "status":
			current, err := setupflow.Open(dir)
			if err != nil {
				return nil, err
			}
			focusedCh := make(chan bool, 1)
			mygo.RunOnMain(func() {
				focusedCh <- g.win != nil && g.win.IsFocused()
			})
			focused := false
			select {
			case focused = <-focusedCh:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return host.RoleStatus{Ready: !current.Required(), SetupRequired: current.Required(), Visible: true, Focused: focused}, nil
		case "activate":
			var action string
			var request host.StartupActivation
			if json.Unmarshal(raw, &request) == nil {
				action = request.Action
			} else {
				_ = json.Unmarshal(raw, &action)
			}
			reply := host.StartupActivationReply{Claimed: startup != nil && startup.token == request.Token}
			mygo.RunOnMain(func() {
				session.navigate(action)
				if g.win != nil {
					g.win.Show()
					g.win.Focus()
					reply.Ready = g.win.IsVisible() && session.runtime != nil && session.runtime.screen.HistoryReady()
				}
			})
			if request.Token != "" {
				return reply, nil
			}
			return nil, nil
		case "close", "quit":
			return desktopprocess.ReplyAfter(nil, func() {
				mygo.RunOnMain(func() { closeOnly = true; forcedQuit = command == "quit"; mygo.App.Quit() })
			}), nil
		case "raise-update-window":
			return nil, raiseDesktopUpdateWindow(ctx, dir, raw)
		default:
			return nil, errors.New("unknown GUI command")
		}
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.GUI, handler)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return desktopprocess.Call(ctx, dir, desktopprocess.GUI, "activate", nil, nil)
	}
	if err != nil {
		return err
	}
	defer func() {
		_ = owner.Close()
		if closeOnly && !forcedQuit {
			notifyGUIClosed(dir)
		}
	}()
	if _, err = host.Launch(context.Background(), dir, socket, desktopprocess.Helper, "--background"); err != nil {
		return err
	}
	reporter := host.StartResourceReporter(ctx, "gui", socket, settings, "foreground")
	defer reporter.Close()
	host.ConfigureNativeRole(dir, settings.Current().Desktop.ColorMode)
	defer session.close()
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		session.requestQuit(e)
		quitting = !e.DefaultPrevented()
		if !e.DefaultPrevented() && !closeOnly && ctx.Err() == nil {
			quitCtx, quitCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = desktopprocess.Call(quitCtx, dir, desktopprocess.Helper, "quit", nil, nil)
			quitCancel()
		}

	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if runtime.GOOS == "darwin" {
			mygo.App.Dock.Hide()
		}
		cancel()
	})
	mygo.App.OnWindowAllClosed(func() { mygo.App.Quit() })
	mygo.App.OnActivate(func(bool) {
		if g.win != nil {
			g.win.Show()
			g.win.Focus()
		}
	})
	guiNotifier := notifications.New(notifications.Options{})
	mygo.App.OnNotificationClick(func(id string) {
		route := guiNotifier.ResolveRoute(id)
		if route != "" {
			session.navigate(route)
		}
		if g.win != nil {
			g.win.Show()
			g.win.Focus()
			g.win.Invalidate()
		}
	})
	mygo.App.WhenReady(func() {
		if runtime.GOOS == "darwin" {
			// Let Launch Services supply the icon for a packaged app.
			program, _ := os.Executable()
			if _, err := os.Stat(filepath.Join(filepath.Dir(program), "..", "Resources", "icon.icns")); err != nil || program == "" {
				_ = mygo.App.Dock.SetIcon(appicons.MacPNG)
			}
		}
		session.windowFrame = settings.Current().Desktop.SystemWindowFrame
		actions := windowchrome.Actions{
			Window:   func() *mygo.Window { return g.win },
			Minimize: func() { g.win.Minimize() },
			ToggleMaximize: func() {
				if g.win.IsMaximized() {
					g.win.Unmaximize()
				} else {
					g.win.Maximize()
				}
			},
			IsMaximized: func() bool { return g.win != nil && g.win.IsMaximized() },
			Close:       func() { g.win.Close() },
		}
		refreshChrome := func() {
			if runtime.GOOS != "linux" || session.windowFrame {
				return
			}
			caps := windowchrome.DetectCurrentSessionCaps(session.windowFrame)
			if len(caps.StartButtons) > 0 {
				startButtons := slices.Clone(caps.StartButtons)
				session.leadingWindowControls = func() {
					windowchrome.ControlsForSide(windowchrome.ControlsLeading, actions, session.currentLanguage(), startButtons)
				}
				session.hostLeadingW = windowchrome.SideControlsWidth(startButtons)
			} else {
				session.leadingWindowControls = nil
				session.hostLeadingW = 0
			}
			if len(caps.EndButtons) > 0 {
				endButtons := slices.Clone(caps.EndButtons)
				session.windowControls = func() {
					windowchrome.ControlsForSide(windowchrome.ControlsTrailing, actions, session.currentLanguage(), endButtons)
				}
				session.hostTrailingW = windowchrome.SideControlsWidth(endButtons)
			} else {
				session.windowControls = nil
				session.hostTrailingW = 0
			}
			if session.setup != nil {
				session.setup.SetWindowChrome(session.leadingWindowControls, func(root ui.Element) {
					c := ui.Current()
					session.decorateRoot(root, 1, c.Theme().Dark)
				})
			}
			if session.runtime != nil {
				session.runtime.screen.SetWindowToolbar(session.windowFrame, session.windowControls)
				session.runtime.screen.SetWindowChrome(session.leadingWindowControls, session.hostLeadingW, session.hostTrailingW, session.decorateRoot)
			}
		}
		if runtime.GOOS == "windows" && !session.windowFrame {
			session.windowControls = func() {
				windowchrome.Controls(actions, session.currentLanguage())
			}
			session.startupChrome = func(body func()) {
				windowchrome.View(actions, session.currentLanguage(), body)
			}
		} else if runtime.GOOS == "linux" && !session.windowFrame {
			refreshChrome()
			session.startupChrome = func(body func()) {
				caps := windowchrome.DetectCurrentSessionCaps(session.windowFrame)
				windowchrome.ViewWithLayout(actions, session.currentLanguage(), caps.StartButtons, caps.EndButtons,
					func(root ui.Element) { session.decorateRoot(root, 1, ui.Current().Theme().Dark) }, body)
			}
		} else if runtime.GOOS == "darwin" && !session.windowFrame {
			session.startupChrome = windowchrome.NativeView
		}

		opts := mygo.WindowOptions{Title: host.ProductName, Width: desktopWindowWidth, Height: desktopWindowHeight, UseContentSize: true, MinWidth: 600, MinHeight: 480, Content: ui.View(session.view)}
		if runtime.GOOS == "darwin" {
			mygo.App.Dock.Show()
		}
		g.win = windowchrome.NewWindow(opts, session.windowFrame)
		updateWindowMainFocused(dir, g.win)
		g.win.OnShow(func() {
			reporter.SetAppState("foreground")
			requestLocalNetworkAccess()
		})
		g.win.OnHide(func() {
			reporter.SetAppState("background")
			if session.runtime != nil {
				session.runtime.screen.DismissNearby()
			}
		})
		switch runtime.GOOS {
		case "windows":
			_ = g.win.SetIcon(appicons.WindowsPNG)
		case "linux":
			windowchrome.SetWaylandAppID(g.win)
			_ = g.win.SetIcon(appicons.PNG)
		}
		g.win.OnClose(func(e *mygo.CloseEvent) {
			if quitting {
				return
			}
			e.PreventDefault()
			if session.runtime != nil {
				_ = settings.Reload()
				if settings.Current().Desktop.Mode == "lightweight" && !session.runtime.screen.RequestLightweightClose() {
					session.invalidate()
					return
				}
			}
			closeOnly = true
			mygo.App.Quit()
		})
		if flow.Required() {
			session.showSetup(false)
		} else {
			session.start()
		}
		close(ready)
		offTheme := mygo.Theme.OnUpdated(func() {
			refreshChrome()
			if g.win != nil {
				session.invalidate()
			}
		})
		settings.OnChange = func(_, current config.Config, err error) {
			if err == nil {
				reporter.ApplySettings(current)
				mygo.RunOnMain(func() {
					mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
					if session.setup != nil {
						session.setup.SetLanguage(resolvedDesktopLanguage(current.Desktop.Language))
					}
					refreshChrome()
					session.invalidate()
				})
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		go func() { <-ctx.Done(); mygo.RunOnMain(offTheme); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}

// codeState reports whether the code pane is on screen, and whether it needs
// a code it does not have.
func (g *gui) codeState() (showing, need bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	stale := !g.hasCode || !time.Now().Before(g.code.Expires())
	return g.showing, g.showing && stale && !g.codeBusy && g.codeErr == ""
}

func (g *gui) refresh(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := g.c.Status(cctx)
	var clip string
	if err == nil {
		if v, cerr := g.c.Clipboard(cctx); cerr == nil {
			clip = v.Summary
		}
	}
	g.mu.Lock()
	g.daemonUp = err == nil
	if err == nil {
		g.status = st
		g.clip = clip
		if w := g.joinWait; w != nil {
			for _, p := range st.Peers {
				if p.ID == w.ID && p.Connected {
					g.joinWait, g.joinDone = nil, p.Name
				}
			}
		}
	}
	g.mu.Unlock()
	g.invalidateLegacyView()
	if err == nil {
		g.mu.Lock()
		need := !g.historyLoaded
		g.mu.Unlock()
		if need {
			g.loadHistory("", "")
		}
	}
}

// ---- actions ----

// fetchCode shows the live code, or registers a new one if there is none or
// fresh is set (换一个).
func (g *gui) fetchCode(fresh bool) {
	g.mu.Lock()
	if g.codeBusy {
		g.mu.Unlock()
		return
	}
	g.codeBusy, g.codeErr = true, ""
	g.mu.Unlock()
	g.invalidateLegacyView()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			code api.Code
			err  = errors.New("no live code")
		)
		if !fresh {
			code, err = g.c.Code(ctx)
		}
		if err != nil || !time.Now().Before(code.Expires()) {
			code, err = g.c.NewCode(ctx)
		}
		g.mu.Lock()
		g.codeBusy = false
		if err != nil {
			g.hasCode = false
			g.codeErr = api.ReasonOf(err)
			if g.codeErr == "" {
				g.codeErr = "unavailable"
			}
		} else {
			g.code, g.hasCode = code, true
		}
		g.mu.Unlock()
		g.invalidateLegacyView()
	}()
}

func (g *gui) startJoin(msg string, do func(ctx context.Context) (api.PairResult, error)) {
	g.mu.Lock()
	g.joinBusy, g.joinMsg, g.joinErr, g.joinWait, g.joinDone = true, msg, "", nil, ""
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		r, err := do(ctx)
		g.mu.Lock()
		g.joinBusy = false
		switch {
		case err != nil:
			g.joinErr = joinError(err)
		case r.Awaiting:
			g.joinWait = &r
		default:
			g.joinDone = r.Name
		}
		g.mu.Unlock()
		g.refresh(ctx)
	}()
}

func joinError(err error) string {
	switch api.ReasonOf(err) {
	case "incomplete":
		return "请输入完整的 6 位数字。"
	case "expired":
		return "这个配对码已过期或已被使用,请让对方换一个。"
	case "invalid":
		return "这不是 unic 的配对码,请核对数字后重试。"
	case "rate-limited":
		return "尝试次数过多,请稍等一分钟再试。"
	case "unavailable":
		return "暂时无法核对配对码,请改用完整地址。"
	}
	if errors.Is(err, api.ErrNoDaemon) {
		return "后台节点未运行。"
	}
	return "无法连接:" + err.Error()
}

func (g *gui) fetchTicket() {
	g.mu.Lock()
	if g.ticketBusy {
		g.mu.Unlock()
		return
	}
	g.ticketBusy = true
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ticket, err := g.c.ExportTicket(ctx)
		g.mu.Lock()
		g.ticketBusy = false
		if err == nil {
			g.pairingTicket = ticket
		} else {
			g.pairingTicket = ""
		}
		g.mu.Unlock()
		g.invalidateLegacyView()
	}()
}

func (g *gui) decide(p api.PendingPeer, approve bool) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if approve {
			_, _ = g.c.Approve(ctx, p.ID, api.Approval{Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: p.Bindings})
		} else {
			_ = g.c.Reject(ctx, p.ID)
		}
		g.refresh(ctx)
	}()
}

func (g *gui) unpair(id string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = g.c.Unpair(ctx, id)
		g.refresh(ctx)
	}()
}

func (g *gui) invalidateLegacyView() {
	g.mu.Lock()
	c := g.legacyViewContext
	g.mu.Unlock()
	if c != nil {
		c.Post(func() {
			if revision := g.legacyRevision; revision != nil {
				revision.Set(revision.Peek() + 1)
			}
		})
	}
}

// ---- view ----

// snapshot is what one frame shows, copied under the lock.
type snapshot struct {
	pairingTicket               string
	ticketBusy                  bool
	st                          api.Status
	up                          bool
	clip                        string
	logs                        []string
	code                        api.Code
	hasCode, codeBusy           bool
	codeErr                     string
	joinBusy                    bool
	joinMsg, joinErr, joinDone  string
	joinWait                    *api.PairResult
	history                     []api.HistoryItem
	historyPreviews             map[string]string
	historyCursor, historyError string
	historyBusy                 bool
}

func (g *gui) bindLegacyView() *ui.Signal[uint64] {
	c := ui.Current()
	revision := ui.NewSignal(uint64(0))
	g.mu.Lock()
	g.legacyViewContext, g.legacyRevision = c, revision
	g.mu.Unlock()
	ui.OnCleanup(func() {
		g.mu.Lock()
		if g.legacyViewContext == c && g.legacyRevision == revision {
			g.legacyViewContext, g.legacyRevision = nil, nil
		}
		g.mu.Unlock()
	})
	return revision
}

func legacyValue[T comparable](initial T, onChange func(T)) *ui.Signal[T] {
	value := ui.NewSignal(initial)
	previous := initial
	ui.Watch(value.Get, func(next, _ T) {
		if next != previous {
			previous = next
			onChange(next)
		}
	})
	return value
}

func (g *gui) view() {
	c := ui.Current()
	revision := g.bindLegacyView()
	if g.win != nil {
		ui.Shortcut(ui.Cmd, ui.KeyW, g.win.Close)
	}
	ui.Shortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
	ui.DynamicOn(func() bool { return c.Theme().Dark }, func(dark bool) {
		k := desktopkit.For(dark)
		k.UiRoot(func() {
			ui.DynamicOn(revision.Get, func(_ uint64) { g.content(k) })
		})
		c.SetThemes(desktopkit.For(false).Theme(), desktopkit.For(true).Theme())
	})
}

func (g *gui) content(k desktopkit.Kit) {
	g.mu.Lock()
	s := snapshot{
		pairingTicket: g.pairingTicket, ticketBusy: g.ticketBusy, st: g.status, up: g.daemonUp, clip: g.clip, logs: append([]string(nil), g.log...),
		code: g.code, hasCode: g.hasCode, codeBusy: g.codeBusy, codeErr: g.codeErr,
		joinBusy: g.joinBusy, joinMsg: g.joinMsg, joinErr: g.joinErr, joinDone: g.joinDone, joinWait: g.joinWait,
		history: g.history, historyPreviews: g.historyPreviews, historyCursor: g.historyCursor, historyError: g.historyError, historyBusy: g.historyBusy,
	}
	g.mu.Unlock()

	if !s.up {
		g.mu.Lock()
		g.showing = false
		g.mu.Unlock()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(40), style.Gap(10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			k.ContentUnavailable(desktopkit.ContentUnavailableProps{
				Icon: desktopkit.IconDevices, Title: "后台节点未运行",
				Description: "unic 的同步由 unicd 负责。启动 unicd 后,此窗口会自动重新连接。",
			}, func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Spinner()
					k.Text("每 2 秒重试连接", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
				})
			})
		})
		return
	}

	online := 0
	for _, p := range s.st.Peers {
		if p.Connected {
			online++
		}
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {

		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(14)).Style(style.Padding(16, 0, 12)).Children(func() {
			// This device.
			k.Surface(desktopkit.RegionSidebar).Style(style.MarginX(20)).Style(style.Padding(14)).Style(style.Radius(16)).Children(func() {
				ui.Column().Style(style.Gap(2), style.Grow(1)).Children(func() {
					k.Text(s.st.Name, desktopkit.TextProps{}).Style(style.FontSize(15)).Style(style.FontWeight(700))
					sub := "同步中 · 尚未配对设备"
					if len(s.st.Peers) > 0 {
						sub = fmt.Sprintf("同步中 · %d/%d 台设备在线", online, len(s.st.Peers))
					}
					k.Text(sub, desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
				})
			})

			devices := "设备"
			if n := len(s.st.Pending); n > 0 {
				devices = fmt.Sprintf("设备 (%d)", n)
			}
			ui.Box().Style(style.Padding(0, 20, 0, 20)).Children(func() {

				g.kitSegments(k, &g.tab, "历史", devices, "动态", "添加设备")
			})

			switch g.tab {
			case tabHistory:
				// The history toolbar stays outside the scrolling list: its focus
				// ring is never clipped, and the empty state gets the remaining height.

				ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(10)).Style(style.Padding(4, 20, 8)).Children(func() {
					g.historyTab(s)
				})
			case tabSettings:
				g.cleanupSettingsTab(k)
			default:
				k.Scroll().Style(style.Grow(1)).Style(style.MinHeight(0)).Children(func() {
					// Keep focus rings inside the scroll viewport's clip, and let short
					// pages retain a gutter on every side.

					ui.Column().Style(style.Padding(4, 20, 8)).Style(style.Gap(10)).Children(func() {
						switch g.tab {
						case tabDevices:
							g.devicesTab(s)
						case tabActivity:
							g.activityTab(s)
						default:
							g.addTab(s)
						}
					})
				})
			}
		})
		// Tell the ticker whether to keep a code on screen; this frame's
		// clicks have already moved the tabs.
		g.mu.Lock()
		g.showing = g.tab == tabAdd && g.addMode == addShow
		g.mu.Unlock()
		if _, need := g.codeState(); need {
			go g.fetchCode(false)
		}
		ui.Divider()
		ui.Row().Style(style.Padding(8, 16), style.Gap(8)).Children(func() {
			k.Text("daemon 运行中", desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted))
			ui.Spacer()

			k.Button("设置", desktopkit.ButtonProps{}).Key("settings").OnClick(func() {
				g.tab = tabSettings
				g.loadCleanupSettings()
				g.invalidateLegacyView()
			})
			k.Text("ID "+s.st.ID, desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted))
		})
	})
	g.removeDialog(k, s)
}

// kitSegments bridges the GUI's tab indexes to the Kit's stable string values.
func (g *gui) kitSegments(k desktopkit.Kit, selected *int, labels ...string) {
	value := legacyValue(strconv.Itoa(*selected), func(next string) {
		*selected, _ = strconv.Atoi(next)
		g.invalidateLegacyView()
	})
	items := make([]desktopkit.SegmentedItem, len(labels))
	for i, label := range labels {
		items[i] = desktopkit.SegmentedItem{Value: strconv.Itoa(i), Label: label}
	}
	k.SegmentedControl(desktopkit.SegmentedControlProps{Items: items, Value: value})
}

func (g *gui) removeDialog(k desktopkit.Kit, s snapshot) {
	if g.confirmRemove == "" {
		return
	}
	for _, p := range s.st.Peers {
		if p.ID != g.confirmRemove {
			continue
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(value, previous bool) {
			if !value && previous {
				g.confirmRemove = ""
				g.invalidateLegacyView()
			}
		})
		k.AlertDialog(desktopkit.AlertDialogProps{
			Open: open, Title: "移除 " + p.Name + "?",
			Description:  "之后不再同步,需要重新配对。",
			ConfirmLabel: "移除", CancelLabel: "取消", Destructive: true,
			OnConfirm: func() { g.unpair(p.ID) },
		}, nil)
		return
	}
	g.confirmRemove = ""
}

func label(s string) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)
	k.Text(s, desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.FontWeight(700)).Style(style.TextColor(style.Palette.TextMuted))
}

func (g *gui) devicesTab(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	// Devices waiting for a decision come first: they need the user.
	if len(s.st.Pending) > 0 {
		label("等待你批准 · 批准后才会连接与同步")
		for _, p := range s.st.Pending {
			g.pendingCard(p)
		}
	}

	label("当前剪贴板")
	clip := s.clip
	if clip == "" {
		clip = "还没有内容。复制文本、图片或文件,会自动发送到已配对设备。"
	}
	k.Text(clip, desktopkit.TextProps{}).Style(style.Padding(10, 12)).Style(style.Radius(10)).Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Style(style.Width(style.Fill))

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: "已配对设备"}, func() {
		if len(s.st.Peers) == 0 {
			k.ContentUnavailable(desktopkit.ContentUnavailableProps{
				Icon: desktopkit.IconDevices, Title: "还没有配对的设备",
				Description: "在另一台电脑上运行 unic,用 6 位配对码或完整地址配对。",
			}, func() {

				k.Button("添加设备", desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("go-add").OnClick(func() {
					g.tab = tabAdd
					g.invalidateLegacyView()
				})
			})
			return
		}
		for _, p := range s.st.Peers {
			state := "离线"
			if p.Connected {
				state = "在线"
			} else if p.LastSeen > 0 {
				state = "离线 · " + ago(time.Unix(p.LastSeen, 0)) + "在线"
			}
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label: p.Name, Description: state,
			}, nil, func() {
				k.Button("移除…", desktopkit.ButtonProps{}).Key("rm-" + p.ID).OnClick(func() {
					g.confirmRemove = p.ID
					g.invalidateLegacyView()
				})
			}).Key("peer-" + p.ID)
		}
	})
}

func (g *gui) pendingCard(p api.PendingPeer) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	color := style.Palette.Warning
	if p.ByCode {
		color = style.Palette.Accent
	}

	ui.Column().Key("pend-"+p.ID).Style(style.Gap(8), style.Padding(12), style.Radius(10), style.Background(color.Alpha(0.1)), style.BorderWidth(1), style.BorderColor(color.Alpha(0.45))).Children(func() {
		from := "直接连接到本机"
		switch {
		case p.ByCode:
			from = "通过配对码"
		case p.Via != "":
			from = "由 " + p.Via + " 介绍"
		}
		k.Text(p.Name+" 请求加入", desktopkit.TextProps{}).Style(style.FontWeight(700))
		k.Text(from+" · "+ago(time.Unix(p.Time, 0)), desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
		k.Text("确认对方屏幕上显示相同的指纹:", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
		k.Text(p.Fingerprint, desktopkit.TextProps{}).Style(style.Font("monospace")).Style(style.FontSize(15)).Style(style.FontWeight(700)).Style(style.LetterSpacing(1.5)).
			Style(style.Padding(2, 8)).Style(style.Radius(5)).Style(style.Background(style.Palette.Background)).Style(style.AlignSelf(style.Start))
		ui.Row().Style(style.Gap(8)).Children(func() {
			approve := "批准"
			if p.ByCode {
				approve = "指纹一致,批准"
			}

			k.Button(approve, desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("ok-" + p.ID).OnClick(func() {
				g.decide(p, true)
			})
			k.Button("拒绝", desktopkit.ButtonProps{}).Key("no-" + p.ID).OnClick(func() {
				g.decide(p, false)
			})
			if p.Via == "" && !p.ByCode {
				k.Text("不认识的设备请拒绝", desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.Warning))
			}
		})
	})
}

func (g *gui) activityTab(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	if len(s.logs) == 0 {
		k.Text("暂无动态。设备连接、剪贴板收发都会记录在这里(仅本次打开期间)。", desktopkit.TextProps{}).
			Style(style.TextColor(style.Palette.TextMuted), style.Padding(20))
		return
	}
	for i, l := range s.logs {

		k.Text(l, desktopkit.TextProps{}).Key(i).Style(style.FontSize(12)).Style(style.FontFeatures("tnum")).Style(style.Padding(3, 0))
	}
}

func (g *gui) addTab(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	g.kitSegments(k, &g.addMode, "让设备加入本机", "加入其他设备")
	if g.addMode == addShow {
		g.showPane(s)
	} else {
		g.joinPane(s)
	}
}

func (g *gui) showPane(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	ui.Column().Style(style.Gap(10), style.Padding(20, 22), style.Radius(12), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center)).Children(func() {
		k.Text("在另一台电脑的 unic 里输入这个配对码", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
		mono := func(s string) ui.Element {
			return k.Text(s, desktopkit.TextProps{}).Style(style.Font("monospace")).Style(style.FontSize(44)).Style(style.FontWeight(700)).Style(style.LetterSpacing(3)).Style(style.FontFeatures("tnum"))
		}
		switch {
		case s.codeErr != "":
			mono("––– –––").Style(style.TextColor(style.Palette.TextMuted))
			msg := "暂时无法获取配对码"
			if s.codeErr == "rate-limited" {
				msg = "获取配对码太频繁,请稍等一分钟"
			}
			k.Text(msg, desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.Danger))

			k.Button("重试", desktopkit.ButtonProps{}).Key("code-retry").OnClick(func() {
				g.fetchCode(true)
			})
		case !s.hasCode || s.codeBusy:
			mono("––– –––").Style(style.TextColor(style.Palette.TextMuted))
			ui.Row().Style(style.Gap(6)).Children(func() {
				ui.Spinner()
				k.Text("正在获取配对码…", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
			})
		default:
			left := time.Until(s.code.Expires())
			mono(s.code.Display())
			progress := max(0, left.Seconds()/3)
			k.ProgressBar(desktopkit.ProgressBarProps{Label: "配对码有效期", Value: &progress}).Style(style.Width(style.Fill))
			ui.Row().Style(style.Width(style.Fill)).Children(func() {
				k.Text(countdown(left)+" 后过期", desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.FontFeatures("tnum")).Style(style.TextColor(style.Palette.TextMuted))
				ui.Spacer()
				k.Text("仅可使用一次", desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted))
			})
			ui.Row().Style(style.Gap(8)).Children(func() {
				k.Button("复制", desktopkit.ButtonProps{}).Key("code-copy").OnClick(func() {
					mygo.Clipboard.WriteText(strings.ReplaceAll(s.code.Code, "-", ""))
				})
				k.Button("换一个", desktopkit.ButtonProps{}).Key("code-new").OnClick(func() {
					g.fetchCode(true)
				})
			})
		}
	})
	note := "配对码过期或被使用后会自动换新。对方输入后,你需要在这里核对指纹并批准。"
	if s.codeErr != "" {
		note = "使用下方的完整地址仍然可以配对,不需要配对码服务。"
	}
	k.Text(note, desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted))

	for _, p := range s.st.Pending {
		if p.ByCode {
			g.pendingCard(p)
		}
	}

	open := legacyValue(g.addrOpen, func(next bool) { g.addrOpen = next })
	k.Disclosure("完整地址 · 用于命令行或无法使用配对码时", open, func() {
		ui.Column().Style(style.Gap(8), style.Padding(6, 0, 6, 0)).Children(func() {
			addr := s.pairingTicket
			shown := "点击生成配对票据"
			if addr != "" {
				shown = trunc(addr, 10) + strings.Repeat("•", 24) + addr[max(0, len(addr)-4):]
				if g.revealAddr {
					shown = addr
				}
			}
			k.Text(shown, desktopkit.TextProps{}).Style(style.Font("monospace")).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted)).
				Style(style.Padding(6, 8)).Style(style.Radius(6)).Style(style.Background(style.Palette.Surface)).Style(style.Width(style.Fill))
			ui.Row().Style(style.Gap(8)).Children(func() {
				k.Button("生成票据", desktopkit.ButtonProps{Disabled: s.ticketBusy}).Key("addr-generate").OnClick(func() {
					g.fetchTicket()
				})
				show := "显示"
				if g.revealAddr {
					show = "隐藏"
				}
				k.Button(show, desktopkit.ButtonProps{Disabled: addr == ""}).Key("addr-reveal").OnClick(func() {
					g.revealAddr = !g.revealAddr
					g.invalidateLegacyView()
				})
				k.Button("复制", desktopkit.ButtonProps{Disabled: addr == ""}).Key("addr-copy").OnClick(func() {
					mygo.Clipboard.WriteText(addr)
				})
			})
			k.Text("票据等同密码,5 分钟有效且仅能使用一次。只分享给你自己的设备。", desktopkit.TextProps{}).
				Style(style.FontSize(11), style.TextColor(style.Palette.Warning))
		})
	}).Key("full-addr")
}

func (g *gui) joinPane(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	g.kitSegments(k, &g.joinMode, "6 位数字", "完整地址")

	if g.joinMode == joinCode {
		k.Text("输入另一台设备「添加设备」页上显示的 6 位配对码。", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Gap(8)).Children(func() {
			value := legacyValue(strings.ReplaceAll(formatCode(g.codeInput), " ", ""), func(next string) {
				g.codeInput = next
			})
			submit := func() {
				if !s.joinBusy && len(value.Peek()) == 6 {
					code := value.Peek()
					g.startJoin("正在核对配对码…", func(ctx context.Context) (api.PairResult, error) {
						return g.c.Join(ctx, code)
					})
				}
			}

			field := k.CodeField(desktopkit.CodeFieldProps{
				Label: "6 位配对码", Length: 6, Value: value, Disabled: s.joinBusy, OnSubmit: submit,
			})
			field.Element.Key("code-input").Style(style.Grow(1))
			k.Button("配对", desktopkit.ButtonProps{Variant: desktopkit.Primary}).
				Key("join").Disabled(func() bool { return s.joinBusy || len(value.Get()) != 6 }).OnClick(submit)
		})
	} else {
		k.Text("粘贴另一台设备的完整地址(unic device addr 的输出)。", desktopkit.TextProps{}).
			Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		value := legacyValue(g.addrInput, func(next string) { g.addrInput = next })
		submit := func() {
			addr := strings.TrimSpace(value.Peek())
			if s.joinBusy || addr == "" {
				return
			}
			g.startJoin("正在连接…最长约 45 秒", func(ctx context.Context) (api.PairResult, error) {
				return g.c.Pair(ctx, addr)
			})
		}
		field := k.TextField(desktopkit.TextFieldProps{
			Label: "完整地址", Value: value, Placeholder: "tc…", Disabled: s.joinBusy, OnSubmit: submit,
		})
		field.Element.Key("addr-input").Style(style.Width(style.Fill))
		field.Input.Style(style.Font("monospace"))
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.Spacer()
			k.Button("配对", desktopkit.ButtonProps{Variant: desktopkit.Primary}).
				Key("pair").Disabled(func() bool { return s.joinBusy || strings.TrimSpace(value.Get()) == "" }).OnClick(submit)
		})
	}

	switch {
	case s.joinBusy:
		ui.Row().Style(style.Gap(6)).Children(func() {
			ui.Spinner()
			k.Text(s.joinMsg, desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.TextMuted))
		})
	case s.joinErr != "":
		k.Text(s.joinErr, desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.Danger))
	case s.joinWait != nil:

		ui.Column().Style(style.Gap(6), style.Padding(12), style.Radius(10), style.Background(style.Palette.
			Accent.Alpha(0.1)), style.BorderWidth(1), style.BorderColor(style.Palette.
			Accent.Alpha(0.45))).Children(func() {
			k.Text("等待 "+s.joinWait.Name+" 批准", desktopkit.TextProps{}).Style(style.FontWeight(700))
			k.Text("在 "+s.joinWait.Name+" 上核对下面的指纹,一致后批准。批准后自动开始同步。", desktopkit.TextProps{}).
				Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			k.Text(s.joinWait.Fingerprint, desktopkit.TextProps{}).Style(style.Font("monospace")).Style(style.FontSize(15)).Style(style.FontWeight(700)).Style(style.LetterSpacing(1.5))
		})
	case s.joinDone != "":
		k.Text("✓ 已连接 "+s.joinDone+",开始同步", desktopkit.TextProps{}).Style(style.FontSize(12)).Style(style.TextColor(style.Palette.Success))
	}
}

// formatCode keeps digits only and groups them "NNN NNN" while typing.
func formatCode(in string) string {
	var d []rune
	for _, r := range in {
		if r >= '０' && r <= '９' {
			r = r - '０' + '0'
		}
		if r >= '0' && r <= '9' && len(d) < 6 {
			d = append(d, r)
		}
	}
	if len(d) > 3 {
		return string(d[:3]) + " " + string(d[3:])
	}
	return string(d)
}

func countdown(d time.Duration) string {
	s := int(max(0, d.Seconds()+0.999))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	default:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	}
}

// A user close reaches this barrier only after GUI resources and role ownership
// have been released. A concurrent reopen is admitted by the tray before it
// decides whether the lightweight session can retire.
func notifyGUIClosed(dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "gui-closed", nil, nil); err != nil && !errors.Is(err, desktopprocess.ErrUnavailable) {
		host.LogFailure()
	}
}
