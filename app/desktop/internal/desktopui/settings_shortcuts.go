package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
)

type waylandShortcutUIState struct {
	sync      wayland.Sync
	result    wayland.Export
	sheetOpen bool
	mode      string
}

// SetWaylandExport attaches the Linux host to the shortcut page.
func (s *Desktop) SetWaylandExport(sync wayland.Sync) {
	s.d.shortcuts.wayland.sync = sync
	s.d.updateWaylandExport()
}

func (d *viewState) updateWaylandExport() {
	w := &d.shortcuts.wayland
	if w.sync != nil && d.page == "settings" && d.settings.Value == "shortcuts" && d.live.loaded {
		w.result = w.sync(d.live.Settings.View().Config.Desktop, w.result.Compositor)
	}
}

// shortcutSettingsState contains a passive permission receipt, not a promise
// that native target capture or paste is available. The native host owns the
// actual permission check and the explicit operating-system settings action.
type shortcutSettingsState struct {
	read       func(context.Context) (string, error)
	open       func(context.Context) error
	status     string
	err        string
	actionErr  string
	notice     string
	loaded     bool
	loading    bool
	opening    bool
	generation uint64
	nextRead   time.Time
	wayland    waylandShortcutUIState
}

// SetShortcutPermissionActions binds the installed executable's permission
// status and explicit settings action. Call on the view thread. Callbacks run
// on independent workers and must not mutate view state. A read returns one of
// granted, denied, unknown or unsupported. Neither callback requests a grant.
func (s *Desktop) SetShortcutPermissionActions(read func(context.Context) (string, error), open func(context.Context) error) {
	previous := s.d.shortcuts.generation
	wayland := s.d.shortcuts.wayland
	s.d.shortcuts = shortcutSettingsState{read: read, open: open, status: "unknown", generation: previous + 1, wayland: wayland}
}

// RefreshShortcutPermission schedules a passive re-read of the native
// permission status on the view thread. Safe to call from any goroutine.
func (s *Desktop) RefreshShortcutPermission() {
	l := s.d.live
	if l == nil || l.Context.Err() != nil {
		return
	}
	l.Events.TryPost(s.d.refreshShortcutPermission)
}

func (d *viewState) refreshShortcutPermission() {
	l, s := d.live, &d.shortcuts
	if l == nil || l.Context.Err() != nil || s.loading {
		return
	}
	if s.read == nil {
		s.status, s.loaded = "unsupported", true
		return
	}
	s.loading = true
	read, generation := s.read, s.generation
	go func() {
		ctx, cancel := context.WithTimeout(l.Context, 5*time.Second)
		defer cancel()
		status, err := read(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		apply := func() {
			if l.Context.Err() != nil || s.generation != generation {
				return
			}
			s.loading, s.loaded = false, true
			s.nextRead = time.Now().Add(5 * time.Second)
			s.err = ""
			if err != nil {
				s.status = "unknown"
				s.err = d.tr("权限状态读取失败，请重试。")
				d.toastWarning(s.err, desktopkit.ToastOptions{ID: "shortcut-perm"})
				return
			}
			switch status {
			case "granted", "denied", "unknown", "unsupported":
				s.status = status
			default:
				s.status = "unknown"
				s.err = d.tr("权限状态读取失败，请重试。")
				d.toastWarning(s.err, desktopkit.ToastOptions{ID: "shortcut-perm"})
			}
		}
		l.Events.Post(apply)
	}()
}

func (d *viewState) openShortcutPermissionSettings() {
	l, s := d.live, &d.shortcuts
	if l == nil || l.Context.Err() != nil || s.opening || s.open == nil {
		return
	}
	s.opening, s.notice, s.actionErr = true, "", ""
	open, generation := s.open, s.generation
	go func() {
		ctx, cancel := context.WithTimeout(l.Context, 5*time.Second)
		defer cancel()
		err := open(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		apply := func() {
			if l.Context.Err() != nil || s.generation != generation {
				return
			}
			s.opening = false
			if err != nil {
				s.actionErr = d.tr("无法打开系统设置，请重试。")
				d.toastError(s.actionErr, desktopkit.ToastOptions{ID: "shortcut-perm-open"})
				return
			}
			// Opening a settings page is never evidence that permission changed.
			s.notice = d.tr("已请求打开系统设置。请完成授权后刷新状态。")
			d.toastInfo(s.notice, desktopkit.ToastOptions{ID: "shortcut-perm-open"})
		}
		l.Events.Post(apply)
	}()
}

func (d *viewState) shortcutPermissionSettings(k desktopkit.Kit) {
	s := &d.shortcuts
	if !s.loading && (!s.loaded || time.Now().After(s.nextRead)) {
		d.refreshShortcutPermission()
	}
	label := d.tr("状态未知")
	tone := desktopkit.StatusNeutral
	switch s.status {
	case "granted":
		label = d.tr("已授权")
		tone = desktopkit.StatusPositive
	case "denied":
		label = d.tr("未授权")
		tone = desktopkit.StatusWarning
	case "unsupported":
		label = d.tr("此平台没有此权限开关")
		tone = desktopkit.StatusNeutral
	}
	if s.loading {
		label = d.tr("正在读取权限状态…")
		tone = desktopkit.StatusNeutral
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("系统权限")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("辅助功能权限（macOS）"),
			Description: d.tr("仅显示当前应用的系统授权状态，读取不会弹出授权框；此状态不代表目标应用一定支持自动粘贴。"),
		}, nil, func() {
			settingsPill(k, label, tone, true, false)
		}).Key("accessibility-status")
		hint := d.tr("授权完成后请手动点击刷新，以读取系统最新状态。")
		if s.status == "unsupported" {
			hint = d.tr("当前平台无需 macOS 辅助功能权限开关。")
		}

		settingsFooterBar(k, hint, false, func() {
			k.Button(d.tr("刷新权限状态"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: s.loading,
				Busy:     s.loading,
			}).Key("refresh").OnClick(func() {
				defer d.publishView()
				d.refreshShortcutPermission()
			})
			if s.status != "unsupported" {
				variant := desktopkit.Standard
				if s.status == "denied" {
					variant = desktopkit.Primary
				}
				k.Button(d.tr("打开系统设置"), desktopkit.ButtonProps{
					Variant:  variant,
					Size:     desktopkit.SizeSmall,
					Disabled: s.opening || s.open == nil,
				}).Key("open-settings").OnClick(func() {
					defer d.publishView()
					d.openShortcutPermissionSettings()
				})
			}
		})
	}).Key("shortcut-permissions")
}

func (d *viewState) showWaylandShortcutExport() bool { return d.shortcuts.wayland.sync != nil }

func (d *viewState) copyShortcutSnippet(text, toastMsg string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if d.copyText == nil || d.copyText(text) != nil {
		d.toastError(d.tr("复制失败，请重试。"), desktopkit.ToastOptions{ID: "wayland-shortcut-copy"})
		return
	}
	d.toastSuccess(toastMsg, desktopkit.ToastOptions{ID: "wayland-shortcut-copy"})
}

func (d *viewState) waylandCompositorLabel(comp wayland.Compositor) string {
	switch comp {
	case wayland.CompositorNiri:
		return "Niri"
	case wayland.CompositorHyprland:
		return "Hyprland"
	case wayland.CompositorSway:
		return "Sway"
	default:
		return d.tr("通用命令")
	}
}

// waylandShortcutExportRow renders a single compact Linux Wayland row inside the Global
// Shortcuts group with one-click copy and an on-demand configuration sheet trigger.
func (d *viewState) waylandShortcutExportRow(k desktopkit.Kit, cfg *form.Fields) {
	if !d.showWaylandShortcutExport() || cfg == nil {
		return
	}
	w := &d.shortcuts.wayland
	res := w.result.RenderResult

	desc := d.tr("将生成的快捷键命令添加到你的 Wayland 合成器配置中。")
	if res.IncludeLine != "" {
		desc = fmt.Sprintf(d.tr("在 %s 中引入托管配置，修改快捷键后自动更新。"), res.TargetConfigHint)
	}

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("Wayland 合成器配置"),
		Description: desc,
	}, func() {
		d.renderWaylandStatusPill(k)
	}, func() {
		if res.IncludeLine != "" {
			k.Button(d.tr("复制引用行"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
				Icon: desktopkit.IconCopy,
			}).Key("copy-include").OnClick(func() {
				defer d.publishView()
				d.copyShortcutSnippet(res.IncludeLine, d.tr("已复制引用行"))
			})
		} else {
			k.Button(d.tr("复制完整配置"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
				Icon: desktopkit.IconCopy,
			}).Key("copy-full").OnClick(func() {
				defer d.publishView()
				d.copyShortcutSnippet(res.Content, d.tr("已复制完整配置"))
			})
		}
		k.Button(d.tr("配置详情"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
		}).Key("open-config").OnClick(func() {
			defer d.publishView()
			w.sheetOpen = true
		})
	}).Key("wayland-compositor-row")
}

func (d *viewState) renderWaylandStatusPill(k desktopkit.Kit) {
	w := &d.shortcuts.wayland
	switch {
	case w.result.Failed:
		settingsPill(k, d.tr("同步失败"), desktopkit.StatusWarning, true, false)
	case wayland.SupportsInclude(w.result.Compositor) && w.result.Synced:
		label := fmt.Sprintf(d.tr("%s · 已同步"), d.waylandCompositorLabel(w.result.Compositor))
		settingsPill(k, label, desktopkit.StatusPositive, true, false)
	default:
		settingsPill(k, d.waylandCompositorLabel(w.result.Compositor), desktopkit.StatusNeutral, false, false)
	}
}

func (d *viewState) waylandShortcutSheet(k desktopkit.Kit) {
	w := &d.shortcuts.wayland
	wantOpen := func() bool {
		d.updates.dialogs.Signal().Get()
		return d.page == "settings" && d.settings.Value == "shortcuts" && d.showWaylandShortcutExport() && w.sheetOpen
	}
	open := ui.NewSignal(ui.Untrack(wantOpen))
	ui.Watch(wantOpen, func(v, _ bool) { open.Set(v) })
	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetTask, Open: open, Title: d.tr("Wayland 合成器快捷键配置"), Done: d.tr("完成"),
		OnClose: func() {
			w.sheetOpen = false
			d.publishView()
		},
	}, func() {
		ui.DynamicOn(d.updates.dialogs.Signal().Get, func(_ uint64) {
			d.renderWaylandSheetBody(k, w.result.RenderResult)
		})
	})
}

func (d *viewState) renderWaylandSheetBody(k desktopkit.Kit, res wayland.RenderResult) {
	w := &d.shortcuts.wayland
	supportsInclude := res.IncludeLine != ""
	if w.mode == "" || (!supportsInclude && w.mode == "include") {
		if supportsInclude {
			w.mode = "include"
		} else {
			w.mode = "full"
		}
	}

	ui.Column().Style(style.Width(style.Fill), style.Gap(14)).Children(func() {
		k.Text(d.tr("Niri、Sway 等合成器不支持应用直接注册全局快捷键，可将下方配置加入合成器配置中。"), desktopkit.TextProps{
			Role: desktopkit.RoleCaption,
			Tone: desktopkit.ToneSecondary,
		}).Key("intro")

		k.SettingsGroup(desktopkit.SettingsGroupProps{}, func() {
			selected := string(w.result.Compositor)
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label: d.tr("合成器格式"),
			}, nil, func() {
				k.Select(desktopkit.SelectProps{
					Label: d.tr("合成器格式"),
					Value: desktopkit.SettingValue(selected, func(next string) {
						selected = next
						w.result.Compositor = wayland.Compositor(selected)
						d.updateWaylandExport()
						if wayland.SupportsInclude(w.result.Compositor) {
							w.mode = "include"
						} else {
							w.mode = "full"
						}
						d.publishView()
					}),
					Items: []desktopkit.SelectItem{
						{Value: string(wayland.CompositorNiri), Label: "Niri"},
						{Value: string(wayland.CompositorHyprland), Label: "Hyprland"},
						{Value: string(wayland.CompositorSway), Label: "Sway"},
						{Value: string(wayland.CompositorGeneric), Label: d.tr("通用命令")},
					},
				}).Key("select")
			}).Key("compositor")

			if supportsInclude {
				k.SettingsRow(desktopkit.SettingsRowProps{
					Label: d.tr("配置方式"),
				}, nil, func() {
					k.SegmentedControl(desktopkit.SegmentedControlProps{
						Label: d.tr("配置方式"),
						Value: desktopkit.SettingValue(w.mode, func(mode string) { w.mode = mode; d.publishView() }),
						Items: []desktopkit.SegmentedItem{
							{Value: "include", Label: d.tr("引用行（推荐）")},
							{Value: "full", Label: d.tr("完整配置")},
						},
					}).Key("mode")
				}).Key("mode-row")
			}
		}).Key("options")

		d.renderWaylandSnippetCard(k, res)

		if res.SkippedTwoStep > 0 {
			desktopkit.SubtleInfoCard(k, "", d.tr("已跳过两段式快捷键（合成器配置仅支持单步组合键）。"))
		}
	})
}

func (d *viewState) renderWaylandSnippetCard(k desktopkit.Kit, res wayland.RenderResult) {
	w := &d.shortcuts.wayland
	isInclude := w.mode == "include" && res.IncludeLine != ""

	headerTitle := d.tr("完整配置片段")
	copyLabel := d.tr("复制完整配置")
	copyPayload := res.Content
	copyToast := d.tr("已复制完整配置")
	codeText := strings.TrimRight(res.Content, "\n")
	if isInclude {
		headerTitle = res.TargetConfigHint
		copyLabel = d.tr("复制引用行")
		copyPayload = res.IncludeLine
		copyToast = d.tr("已复制引用行")
		codeText = res.IncludeLine
	}

	ui.Column().Style(style.Width(style.Fill), style.Radius(12), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Overflow(style.Clip)).Dividers(style.Rule{Width: 1, Color: k.Color("separator-border")}).
		Children(func() {
			ui.Row().Key("head").Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween)).
				Children(func() {
					k.Text(headerTitle, desktopkit.TextProps{
						Role:       desktopkit.RoleCaption,
						Tone:       desktopkit.ToneSecondary,
						Emphasized: true,
						Monospace:  isInclude,
					}).Key("title")
					k.Button(copyLabel, desktopkit.ButtonProps{
						Size: desktopkit.SizeSmall,
						Icon: desktopkit.IconCopy,
					}).Key("copy").OnClick(func() {
						defer d.publishView()
						d.copyShortcutSnippet(copyPayload, copyToast)
					})
				})

			ui.Column().Key("code-wrap").Style(style.Width(style.Fill), style.Padding(12, 14), style.Background(k.SubtleCardSurface())).
				Children(func() {
					ui.Text(codeText).Key("code").Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(k.Color("text-primary")), style.Width(style.Fill)).Selectable()
				})

			d.renderWaylandSnippetFooter(k, res, isInclude)
		})
}

func (d *viewState) renderWaylandSnippetFooter(k desktopkit.Kit, res wayland.RenderResult, isInclude bool) {
	w := &d.shortcuts.wayland
	if isInclude {
		if w.result.Failed {
			settingsFooterBar(k, d.tr("托管文件同步失败，请检查配置目录写入权限。"), true, nil)
			return
		}
		if w.result.Synced {
			settingsNoteRow(k, fmt.Sprintf(d.tr("托管文件已自动同步：%s"), w.result.ManagedPath))
			return
		}

		settingsNoteRow(k, fmt.Sprintf(d.tr("在 %s 中添加一次下方引用行；后续在此页修改快捷键会自动更新托管文件。"), res.TargetConfigHint))
		return
	}
	if res.IncludeLine != "" {
		settingsNoteRow(k, d.tr("不使用 include 时，也可直接复制整段配置粘贴到合成器配置文件中。"))
		return
	}

	settingsNoteRow(k, d.tr("将以下命令绑定到你的 Wayland 合成器快捷键配置中。"))
}
