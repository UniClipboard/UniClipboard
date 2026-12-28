package desktopui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestHistoryToolbarFollowsLiveLanguage(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Desktop.Language = ""
	desktop := openFixtureDesktop(t, "history", data)
	desktop.SetPreferredLanguages([]string{"en"})
	d := desktop.d
	view := ui.NewTester(desktop.View, 1100, 720)
	if _, ok := view.AccessByRole(ui.RoleComboBox, "Search history"); !ok {
		t.Fatal("history search did not use the English fallback")
	}

	d.editSettings(settings.Editor{}.Language("zh-CN"))
	proof.WaitView(t, view, func() bool { return !d.live.Busy && d.live.Browse.CurrentLanguage() == "zh-CN" })
	if _, ok := view.AccessByRole(ui.RoleComboBox, "搜索历史"); !ok {
		t.Fatal("mounted history search did not switch to the configured language")
	}
}

// Failure inventory: missing catalogue entries; lost format arguments;
// translated content, device names, tags or filter IDs; stale navigation after
// switching; unsupported persisted languages; selection not applied;
// a nested page silently drops out of translation checks or a test key leaks in.
func scenarioI18n(t *testing.T) {
	t.Run("nested-sources", checkNestedTranslations)
	cmd := exec.CommandContext(t.Context(), "go", "run", "./tools/i18ncheck")
	cmd.Dir = "../../../.."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("desktop i18n check failed: %v\n%s", err, output)
	}
	for _, skin := range []string{"boardui"} {
		for _, theme := range []string{"light", "dark"} {
			for _, language := range []struct{ code, general, history, native, auditTitle string }{
				{"zh-CN", "通用", "资料库", "简体中文", "复制生命周期追踪"},
				{"en", "General", "Library", "English", "Clipboard Lifecycle Traces"},
				{"ja", "一般", "ライブラリ", "日本語", "クリップボードのライフサイクルトレース"},
				{"pt-BR", "Geral", "Biblioteca", "Português (Brasil)", "Rastreamentos da área de transferência"},
				{"ru", "Общие", "Библиотека", "Русский", "Трассировки буфера обмена"},
				{"de", "Allgemein", "Bibliothek", "Deutsch", "Ablaufverfolgung der Zwischenablage"},
			} {
				t.Run(skin+"/"+theme+"/"+language.code, func(t *testing.T) {
					trace := engineapi.AuditTraceSummary{
						TraceID: "i18n-audit-trace", Kind: "copy", Origin: "local_system",
						SourceAppName: "示例应用", ContentType: "text", CreatedMs: time.Now().UnixMilli(),
						Stages: engineapi.AuditStageSummary{Capture: "ok"},
					}
					data := fixtures.Desktop(theme)
					data.AuditTraces = []engineapi.AuditTraceDetail{{Trace: trace}}
					d := openFixtureDesktop(t, "settings", data).d
					tt := ui.NewTesterWith(func() { d.view() }, 1100, 760, ui.TesterOptions{Dark: theme == "dark"})
					proof.Capture(t, tt)
					target, ok := tt.AccessByRole(ui.RolePopUpButton, "界面语言")
					if !ok {
						t.Fatal("language selector missing")
					}
					point := target.Bounds.Center()
					// Refresh with the pointer held and again with the menu open.
					tt.Press(point, 0)
					d.publishView()
					tt.Frame()
					tt.Release(point)
					d.publishView()
					tt.Frame()

					choice, ok := tt.AccessByRole(ui.RoleListItem, language.native)
					if !ok || choice.Offscreen {
						t.Fatalf("language option %q missing after view update", language.native)
					}
					tt.ClickAt(choice.Bounds.Center())
					proof.WaitView(t, tt, func() bool { return !d.live.Busy && d.live.Browse.CurrentLanguage() == language.code })
					for id, source := range map[string]string{
						"builtin:text": "文本", "builtin:image": "图片", "builtin:files": "文件", "builtin:folder": "文件夹",
						"builtin:link": "链接", "builtin:email": "邮箱地址", "builtin:color": "颜色", "builtin:version": "版本号",
						"builtin:uuid": "UUID", "builtin:ipv4": "IPv4 地址",
					} {
						if tag := d.live.Browse.TagByID(id); tag == nil || !tag.Builtin || d.live.Browse.TagLabel(id) != d.tr(source) {
							t.Fatalf("builtin label/identity mismatch: %s", id)
						}
					}
					if !tt.HasText(language.general) {
						t.Fatalf("missing settings navigation: %s", language.general)
					}
					t.Run("settings", func(t *testing.T) {
						proof.Capture(t, tt)
						if !tt.HasText(d.tr("界面语言")) {
							t.Fatal("localized language setting missing")
						}
						// Failures: duplicate visible switch captions; missing
						// accessible name; mouse or keyboard no longer toggles.
						for _, item := range []struct {
							label string
							value func() bool
						}{
							{"登录时启动", func() bool { return fixtureSession(d.live).Settings.Current().Config.Desktop.LaunchAtLogin }},
							{"后台启动", func() bool { return fixtureSession(d.live).Settings.Current().Config.Desktop.StartInBackground }},
						} {
							label := d.tr(item.label)
							count := 0
							for _, text := range tt.Texts() {
								if text == label {
									count++
								}
							}
							// Texts includes the accessible switch name in addition
							// to the visible row caption; a drawn duplicate adds a third.
							if count != 2 {
								t.Fatalf("expected row caption plus accessible switch name for %s, got %d", label, count)
							}
							sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
							if !ok {
								t.Fatalf("switch accessible name missing: %s", label)
							}
							if sw.Bounds.W > 56 {
								t.Fatalf("switch contains extra visible content: %s (%g points)", label, sw.Bounds.W)
							}
							before := item.value()
							x, y := sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2
							tt.Press(ui.Point{X: x, Y: y}, 0)
							// A background refresh can publish while the pointer is held.
							d.publishView()
							tt.Frame()
							tt.Release(ui.Point{X: x, Y: y})
							settleFixtureHistory(t, tt, d)
							if item.value() == before {
								t.Fatalf("switch click failed: %s", label)
							}
							tt.Key(0, ui.KeySpace)
							settleFixtureHistory(t, tt, d)
							if item.value() != before {
								t.Fatalf("switch keyboard failed: %s", label)
							}
						}

					})
					if err := tt.Click(d.tr("历史")); err != nil {
						t.Fatal(err)
					}
					tt.Advance(400 * time.Millisecond)
					if !tt.HasText(language.history) {
						t.Fatalf("missing library: %s", language.history)
					}
					if !slices.ContainsFunc(d.live.Browse.Rows, func(e browse.Entry) bool { return e.ID == "note" && e.Title == "周一产品讨论" }) {
						t.Fatal("history title changed")
					}
					if dev, tag := d.live.deviceByID("windows"), d.live.Browse.TagByID("工作"); dev == nil || dev.Name != "工作电脑" || tag == nil || tag.Name != "工作" {
						t.Fatal("device or tag name changed")
					}
					if err := tt.Click(d.tr("搜索历史")); err != nil {
						t.Fatal(err)
					}
					tt.Type("/file")
					if err := tt.Click(d.tr("文件")); err != nil {
						t.Fatal(err)
					}
					settleFixtureHistory(t, tt, d)
					if d.live.Browse.Search.KindLabel() != "文件" || len(d.live.Browse.VisibleRows()) != 1 || d.live.Browse.VisibleRows()[0].ID != "files" {
						t.Fatal("localized filter changed internal identity")
					}
					if strings.Contains(fmt.Sprintf(d.tr("已选择 %d 项"), 2), "%!") {
						t.Fatal("invalid formatted label")
					}
					t.Run("audit", func(t *testing.T) {
						if err := tt.Click(d.tr("审计日志")); err != nil {
							t.Fatal(err)
						}
						proof.WaitView(t, tt, func() bool { return tt.HasText(d.audit.TraceTitle(trace)) })
						if err := tt.Click(d.audit.TraceTitle(trace)); err != nil {
							t.Fatal(err)
						}
						proof.WaitView(t, tt, func() bool { return tt.HasText(d.tr("① Capture · 本机捕获")) })
						for _, label := range []string{language.auditTitle, d.tr("阶段证据时间线"), d.tr("① Capture · 本机捕获")} {
							if !tt.HasText(label) {
								t.Fatalf("missing audit label: %s", label)
							}
						}
						if !tt.HasText(d.audit.TraceTitle(trace)) || !strings.Contains(d.audit.TraceTitle(trace), trace.SourceAppName) {
							t.Fatal("audit source application name changed")
						}
						proof.Capture(t, tt)
					})
					p := newFixtureQuick(t, theme)
					p.binding.Browse.Language = language.code
					p.binding.Settings.View().Config.Desktop.Language = language.code
					qt := ui.NewTesterWith(p.Draw, 380, 366, ui.TesterOptions{Dark: theme == "dark"})
					proof.Capture(t, qt)
					if !qt.HasText(p.binding.Browse.Tr("操作")) {
						t.Fatal("quick panel language missing")
					}
					qt.Key(panelCommandKey(), ui.KeyK)
					st := ui.NewTesterWith(p.DrawSatellite, 380, 360, ui.TesterOptions{Dark: theme == "dark"})
					proof.Capture(t, st)
					if !st.HasText(p.binding.Browse.Tr("复制到剪贴板")) && !st.HasText(p.binding.Browse.Tr("只复制")) {
						t.Fatal("quick actions language missing")
					}
				})
			}
		}
	}
}

func checkNestedTranslations(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app", "desktop", "internal")
	page := filepath.Join(app, "desktopui", "internal", "audit")
	for _, dir := range []string{page, filepath.Join(app, "i18n")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(app, "i18n", "locales.json"), "{}")
	write(filepath.Join(page, "fixture_test.go"), "package audit\nfunc fixture(){p.tr(\"test key\")}\n")
	run := func() (string, error) {
		cmd := exec.CommandContext(t.Context(), "go", "run", "./tools/i18ncheck", root)
		cmd.Dir = "../../../.."
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	if out, err := run(); err != nil {
		t.Fatalf("test fixture affected production keys: %v\n%s", err, out)
	}
	write(filepath.Join(page, "view.go"), "package audit\nfunc view(){p.tr(\"missing nested translation\")}\n")
	if out, err := run(); err == nil || !strings.Contains(out, "desktopui/internal/audit/view.go: missing nested translation") {
		t.Fatalf("missing nested source was not identified: %v\n%s", err, out)
	}
}
