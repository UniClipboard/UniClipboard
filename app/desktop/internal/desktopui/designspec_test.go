package desktopui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	auditui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/audit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/plugin"
)

func loadDesktopDesignSpec(t *testing.T) *designspec.CompiledSpec {
	t.Helper()
	specDir := filepath.Join("..", "..", "designspec")
	compiled, err := designspec.LoadDir(specDir)
	if err != nil {
		t.Fatalf("failed to compile desktop designspec from %s: %v", specDir, err)
	}
	return compiled
}

func TestDesignSpecLaws(t *testing.T) {
	loadDesktopDesignSpec(t).RunLaws(t, false, renderDesignSpecScene)
}

func TestDesignSpecHoverSweep(t *testing.T) {
	loadDesktopDesignSpec(t).RunHoverSweep(t, false, func(t *testing.T, id, theme string, vp designspec.Viewport) *ui.Tester {
		tt, _ := renderDesignSpecScene(t, id, theme, "zh-CN", vp, 1)
		return tt
	})
}

func newDesignSpecDesktopFixture(t *testing.T, sceneID, theme, locale string) *viewState {
	t.Helper()
	page, subTab, hasSub := strings.Cut(sceneID, ":")
	d := localizedFixtureDesktop(t, page, theme, locale)
	if sceneID == "devices" {
		// Cover peer settings as well as the bare map and local settings.
		d.peers.Select("windows")
	}
	if hasSub {
		switch {
		case sceneID == "devices:map":
			d.peers.ResetNavigation()
		case sceneID == "devices:local":
			d.peers.Select("local")
		case sceneID == "plugins:preview":
			d.plugins.Open(builtinpreview.ID)
		case sceneID == "plugins:market":
			d.plugins.Open("")
			d.live.Market.Loaded = true
			d.live.Market.Catalog.Plugins = []api.MarketplaceEntry{{ID: "fixture.share", Name: "Share", Category: "share", Official: true, Version: "1.0", Summary: "Share a link"}}
		case page == "settings":
			d.settings.Select(subTab)
			if subTab == "shortcuts" {
				if fixtureSession(d.live).Settings.Current().Config.Desktop.Shortcuts == nil {
					d.live.Settings.View().Config.Desktop.Shortcuts = map[string][]string{}
				}
				d.live.Settings.View().Config.Desktop.Shortcuts[desktopkeys.ShowFavorites] = []string{"ctrl+backquote"}
			}
			if subTab == "diagnostics" {
				seedFixtureDiagnostics(d)
			}
		case sceneID == "history:load-failure":
			d.live.Browse.Rows, d.live.Browse.Selected = nil, ""
			d.attachFixture(newStaticLiveState())
			d.live.Browse.Language = locale
			d.live.Browse.ApplyPage(desktopmodel.HistoryPage{Problem: desktopmodel.SearchFailed}, nil)
		case page == "history" && subTab == "tag-editor":
			d.history.OpenTagEditor()
		case page == "history" && subTab == "send-picker":
			d.runKeyboardAction(desktopkeys.Send)
		case page == "history" && subTab == "multi-select":
			d.live.Browse.Layout = "list"
			if len(d.live.Browse.Rows) >= 3 {
				ids := []string{d.live.Browse.Rows[0].ID, d.live.Browse.Rows[1].ID, d.live.Browse.Rows[2].ID}
				d.history.SelectGroup(ids)
				d.live.Browse.Selected = ids[0]
				d.history.OpenDetails()
			}
		case page == "audit" && subTab == "perf":
			base := time.Date(2026, 12, 8, 17, 0, 0, 0, time.Local)
			perf, bg := fixtures.AuditPerfSeededData(base)
			d.live.Events.Close()
			d.audit.SelectPerformance("24h")
			d.audit.Observe(desktopmodel.AuditPage{Performance: desktopmodel.AuditPerformance{
				Loaded: true, Data: perf, BackgroundLoaded: true, Background: bg,
			}})

		}
	}
	return d
}

func renderDesignSpecScene(t *testing.T, sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	d := newDesignSpecDesktopFixture(t, sceneID, theme, locale)
	opts := ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	}
	d.compact = false
	d.sidebarHidden = false
	if sceneID == "audit:timeline" {
		k := desktopkit.Kit{Dark: opts.Dark}
		pal := auditui.NewPalette(k)
		label := d.tr("① Receive · 远端接收")
		const bytesReceived = 5_452_595
		chunks, ms := 6, int64(3990)
		det := &engineapi.AuditTraceDetail{
			Trace: engineapi.AuditTraceSummary{TraceID: "fixture", Origin: "remote", ContentType: "files", SizeBytes: bytesReceived},
			Steps: []engineapi.AuditStep{{Stage: "capture", Type: "receive.admitted", Status: "ok", DurationMs: 81,
				Meta: &engineapi.AuditStepMeta{ReceiveTransfer: &engineapi.AuditReceiveTransfer{
					Route: string(engineapi.RouteRelay), DeliveryMode: string(engineapi.DeliveryLive),
					Relay: &engineapi.AuditReceivePath{Chunks: &chunks, Bytes: bytesReceived, DurationMs: &ms},
				}},
			}},
		}
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(s.Padding(16), s.Background(k.WorkspaceSurface())).Children(func() {
				d.audit.TimelineStage(k, pal, "capture", label, "ok", det, true, false)
			})
		}, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		tt.SetScale(scale)
		tt.Frame()
		stage, ok := tt.AccessByRole(ui.RoleRegion, label)
		if !ok {
			t.Fatal("missing receive stage header")
		}
		x, y := int(stage.Bounds.Center().X*scale), int((stage.Bounds.Y+5)*scale)
		before := tt.Image().RGBAAt(x, y)
		tt.MoveTo(ui.Point{X: stage.Bounds.Center().X, Y: stage.Bounds.Y + 16})
		if tt.Image().RGBAAt(x, y) == before {
			t.Fatal("stage header hover did not paint")
		}
		return tt, d.tr
	}
	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), opts)
	t.Cleanup(tt.Close)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	switch sceneID {
	case "history", "history:tag-editor", "history:send-picker", "history:multi-select":
		waitFixtureHistoryPreviews(t, tt, d)
	case "audit":
		// The hover and geometry baselines include the selected trace's details.
		proof.WaitView(t, tt, func() bool {
			a := fixtureAudit(d.live).Page
			return a.Loaded && !a.Loading && !a.DetailLoading && a.SelectedID != "" &&
				a.Detail != nil && a.Detail.Trace.TraceID == a.SelectedID
		})
		// The toolbar progress line can still be fading out after the requests finish.
		tt.Advance(200 * time.Millisecond)
	}
	if got := d.live.Browse.CurrentLanguage(); got != locale {
		t.Errorf("rendered language %q, want %q", got, locale)
	}
	if sceneID == "history" || sceneID == "plugins:market" {
		if rail, ok := tt.AccessByRole(ui.RoleNavigation, d.tr("工作区")); !ok || rail.Offscreen {
			t.Errorf("missing visible workspace navigation in %s", locale)
		}
	}
	return tt, d.tr
}

func TestDesignSpecInteractions(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	t.Run("contrast", func(t *testing.T) { spec.RunContrastSweep(t, false, renderDesignSpecScene) })

	for _, contract := range spec.Interactions {
		t.Run(contract.ID, func(t *testing.T) {
			switch contract.Action {
			case "history_layout_switch":
				runHistoryLayoutSpec(t, spec, contract)
			case "history_copy":
				runHistoryCopyInteractionSpec(t, contract)
			case "devices_sync_toggle":
				runFastMutationSpec(t, contract, "devices", func(d *viewState, live *viewBinding) {
					live.Busy = true
					live.BusySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			case "settings_sound_toggle":
				runFastMutationSpec(t, contract, "settings", func(d *viewState, live *viewBinding) {
					live.Busy = true
					live.BusySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			case "settings_diagnostics_override":
				runDiagnosticsOverrideInteractionSpec(t, contract)
			default:
				t.Fatalf("unhandled interaction action %q in %s", contract.Action, contract.ID)
			}
		})
	}

	for _, hoverContract := range spec.HoverInteractions {
		t.Run(hoverContract.ID, func(t *testing.T) {
			switch hoverContract.Action {
			case "audit_perf_timeline_hover":
				runAuditPerfTimelineHoverSpec(t, spec, hoverContract)
			default:
				t.Fatalf("unhandled hover interaction action %q in %s", hoverContract.Action, hoverContract.ID)
			}
		})
	}

}

func runAuditPerfTimelineHoverSpec(t *testing.T, spec *designspec.CompiledSpec, contract designspec.HoverInteractionSpec) {
	t.Helper()
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}
	expectedOverlayRole, _ := designspec.ParseRole(contract.OverlayRole)

	for _, theme := range matrix.Themes {
		for _, locale := range matrix.Locales {
			for _, vp := range matrix.Viewports {
				for _, scale := range matrix.Scales {
					scaleTag := fmt.Sprintf("%.0fx", scale)
					name := theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
					t.Run(name, func(t *testing.T) {
						tt, translate := renderDesignSpecScene(t, contract.Scene, theme, locale, vp, scale)
						// Ensure neutral pointer position for the idle baseline.
						tt.MoveTo(ui.Point{X: 1, Y: 1})
						idleImg := designspec.SettleIdleFrame(tt)
						idleNodes := tt.AccessAll()

						// Locate a visible completed (blue) session block on the background timeline.
						targetLabel := "23:45 · " + translate("最近完整时段")
						target, ok := tt.AccessByRole(ui.RoleButton, targetLabel)
						if !ok || target.Offscreen || target.Bounds.W <= 1 || target.Bounds.H <= 1 {
							t.Fatalf("timeline session target %q not found or offscreen", targetLabel)
						}

						// Hover the timeline segment.
						tt.MoveTo(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
						tt.Frame()
						hoverImg := designspec.CloneRGBA(tt.Image())
						hoverNodes := tt.AccessAll()

						// Unhover back to neutral position.
						tt.MoveTo(ui.Point{X: 1, Y: 1})
						tt.Frame()
						restoredImg := designspec.CloneRGBA(tt.Image())
						restoredNodes := tt.AccessAll()

						evalCtx := designspec.EvalContext{
							Scene:    contract.Scene,
							Theme:    theme,
							Locale:   locale,
							Viewport: vp,
							Scale:    scale,
						}
						vs := designspec.EvaluateHoverStability(designspec.HoverStabilityInput{
							SpecID:                contract.ID,
							HoverLaws:             spec.Laws.Hover,
							Context:               evalCtx,
							Target:                target,
							IdleImg:               idleImg,
							HoverImg:              hoverImg,
							RestoredImg:           restoredImg,
							IdleNodes:             idleNodes,
							HoverNodes:            hoverNodes,
							RestoredNodes:         restoredNodes,
							CheckPixelIsolation:   contract.ZeroPixelDiffOutside,
							RequireHoverOverlay:   contract.RequireHoverOverlay,
							ExpectedOverlayRole:   expectedOverlayRole,
							RequireUnhoverRestore: contract.RequireUnhoverRestore,
						})
						if designspec.ShouldSaveShot(shotDir, len(vs) > 0) {
							outImg := hoverImg
							if len(vs) > 0 {
								outImg = designspec.AnnotateImage(hoverImg, vs, scale)
							}
							designspec.SaveShot(t, shotDir, "hover-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+vp.Name+"-"+scaleTag+".png", outImg)
						}
						if len(vs) > 0 {
							t.Fatalf("hover stability violations:\n%s", designspec.FormatViolations(vs))
						}
					})
				}
			}
		}
	}
}

func designFixtureBinding(ctx context.Context, d *viewState, client *api.Client, results chan func()) *viewBinding {
	return fixtureBinding(&fixtureOptions{
		client: client,
		ctx:    ctx,

		jobs:    make(chan func(context.Context) func(), 4),
		results: results,

		items: map[string]api.HistoryItem{},

		loaded: true,
		key:    d.live.Browse.QueryKey(),
	})
}

func runFastMutationSpec(t *testing.T, contract designspec.InteractionSpec, page string, trigger func(*viewState, *viewBinding)) {
	t.Helper()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, page, theme)
			if page == "devices" {
				// The map captures the workspace's busy state when its host is bound.
				// Keep that binding and freeze service updates for the measured frames.
				d.live.Events.Close()
				d.peers.Select("windows")
			} else {
				section := d.settings.Section()
				d.attachFixture(designFixtureBinding(t.Context(), d, api.NewClient("/nonexistent-test-sock"), nil))
				d.bindSettingsSessions()
				d.settings.Select(section)
			}
			live := d.live
			defer live.Owner.Close()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			t.Cleanup(tt.Close)
			beforeImg := designspec.SettleIdleFrame(tt)
			if page == "devices" {
				visibleDeviceControl(t, tt, ui.RoleSwitch, "同步 跨网络同步")
			}
			beforeNodes := tt.AccessAll()

			trigger(d, live)
			d.publishView()
			tt.Frame()
			afterImg := designspec.CloneRGBA(tt.Image())
			afterNodes := tt.AccessAll()

			evalCtx := designspec.EvalContext{
				Scene:    page,
				Theme:    theme,
				Locale:   d.live.Browse.CurrentLanguage(),
				Viewport: vp,
				Scale:    1,
			}
			vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
				Contract:    contract,
				Context:     evalCtx,
				BeforeImg:   beforeImg,
				AfterImg:    afterImg,
				BeforeNodes: beforeNodes,
				AfterNodes:  afterNodes,
				AfterTexts:  tt.Texts(),
			})
			// Slow-window phase (>=120ms): busy cues allowed, zero bounds shift or unmount.
			live.BusySince = time.Now().Add(-250 * time.Millisecond)
			d.publishView()
			tt.Frame()
			vs = append(vs, designspec.EvaluateSlowWindowStability(contract, evalCtx, beforeNodes, tt.AccessAll())...)
			// Resolved first frame: clear busy and verify immediate clean state.
			live.Busy = false
			live.BusySince = time.Time{}
			d.publishView()
			tt.Frame()
			vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), !live.ShowBusy(), "busy cleared")...)
			if len(vs) > 0 {
				t.Fatalf("interaction stability violations:\n%s", designspec.FormatViolations(vs))
			}
		})
	}
}

func runHistoryCopyInteractionSpec(t *testing.T, contract designspec.InteractionSpec) {
	t.Helper()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			d.live.Notice = "已复制"
			selected := d.live.Browse.Current()
			if selected == nil {
				t.Fatal("expected selected demo entry")
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			live := designFixtureBinding(ctx, d, api.NewClient("/nonexistent-test-sock"), nil)
			live.Browse.Items[selected.ID] = api.HistoryItem{ID: selected.ID, Kind: "text"}
			seedFixtureDetail(live, *selected)
			live.actions = []api.Action{{
				Key:         "example.texttools/upper",
				PluginID:    "example.texttools",
				Title:       "转大写",
				Accepts:     []string{"text"},
				Placements:  []string{plugin.ActionPlacementHistoryToolbar},
				PostActions: []string{plugin.ActionPostCopy},
			}}
			section := d.settings.Section()
			d.attachFixture(live)
			d.bindSettingsSessions()
			d.settings.Select(section)
			defer live.Owner.Close()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			beforeImg := designspec.SettleIdleFrame(tt)
			beforeNodes := tt.AccessAll()

			// Trigger fast-path copy mutation (< 120ms window).
			d.history.Copy()
			live.BusySince = time.Now().Add(30 * time.Second)
			tt.Frame()
			afterImg := designspec.CloneRGBA(tt.Image())
			afterNodes := tt.AccessAll()

			evalCtx := designspec.EvalContext{
				Scene:    "history",
				Theme:    theme,
				Locale:   d.live.Browse.CurrentLanguage(),
				Viewport: vp,
				Scale:    1,
			}
			vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
				Contract:    contract,
				Context:     evalCtx,
				BeforeImg:   beforeImg,
				AfterImg:    afterImg,
				BeforeNodes: beforeNodes,
				AfterNodes:  afterNodes,
				AfterTexts:  tt.Texts(),
			})
			// Slow-window phase (>=120ms): busy cues allowed, zero bounds shift or unmount.
			live.BusySince = time.Now().Add(-250 * time.Millisecond)
			tt.Frame()
			vs = append(vs, designspec.EvaluateSlowWindowStability(contract, evalCtx, beforeNodes, tt.AccessAll())...)
			// Resolved first frame: clear busy and confirm immediate state.
			live.Busy = false
			live.BusySince = time.Time{}
			tt.Frame()
			vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), !live.ShowBusy(), "copy completed")...)
			if len(vs) > 0 {
				t.Fatalf("interaction stability violations:\n%s", designspec.FormatViolations(vs))
			}
		})
	}
}

func seedFixtureDiagnostics(d *viewState) {
	if d.live != nil {
		d.live.Settings.View().Config.Telemetry.Enabled = true
		d.live.Settings.View().Config.Telemetry.Logs.Enabled = true
		d.live.Settings.View().Config.Telemetry.Metrics.Enabled = true
		d.live.Settings.View().Config.Telemetry.Traces.Enabled = true
		d.live.Settings.View().Config.Telemetry.Analytics.Enabled = true
		d.live.Settings.View().Config.Logging.Level = "info"
		d.live.Settings.View().Config.Telemetry.Logs.Level = "warn"
	}
	d.live.Diagnostics.Loaded = true
	d.live.Diagnostics.NextRead = time.Now().Add(time.Hour)
	d.live.Diagnostics.Failed = false
	d.live.Diagnostics.Levels = observability.LogLevelState{
		Local:  observability.LevelState{Effective: "info"},
		Remote: observability.LevelState{Effective: "warn"},
	}
	d.live.Diagnostics.Telemetry = observability.TelemetryState{
		Effective: true,
		Logs:      observability.SignalState{State: "degraded", Dropped: 0},
		Metrics:   observability.SignalState{State: "degraded", Dropped: 0},
		Traces:    observability.SignalState{State: "degraded", Dropped: 0},
		Analytics: observability.AnalyticsState{SignalState: observability.SignalState{State: "degraded", Dropped: 0}},
	}
	d.live.Diagnostics.Export = func(context.Context) (string, error) { return "/tmp/unic-diag.zip", nil }
	d.live.Diagnostics.OpenLogs = func(context.Context) error { return nil }
}

func runDiagnosticsOverrideInteractionSpec(t *testing.T, contract designspec.InteractionSpec) {
	t.Helper()
	scales := []float32{1}
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" {
		scales = []float32{1, 2}
	}
	for _, theme := range []string{"light", "dark"} {
		for _, scale := range scales {
			name := fmt.Sprintf("%s/%.0fx", theme, scale)
			t.Run(name, func(t *testing.T) {
				expMs := time.Now().Add(15 * time.Minute).UnixMilli()
				updatedLevels := observability.LogLevelState{
					Local:  observability.LevelState{Effective: "debug", Expires: &expMs},
					Remote: observability.LevelState{Effective: "warn"},
				}
				mux := http.NewServeMux()
				mux.HandleFunc("PUT /v1/diagnostics/log-level", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(updatedLevels)
				})
				mux.HandleFunc("GET /v1/diagnostics/log-level", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(updatedLevels)
				})
				mux.HandleFunc("GET /v1/diagnostics/telemetry", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(observability.TelemetryState{
						Effective: true,
						Logs:      observability.SignalState{State: "degraded", Dropped: 0},
						Metrics:   observability.SignalState{State: "degraded", Dropped: 0},
						Traces:    observability.SignalState{State: "degraded", Dropped: 0},
						Analytics: observability.AnalyticsState{SignalState: observability.SignalState{State: "degraded", Dropped: 0}},
					})
				})

				d := newFixtureDesktop(t, "settings", theme)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				live := designFixtureBinding(ctx, d, api.NewClientWithHandler(mux), make(chan func(), 1))
				fixtureSession(live).Settings.Observe(*fixtureSession(d.live).Settings.Current())
				d.attachFixture(live)
				d.bindSettingsSessions()
				d.settings.Select("diagnostics")
				defer live.Owner.Close()
				seedFixtureDiagnostics(d)

				vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
				var view *ui.Context
				tt := ui.NewTesterWith(func() {
					view = ui.Current()
					d.view()
				}, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
					Dark:        theme == "dark",
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				t.Cleanup(tt.Close)
				if scale != 1 {
					tt.SetScale(scale)
				}
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				beforeImg := designspec.SettleIdleFrame(tt)
				beforeNodes := tt.AccessAll()

				// Locate the local log-level row's "临时调试 15m" button (topmost match).
				var targetBtn ui.AccessInfo
				found := false
				for _, n := range beforeNodes {
					if n.Role == ui.RoleButton && n.Name == d.tr("临时调试 15m") && !n.Offscreen {
						if !found || n.Bounds.Y < targetBtn.Bounds.Y {
							targetBtn = n
							found = true
						}
					}
				}
				if !found {
					t.Fatalf("could not find visible %q button in settings:diagnostics", d.tr("临时调试 15m"))
				}
				// The local log-level row spans horizontally across the right-hand settings content pane.
				rowRect := ui.Rect{
					X: 270,
					Y: targetBtn.Bounds.Y - 26,
					W: float32(vp.Width) - 270,
					H: targetBtn.Bounds.H + 52,
				}
				// Active debug overrides also intentionally light up status dots on the
				// "设置" rail button and "诊断与隐私" nav item; allow only those exact controls
				// on the resolved frame while enforcing strict 0-pixel-diff everywhere else.
				resolvedAllowed := []ui.Rect{rowRect}
				for _, n := range beforeNodes {
					if (n.Role == ui.RoleButton && n.Name == d.tr("设置")) ||
						(n.Role == ui.RoleListItem && n.Name == d.tr("诊断与隐私")) {
						resolvedAllowed = append(resolvedAllowed, n.Bounds)
					}
				}

				evalCtx := designspec.EvalContext{
					Scene:    contract.Scene,
					Theme:    theme,
					Locale:   d.live.Browse.CurrentLanguage(),
					Viewport: vp,
					Scale:    scale,
				}

				// Trigger the localized log-level override mutation.
				d.settings.SetDiagnosticsOverrideAt(view.Now(), "local", false)
				d.publishView()

				// 1. Fast-window (<120ms): zero flicker, zero unrelated Disabled flips, zero spinner.
				tt.Frame()
				fastImg := designspec.CloneRGBA(tt.Image())
				fastNodes := tt.AccessAll()
				vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     fastImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   fastNodes,
					AfterTexts:   tt.Texts(),
					AllowedRects: []ui.Rect{targetBtn.Bounds},
					TargetRole:   targetBtn.Role,
					TargetName:   targetBtn.Name,
					TargetBounds: targetBtn.Bounds,
				})

				// 2. Slow-window (>=120ms): only the clicked button may show busy/spinner;
				// unrelated switches, refresh button, other log row, and file buttons must stay untouched.
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
				slowImg := designspec.CloneRGBA(tt.Image())
				slowNodes := tt.AccessAll()
				// Allow only targetBtn's own elevation shadow halo (4 DIP) in slow-window;
				// the adjacent Select dropdown sits 8 DIP to the left and stays strictly outside.
				targetAllowed := ui.Rect{
					X: targetBtn.Bounds.X - 4,
					Y: targetBtn.Bounds.Y - 4,
					W: targetBtn.Bounds.W + 8,
					H: targetBtn.Bounds.H + 8,
				}
				vs = append(vs, designspec.EvaluateLocalizedSlowWindowStability(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     slowImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   slowNodes,
					AfterTexts:   tt.Texts(),
					AllowedRects: []ui.Rect{targetAllowed},
					TargetRole:   targetBtn.Role,
					TargetName:   targetBtn.Name,
					TargetBounds: targetBtn.Bounds,
				})...)

				// 3. Resolved frame: execute the real queued worker job + apply callback,
				// then render two frames to also catch any cascading refreshDiagnostics().
				select {
				case job := <-fixtureSession(live).Jobs:
					if apply := job(ctx); apply != nil {
						fixtureSession(live).Results <- apply
						live.Owner.Post()
					}
				default:
					t.Fatal("expected setDiagnosticsOverride to enqueue a worker job")
				}
				tt.Frame()
				tt.Frame()
				resolvedImg := designspec.CloneRGBA(tt.Image())
				resolvedNodes := tt.AccessAll()
				_, hasResetBtn := tt.AccessByRole(ui.RoleButton, d.tr("恢复默认"))
				vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), hasResetBtn, "local debug override applied")...)
				vs = append(vs, designspec.EvaluateResolvedPixelIsolation(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     resolvedImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   resolvedNodes,
					AllowedRects: resolvedAllowed,
				})...)

				if len(vs) > 0 {
					t.Fatalf("diagnostics localized override stability violations:\n%s", designspec.FormatViolations(vs))
				}
			})
		}
	}
}

func TestDesignSpecStateStability(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	if !spec.Laws.StateStability.Enabled {
		t.Fatal("state_stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, contract := range spec.StateInteractions {
		if designspec.PanelScene(contract.Scene) {
			continue
		}
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, vp := range matrix.Viewports {
					name := contract.ID + "/" + theme + "/" + locale + "/" + vp.Name
					t.Run(name, func(t *testing.T) {
						switch contract.Action {
						case "devices_peer_update_notice":
							runDevicesPeerUpdateStateStability(t, spec, contract, theme, locale, vp, shotDir)
						default:
							t.Fatalf("unknown state stability action %q in %s", contract.Action, contract.ID)
						}
					})
				}
			}
		}
	}
}

func runDevicesPeerUpdateStateStability(
	t *testing.T,
	spec *designspec.CompiledSpec,
	contract designspec.StateInteractionSpec,
	theme, locale string,
	vp designspec.Viewport,
	shotDir string,
) {
	t.Helper()
	d := localizedFixtureDesktop(t, "devices", theme, locale)
	d.live.Events.Close()

	// Select the first remote peer device (non-local).

	d.peers.Select(setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status: engineapi.SyncCompatibilityMatch,
	}))

	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.Frame()
	baselineNodes := designspec.LayoutBounds(t, tt, tt.AccessAll())

	// Transition peer into SyncCompatibilityUpdatePeer (needs peer update).
	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status: engineapi.SyncCompatibilityUpdatePeer,
	})
	d.publishView()
	tt.Frame()
	statefulNodes := designspec.LayoutBounds(t, tt, tt.AccessAll())

	evalCtx := designspec.EvalContext{
		Scene:    contract.Scene,
		Theme:    theme,
		Locale:   locale,
		Viewport: vp,
		Scale:    1,
	}
	vs := designspec.EvaluateStateHeightStability(designspec.StateStabilityInput{
		SpecID:        contract.ID,
		StateLaws:     spec.Laws.StateStability,
		Context:       evalCtx,
		Transition:    contract.Action,
		BaselineNodes: baselineNodes,
		StatefulNodes: statefulNodes,
	})
	if designspec.ShouldSaveShot(shotDir, len(vs) > 0) {
		outImg := tt.Image()
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(outImg, vs, 1)
		}
		designspec.SaveShot(t, shotDir, "state-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+vp.Name+".png", outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("state height stability violations:\n%s", designspec.FormatViolations(vs))
	}
}

func TestDesignSpecPopupStability(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	if !spec.Laws.PopupStability.Enabled {
		t.Fatal("popup_stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, contract := range spec.PopupInteractions {
		for _, theme := range matrix.Themes {
			for _, scale := range matrix.Scales {
				for _, locale := range matrix.Locales {
					for _, vp := range matrix.Viewports {
						name := fmt.Sprintf("%s/%s/%s/%s/%gx", contract.ID, theme, locale, vp.Name, scale)
						t.Run(name, func(t *testing.T) {
							switch contract.Action {
							case "history_list_context_menu_scroll":
								runHistoryContextMenuScrollStability(t, spec, contract, "list", theme, locale, vp, scale, shotDir)
							case "history_grid_context_menu_scroll":
								runHistoryContextMenuScrollStability(t, spec, contract, "grid", theme, locale, vp, scale, shotDir)
							case "select_reclick":
								runSelectReclick(t, contract, designspec.EvalContext{
									Scene: contract.Scene, Theme: theme, Locale: locale, Viewport: vp, Scale: scale,
								}, shotDir)
							default:
								t.Fatalf("unknown popup stability action %q in %s", contract.Action, contract.ID)
							}
						})
					}
				}
			}
		}
	}
}

func runSelectReclick(t *testing.T, contract designspec.PopupInteractionSpec, ctx designspec.EvalContext, shotDir string) {
	d := newDesignSpecDesktopFixture(t, ctx.Scene, ctx.Theme, ctx.Locale)
	d.live.Events.Close()
	tt := ui.NewTesterWith(func() { d.view() }, float32(ctx.Viewport.Width), float32(ctx.Viewport.Height), ui.TesterOptions{Dark: ctx.Theme == "dark"})
	t.Cleanup(tt.Close)
	tt.SetScale(ctx.Scale)
	tt.Frame()
	control := func(role ui.AccessRole, label string) ui.AccessInfo {
		t.Helper()
		n, ok := tt.AccessByRole(role, label)
		if !ok || n.Offscreen || n.Disabled {
			t.Fatalf("[%s] missing enabled %q in %s", contract.ID, label, ctx.Scene)
		}
		return n
	}
	label := d.tr("界面语言")
	if ctx.Scene == "settings:shortcuts" {
		tt.ClickAt(control(ui.RoleButton, d.tr("录制快捷键")+" +").Bounds.Center())
		tt.ClickAt(control(ui.RoleToggleButton, d.tr("长按")).Bounds.Center())
		key := "Alt"
		if runtime.GOOS == "darwin" {
			key = "Cmd"
		}
		tt.ClickAt(control(ui.RoleButton, fmt.Sprintf(d.tr("%s · %s 秒"), key, "0.5")).Bounds.Center())
		label = d.tr("按键")
	}
	// Keep the same hover state on both sides of the list and let both the
	// popover (150 ms) and its chevron (200 ms) finish animating.
	const settle = 250 * time.Millisecond
	trigger := func() ui.AccessInfo { return control(ui.RolePopUpButton, label) }
	tt.Advance(settle)
	initial := trigger()
	point := initial.Bounds.Center()
	tt.MoveTo(point)
	tt.Advance(settle)
	before := tt.Image()
	tt.ClickAt(point)
	tt.Advance(settle)
	list := control(ui.RoleList, label)
	if initial.Expanded || !trigger().Expanded || !list.Selectable || len(proof.PopupEntries(tt)) == 0 {
		t.Fatalf("[%s] first click did not expand a visible listbox", contract.ID)
	}
	opened := tt.Image()

	// Focus can move back to the trigger on press, before click fires on release.
	tt.PressButton(point, 0, 1)
	tt.Advance(50 * time.Millisecond)
	pressed := trigger().Expanded
	tt.ReleaseButton(point, 0)
	released := trigger().Expanded
	tt.Advance(settle)
	final := trigger()
	closed := tt.Image()
	_, visible := tt.AccessByRole(ui.RoleList, label)
	t.Logf("second click expanded on press=%t release=%t settled=%t, list=%v", pressed, released, final.Expanded, list.Bounds)
	vs := designspec.EvaluateSelectReclickPixels(contract, ctx, list.Bounds, before, opened, closed)
	if released || final.Expanded || visible || final.Bounds != initial.Bounds || final.Value != initial.Value {
		vs = append(vs, designspec.Violation{
			SpecID: contract.ID, Context: ctx, Highlight: &initial.Bounds,
			Summary: "Clicking the expanded trigger must dismiss only its listbox and preserve its value and position.",
			Details: []string{fmt.Sprintf("expanded on release=%t settled=%t list visible=%t value=%q -> %q", released, final.Expanded, visible, initial.Value, final.Value)},
			Hint:    "Keep the trigger and its listbox in the same focus scope so one click toggles only once.",
		})
	}
	if designspec.ShouldSaveShot(shotDir, len(vs) != 0) {
		base := fmt.Sprintf("%s-%s-%s-%s-%gx", contract.ID, ctx.Theme, ctx.Locale, ctx.Viewport.Name, ctx.Scale)
		designspec.SaveShot(t, shotDir, base+"-before.png", before)
		designspec.SaveShot(t, shotDir, base+"-open.png", opened)
		designspec.SaveShot(t, shotDir, base+"-closed.png", closed)
		if len(vs) != 0 {
			designspec.SaveShot(t, shotDir, base+"-failure.png", designspec.AnnotateImage(closed, vs, ctx.Scale))
		}
	}
	if len(vs) != 0 {
		t.Fatal(designspec.FormatViolations(vs))
	}
	tt.ClickAt(point)
	tt.Advance(settle)
	if !trigger().Expanded || !control(ui.RoleList, label).Selectable {
		t.Fatalf("[%s] third click did not reopen the listbox", contract.ID)
	}
}

func newScrollableHistory(t *testing.T, layout, theme, locale string) *viewState {
	t.Helper()
	d := localizedFixtureDesktop(t, "history", theme, locale)
	d.live.Events.Close()
	d.live.Browse.Layout = layout
	// Populate enough entries across two groups so the list/grid is genuinely scrollable.
	base := d.live.Browse.Rows[0]
	now := time.Now()
	entries := make([]browse.Entry, 0, 24)
	for i := range 24 {
		e := base
		e.ID = fmt.Sprintf("scroll-item-%02d", i+1)
		e.Title = fmt.Sprintf("Clipboard item %02d for scroll context menu gate", i+1)
		e.Preview = fmt.Sprintf("Preview excerpt %02d — deterministic scroll test row", i+1)
		if i < 4 {
			e.LastSeenAt = now.Add(-time.Duration(i*5) * time.Minute).UnixMilli()
			e.Date = "今天 09:00"
		} else {
			e.LastSeenAt = now.Add(-24*time.Hour - time.Duration(i*5)*time.Minute).UnixMilli()
			e.Date = "昨天 18:00"
		}
		e.Pinned = i == 0
		entries = append(entries, e)
	}
	d.live.Browse.Rows = entries
	d.live.Browse.Selected = entries[0].ID
	d.history.Select(entries[0].ID)
	return d
}

func runHistoryContextMenuScrollStability(
	t *testing.T,
	spec *designspec.CompiledSpec,
	contract designspec.PopupInteractionSpec,
	layout, theme, locale string,
	vp designspec.Viewport,
	scale float32,
	shotDir string,
) {
	t.Helper()
	d := newScrollableHistory(t, layout, theme, locale)
	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()

	baselineImg := designspec.CloneRGBA(tt.Image())
	baselineNodes := designspec.LayoutBounds(t, tt, tt.AccessAll())
	itemNode, listRect := findHistoryScrollTarget(t, baselineNodes, layout)
	anchor := itemNode.Bounds.Center()

	// Open context menu on the first history item.
	tt.RightClickAt(anchor)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	openedImg := designspec.CloneRGBA(tt.Image())
	openedNodes := designspec.LayoutBounds(t, tt, tt.AccessAll())

	// Scroll the list/grid down from an uncovered point inside the list viewport
	// while the context menu is open, then simulate a real-world scroll prefetch
	// / contentSerial update that rebuilds historyList.
	scrollPt := ui.Point{X: listRect.X + 24, Y: listRect.Y + listRect.H - 40}
	tt.Scroll(scrollPt, 0, 180)
	tt.Frame()
	d.live.Browse.ContentRevision++
	d.publishView()
	tt.Frame()
	afterScrollImg := designspec.CloneRGBA(tt.Image())
	afterScrollNodes := designspec.LayoutBounds(t, tt, tt.AccessAll())

	// Also verify pure background rebuild without scrolling on a fresh instance
	// so baseline pixels align 1:1 with the un-scrolled frame.
	d2 := newScrollableHistory(t, layout, theme, locale)
	tt2 := ui.NewTesterWith(func() { d2.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt2.Close)
	if scale != 1 {
		tt2.SetScale(scale)
	}
	tt2.Frame()
	tt2.RightClickAt(anchor)
	tt2.Advance(200 * time.Millisecond)
	tt2.Frame()
	d2.live.Browse.ContentRevision++
	d2.publishView()
	tt2.Frame()
	afterRebuildImg := designspec.CloneRGBA(tt2.Image())
	afterRebuildNodes := designspec.LayoutBounds(t, tt2, tt2.AccessAll())

	evalCtx := designspec.EvalContext{
		Scene:    contract.Scene,
		Theme:    theme,
		Locale:   locale,
		Viewport: vp,
		Scale:    scale,
	}
	vs := designspec.EvaluatePopupScrollStability(designspec.PopupScrollStabilityInput{
		Contract:           contract,
		Laws:               spec.Laws.PopupStability,
		Context:            evalCtx,
		AnchorPoint:        anchor,
		BaselineImg:        baselineImg,
		OpenedImg:          openedImg,
		OpenedNodes:        openedNodes,
		AfterScrollImg:     afterScrollImg,
		AfterScrollNodes:   afterScrollNodes,
		AllowedScrollRects: []ui.Rect{listRect},
		AfterRebuildImg:    afterRebuildImg,
		AfterRebuildNodes:  afterRebuildNodes,
	})
	if designspec.ShouldSaveShot(shotDir, len(vs) > 0) {
		outImg := afterScrollImg
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(outImg, vs, scale)
		}
		designspec.SaveShot(t, shotDir, fmt.Sprintf("popup-%s-%s-%s-%s-%gx.png", strings.ToLower(contract.ID), theme, locale, vp.Name, scale), outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("popup scroll/rebuild stability violations:\n%s", designspec.FormatViolations(vs))
	}
}

func findHistoryScrollTarget(t *testing.T, nodes []ui.AccessInfo, layout string) (ui.AccessInfo, ui.Rect) {
	t.Helper()
	var item ui.AccessInfo
	foundItem := false
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if strings.Contains(n.Name, "Clipboard item 01") {
			item = n
			foundItem = true
			break
		}
	}
	if !foundItem {
		t.Fatalf("history %s fixture missing Clipboard item 01", layout)
	}
	center := item.Bounds.Center()
	var container ui.Rect
	foundContainer := false
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if n.Role != ui.RoleList && n.Role != ui.RoleScroll {
			continue
		}
		if center.X >= n.Bounds.X && center.X <= n.Bounds.X+n.Bounds.W &&
			center.Y >= n.Bounds.Y && center.Y <= n.Bounds.Y+n.Bounds.H {
			if !foundContainer || (n.Bounds.W*n.Bounds.H < container.W*container.H) {
				container = n.Bounds
				foundContainer = true
			}
		}
	}
	if !foundContainer {
		t.Fatalf("history %s fixture missing scroll/list container enclosing item %+v", layout, item.Bounds)
	}
	return item, container
}
