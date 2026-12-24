package panel

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func qpCommandMod() ui.Modifiers {
	if runtime.GOOS == "darwin" {
		return ui.Cmd
	}
	return ui.Ctrl
}

func TestQuickPanelSendToFromActionMenuAndShortcut(t *testing.T) {
	command := qpCommandMod()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			p := newFixtureQuick(t, theme, "history")
			opts := ui.TesterOptions{Dark: theme == "dark"}
			tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, opts)
			t.Cleanup(tt.Close)
			tt.Frame()

			// Open main action menu with Cmd/Ctrl+K.
			tt.Key(command, ui.KeyK)
			if p.menu != "main" {
				t.Fatalf("expected main menu, got %q", p.menu)
			}
			w, h := p.SatelliteSize()
			sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), opts)
			t.Cleanup(sat.Close)
			sat.Frame()

			sendIdx := slices.IndexFunc(p.actions(), func(a qpAction) bool { return a.id == "send" })
			if sendIdx < 0 {
				t.Fatal("missing send action in main menu")
			}
			if !p.actions()[sendIdx].enabled || !p.actions()[sendIdx].submenu {
				t.Fatalf("send action should be enabled submenu: %+v", p.actions()[sendIdx])
			}

			// Navigate to "发送到…" and enter submenu via Right arrow.
			for p.cursor != sendIdx {
				tt.Key(0, ui.KeyDown)
			}
			tt.Key(0, ui.KeyRight)
			if p.menu != "send" || p.menuReturn != "main" || p.cursor != 0 {
				t.Fatalf("Right on send action: menu=%q return=%q cursor=%d", p.menu, p.menuReturn, p.cursor)
			}
			sat.Frame()

			if _, ok := sat.AccessByRole(ui.RoleButton, "所有设备"); !ok {
				t.Fatal("send submenu missing 所有设备")
			}
			for _, dev := range p.live.binding.Browse.Sources {
				_, found := sat.AccessByRole(ui.RoleButton, dev.Name)
				if dev.ID == "local" && found {
					t.Fatalf("local device %q must not appear in send submenu", dev.Name)
				}
				if dev.ID != "local" && !found {
					t.Fatalf("remote device %q missing from send submenu", dev.Name)
				}
			}

			// Left arrow returns to main menu with cursor restored to "send".
			tt.Key(0, ui.KeyLeft)
			if p.menu != "main" || p.menuReturn != "" || p.cursor != sendIdx {
				t.Fatalf("Left did not return to main menu at send: menu=%q return=%q cursor=%d want=%d", p.menu, p.menuReturn, p.cursor, sendIdx)
			}

			// Click "发送到…" then click "返回" in header to go back to main.
			sat.Frame()
			if err := sat.Click("发送到…"); err != nil {
				t.Fatalf("click 发送到…: %v", err)
			}
			if p.menu != "send" || p.menuReturn != "main" {
				t.Fatalf("clicking 发送到… did not open submenu: menu=%q return=%q", p.menu, p.menuReturn)
			}
			tt.Frame()
			sat.Frame()
			if err := sat.Click("返回"); err != nil {
				t.Fatalf("click 返回: %v", err)
			}
			if p.menu != "main" || p.cursor != sendIdx {
				t.Fatalf("clicking 返回 did not return to main: menu=%q cursor=%d", p.menu, p.cursor)
			}
			tt.Frame()

			// Enter on "send" opens submenu; Escape goes back to main; second Escape closes menu.
			tt.Key(0, ui.KeyEnter)
			if p.menu != "send" || p.menuReturn != "main" {
				t.Fatalf("Enter on send did not open submenu: menu=%q return=%q", p.menu, p.menuReturn)
			}
			tt.Key(0, ui.KeyEscape)
			if p.menu != "main" || !p.visible {
				t.Fatalf("first Escape should return to main menu: menu=%q visible=%v", p.menu, p.visible)
			}
			tt.Key(0, ui.KeyEscape)
			if p.menu != "" || !p.visible {
				t.Fatalf("second Escape should close menu without closing panel: menu=%q visible=%v", p.menu, p.visible)
			}

			// Direct shortcut Cmd/Ctrl+Shift+D opens send submenu directly and toggles closed.
			tt.Key(command|ui.Shift, ui.KeyD)
			if p.menu != "send" || p.menuReturn != "" || p.cursor != 0 {
				t.Fatalf("direct shortcut did not select All devices: menu=%q return=%q cursor=%d", p.menu, p.menuReturn, p.cursor)
			}
			tt.Key(command|ui.Shift, ui.KeyD)
			if p.menu != "" || !p.visible {
				t.Fatalf("second direct shortcut did not toggle send menu closed: menu=%q visible=%v", p.menu, p.visible)
			}

			// Escape closes directly-opened send menu in one step.
			tt.Key(command|ui.Shift, ui.KeyD)
			if p.menu != "send" {
				t.Fatalf("direct shortcut reopen failed: menu=%q", p.menu)
			}
			tt.Key(0, ui.KeyEscape)
			if p.menu != "" || !p.visible {
				t.Fatalf("Escape on direct send menu should close menu: menu=%q visible=%v", p.menu, p.visible)
			}
		})
	}
}

func TestQuickPanelSendToTargetsLiveUpdatesAndLocales(t *testing.T) {
	command := qpCommandMod()

	for _, choice := range []string{"所有设备", "工作电脑", "Linux 工作站", "我的手机", "updated"} {
		t.Run(choice, func(t *testing.T) {
			p := newFixtureQuick(t, "dark", "history")
			var notices []cuemodel.SendNotice
			p.OnSendQueued = func(n cuemodel.SendNotice) { notices = append(notices, n) }
			tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
			t.Cleanup(tt.Close)
			tt.Frame()

			if choice == "updated" {
				if _, err := fixtureSession(p.live.binding).Client.RenamePeer(t.Context(), "windows", api.PeerRename{
					Revision: deviceByID(p.live.binding, "windows").Revision,
					Name:     "办公室电脑",
				}); err != nil {
					t.Fatal(err)
				}
				if err := fixtureSession(p.live.binding).Client.UnpairAt(t.Context(), "phone", deviceByID(p.live.binding, "phone").Revision); err != nil {
					t.Fatal(err)
				}
				proof.WaitView(t, tt, func() bool {
					return deviceByID(p.live.binding, "windows").Name == "办公室电脑" && deviceByID(p.live.binding, "phone") == nil
				})
			}

			entryID := p.active().id
			tt.Key(command|ui.Shift, ui.KeyD)
			if p.menu != "send" {
				t.Fatalf("send menu did not open for %s", choice)
			}
			w, h := p.SatelliteSize()
			sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: true})
			t.Cleanup(sat.Close)
			sat.Frame()

			targetLabel := choice
			if choice == "updated" {
				targetLabel = "办公室电脑"
				if _, ok := sat.AccessByRole(ui.RoleButton, "工作电脑"); ok {
					t.Fatal("stale peer name 工作电脑 remained in send menu")
				}
				if _, ok := sat.AccessByRole(ui.RoleButton, "我的手机"); ok {
					t.Fatal("unpaired peer 我的手机 remained in send menu")
				}
			}

			if err := sat.Click(targetLabel); err != nil {
				t.Fatalf("click %q: %v", targetLabel, err)
			}
			proof.WaitView(t, tt, func() bool { return !p.visible && !p.sending() })

			ops, err := fixtureSession(p.live.binding).Client.Operations(t.Context(), api.OperationsFilter{HistoryID: entryID})
			if err != nil || len(ops) != 1 {
				t.Fatalf("expected one send operation for %s: ops=%+v err=%v", choice, ops, err)
			}
			var gotTargets []string
			for _, st := range ops[0].Targets {
				gotTargets = append(gotTargets, st.TargetID)
			}
			var wantTargets []string
			for _, dev := range p.live.binding.Browse.Sources {
				if dev.ID != "local" && (targetLabel == "所有设备" || dev.Name == targetLabel) {
					wantTargets = append(wantTargets, dev.ID)
				}
			}
			if !slices.Equal(gotTargets, wantTargets) {
				t.Fatalf("send targets for %s = %v, want %v", choice, gotTargets, wantTargets)
			}
			if len(notices) != 1 || notices[0].OperationID != string(ops[0].ID) || notices[0].TargetCount != len(wantTargets) {
				t.Fatalf("send cue notice for %s = %+v, want op=%q count=%d", choice, notices, ops[0].ID, len(wantTargets))
			}
			if len(wantTargets) == 1 && notices[0].TargetName != targetLabel {
				t.Fatalf("single-target send cue name for %s = %q, want %q", choice, notices[0].TargetName, targetLabel)
			}
		})
	}

	// Verify locales translate "所有设备" while preserving user device names verbatim.
	p := newFixtureQuick(t, "light", "history")
	setFixtureLanguage(p.live.binding, "en")
	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Key(command|ui.Shift, ui.KeyD)
	w, h := p.SatelliteSize()
	sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), ui.TesterOptions{Dark: false})
	t.Cleanup(sat.Close)
	sat.Frame()

	if _, ok := sat.AccessByRole(ui.RoleButton, "All devices"); !ok {
		t.Fatalf("expected translated 'All devices' in English send menu, texts=%v", sat.Texts())
	}
	if _, ok := sat.AccessByRole(ui.RoleButton, "工作电脑"); !ok {
		t.Fatalf("expected verbatim device name '工作电脑' in English send menu, texts=%v", sat.Texts())
	}
}

func TestQuickPanelSendToDisabledWhenNoPeersOrLost(t *testing.T) {
	command := qpCommandMod()

	t.Run("no-remote-peers", func(t *testing.T) {
		data := fixtures.Desktop("light")
		data.Status.Peers = nil
		p := &View{queue: fixtureQueue(), theme: "light", visible: true, hovered: -1, keyboard: true}
		openFixtureQuick(t, p, "history", data)
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
		t.Cleanup(tt.Close)
		tt.Frame()

		tt.Key(command|ui.Shift, ui.KeyD)
		if p.menu != "" {
			t.Fatalf("direct send shortcut should not open menu without peers, got %q", p.menu)
		}
		tt.Key(command, ui.KeyK)
		idx := slices.IndexFunc(p.actions(), func(a qpAction) bool { return a.id == "send" })
		if idx < 0 || p.actions()[idx].enabled {
			t.Fatalf("send action should be disabled without peers: %+v", p.actions())
		}
	})

	t.Run("lost-entry", func(t *testing.T) {
		p := newFixtureQuick(t, "light", "history")
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
		t.Cleanup(tt.Close)
		tt.Type("丢失的文件")
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return len(p.rows) == 1 && p.rows[0].lost })

		tt.Key(command|ui.Shift, ui.KeyD)
		if p.menu != "" {
			t.Fatalf("direct send shortcut should not open menu for lost item, got %q", p.menu)
		}
		tt.Key(command, ui.KeyK)
		idx := slices.IndexFunc(p.actions(), func(a qpAction) bool { return a.id == "send" })
		if idx < 0 || p.actions()[idx].enabled {
			t.Fatalf("send action should be disabled for lost item: %+v", p.actions())
		}
	})
}

func TestQuickPanelSendToFailureReentrancyAndStaleGeneration(t *testing.T) {
	command := qpCommandMod()

	newCustomQuick := func(t *testing.T, onSubmit func(http.ResponseWriter, *http.Request)) *View {
		t.Helper()
		data := fixtures.Desktop("light")
		base := demoapi.New(data, "history")
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
				onSubmit(w, r)
				return
			}
			base.ServeHTTP(w, r)
		})
		client := api.NewClientWithHandler(handler)
		p := fixtureLiveQuick(t.Context(), client, "light", nil)
		t.Cleanup(p.live.binding.Events.Close)
		clipboard := &stubQuickPanelClipboard{restore: client.UseHistory}
		p.live.system = quickpanel.New(quickpanel.Options{
			Context: p.live.binding.Context, Client: client, Clipboard: clipboard,
			Platform: &stubQuickPanelPlatform{target: quickpanel.Target{ID: 123, PID: 123, Born: 1}, ownsForeground: true},
			Dispatch: func(apply func()) {
				select {
				case p.live.mergeDone <- apply:
				case <-t.Context().Done():
				}
			},
			Visible: func(visible bool) { p.visible = visible },
		})
		p.live.system.Open()
		waitFixtureQuick(t, p, func() bool { return fixtureQuickReady(p) })
		return p
	}

	t.Run("sync-disabled-keeps-panel-open-without-alert", func(t *testing.T) {
		p := newCustomQuick(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(engine.SubmissionResult{
				RequestID:       "req-disabled",
				Phase:           engineapi.SubmissionCommitted,
				SyncDisposition: engineapi.SyncDisabled,
			})
		})
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Key(command|ui.Shift, ui.KeyD)
		tt.Key(0, ui.KeyEnter)
		proof.WaitView(t, tt, func() bool { return !p.sending() })
		if !p.visible {
			t.Fatal("failed/disabled send must keep Quick Panel open")
		}
		if alert, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
			t.Fatalf("Quick Panel must not render inline alert on send failure: %+v", alert)
		}
	})

	t.Run("reentrancy-anti-flicker-and-stale-generation", func(t *testing.T) {
		started := make(chan struct{}, 2)
		release := make(chan struct{})
		var submits atomic.Int32

		p := newCustomQuick(t, func(w http.ResponseWriter, r *http.Request) {
			submits.Add(1)
			started <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(engine.SubmissionResult{
				RequestID:       "req-ok",
				Phase:           engineapi.SubmissionCommitted,
				SyncDisposition: engineapi.SyncQueued,
			})
		})
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Key(command|ui.Shift, ui.KeyD)
		tt.Key(0, ui.KeyEnter)
		<-started

		// Within 120ms threshold: sendBusy blocks duplicates, but visual controls stay enabled (no 1-frame flash).
		if !p.sending() || p.ShowSendBusy() {
			t.Fatalf("expected sendBusy=true showSendBusy=false immediately, got busy=%v show=%v", p.sending(), p.ShowSendBusy())
		}
		tt.Key(0, ui.KeyEnter)
		if got := submits.Load(); got != 1 {
			t.Fatalf("duplicate Enter during in-flight send submitted %d times, want 1", got)
		}

		// Crossing 120ms threshold enables visual busy state via scheduled deadline.
		tt.Advance(desktopkit.LazyLoadDelay + 10*time.Millisecond)
		if !p.ShowSendBusy() {
			t.Fatal("expected showSendBusy=true after foregroundLoadingIndicatorDelay")
		}

		// Changing selection invalidates the generation; completing the old request must not dismiss the panel.
		p.closeMenu()
		p.SelectRow(1)
		close(release)
		tt.Advance(50 * time.Millisecond)
		if !p.visible {
			t.Fatal("stale send completion dismissed panel after selection changed")
		}
	})
}

func TestQuickPanelSendMenuFitsWithoutOverflowAndWaylandStable(t *testing.T) {
	for _, textZoom := range []int{0, 3} {
		for _, fromMain := range []bool{false, true} {
			p := newFixtureQuick(t, "light", "history")
			p.textZoom = textZoom
			var gotW, gotH int
			p.onUpdate = func() {
				gotW, gotH = p.SatelliteSize()
				p.satelliteWidth, p.satelliteHeight = gotW, gotH
			}
			panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
			t.Cleanup(panel.Close)
			panel.Advance(510 * time.Millisecond)
			p.openSendMenu(fromMain)
			panel.Frame()

			sat := ui.NewTesterWith(p.DrawSatellite, float32(gotW), float32(gotH), ui.TesterOptions{Dark: false})
			t.Cleanup(sat.Close)
			sat.Frame()
			if gotW != p.satelliteWidth || gotH != p.satelliteHeight {
				sat.Resize(float32(p.satelliteWidth), float32(p.satelliteHeight))
				sat.Frame()
				gotW, gotH = p.satelliteWidth, p.satelliteHeight
			}

			actions := p.actions()
			lastLabel := p.actionLabel(actions[len(actions)-1])
			before, ok := sat.Find(lastLabel)
			if !ok {
				t.Fatalf("textZoom=%d fromMain=%v: missing last send target %q", textZoom, fromMain, lastLabel)
			}
			for _, dy := range []float32{200, -200} {
				sat.Scroll(ui.Point{X: float32(gotW) / 2, Y: float32(gotH) / 2}, 0, dy)
				sat.Frame()
				after, ok := sat.Find(lastLabel)
				if !ok || after.Y != before.Y {
					t.Fatalf("textZoom=%d fromMain=%v: send menu overflowed (dy=%v): before=%v after=%v (height=%d)", textZoom, fromMain, dy, before, after, gotH)
				}
			}
		}
	}

	// Wayland stability (L-008): navigating inside the send submenu must never resize, re-anchor, hide, or reshow.
	p := newFixtureQuick(t, "light", "history")
	p.openSendMenu(true)
	var host qpSatelliteHost
	fake := &fakeFlyoutHandle{}
	sync := func() {
		w, h := p.SatelliteSize()
		p.satelliteWidth, p.satelliteHeight = w, h
		b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
		p.satelliteAnchor = b
		host.sync(p.satellitePlacement(), b, w, h, true, func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle {
			return fake
		})
	}
	p.onUpdate = sync
	sync()
	sat := ui.NewTesterWith(p.DrawSatellite, float32(p.satelliteWidth), float32(p.satelliteHeight), ui.TesterOptions{Dark: false})
	t.Cleanup(sat.Close)
	sat.Frame()

	fake.ops = nil
	for range 4 {
		p.navigate(true)
		sat.Frame()
	}
	for range 2 {
		p.navigate(false)
		sat.Frame()
	}
	for _, op := range fake.ops {
		if op != "invalidate" {
			t.Fatalf("unexpected flyout op %q during send menu navigation (ops=%v)", op, fake.ops)
		}
	}
}

func TestQuickPanelSendToScreenshots(t *testing.T) {
	dir := os.Getenv("UNIC_QP_SEND_ARTIFACTS")
	if dir == "" {
		t.Skip("set UNIC_QP_SEND_ARTIFACTS to export Quick Panel Send To screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const scale = 2
	for _, theme := range []string{"light", "dark"} {
		for _, scenario := range []string{"actions", "send"} {
			t.Run(scenario+"-"+theme, func(t *testing.T) {
				p := newFixtureQuick(t, theme, "history")
				opts := ui.TesterOptions{Dark: theme == "dark"}
				history := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, opts)
				t.Cleanup(history.Close)
				history.SetScale(scale)
				history.Advance(510 * time.Millisecond)

				p.openActions()
				if idx := slices.IndexFunc(p.actions(), func(a qpAction) bool { return a.id == "send" }); idx >= 0 {
					p.cursor = idx
				}
				if scenario == "send" {
					p.openSendMenu(true)
				}
				history.Frame()

				w, h := p.SatelliteSize()
				sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), opts)
				t.Cleanup(sat.Close)
				sat.SetScale(scale)
				sat.Frame()
				if nw, nh := p.SatelliteSize(); nw != w || nh != h {
					w, h = nw, nh
					sat.Resize(float32(w), float32(h))
					sat.Frame()
				}

				previewY := int(p.anchor.Y+p.anchor.H/2) - h/2
				top := min(0, previewY)
				bottom := max(qpPanelHeight, previewY+h)
				pad, gap := 16, 8
				canvas := image.NewRGBA(image.Rect(0, 0, (pad*2+qpPanelWidth+gap+w)*scale, (pad*2+bottom-top)*scale))
				backdrop := color.RGBA{235, 236, 239, 255}
				if theme == "dark" {
					backdrop = color.RGBA{20, 21, 24, 255}
				}
				draw.Draw(canvas, canvas.Bounds(), image.NewUniform(backdrop), image.Point{}, draw.Src)
				panelImg, satImg := history.Image(), sat.Image()
				draw.Draw(canvas, panelImg.Bounds().Add(image.Pt(pad*scale, (pad-top)*scale)), panelImg, image.Point{}, draw.Over)
				draw.Draw(canvas, satImg.Bounds().Add(image.Pt((pad+qpPanelWidth+gap)*scale, (pad+previewY-top)*scale)), satImg, image.Point{}, draw.Over)

				outPath := filepath.Join(dir, scenario+"-"+theme+".png")
				f, err := os.Create(outPath)
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, canvas); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
