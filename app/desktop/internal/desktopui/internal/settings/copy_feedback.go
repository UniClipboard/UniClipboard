package settings

import (
	"context"
	"embed"
	"fmt"
	"image/gif"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/preferences"
)

func (d *Page) feedbackSettings(k desktopkit.Kit, cfg *preferences.CopyFeedback, save func()) {
	off := !cfg.Enabled
	liveSettingsGroup(k, "feedback-main", d.tr("展示方式"), func() {
		d.liveSettingsToggle(k, save, "feedback-enabled", d.tr("复制后显示提示"), d.tr("仅在本机复制时显示，不使用系统通知。"), &cfg.Enabled, false, false)
		label := d.tr("提示位置")
		k.SettingsRow(desktopkit.SettingsRowProps{Label: label}, nil, func() {
			pos := cfg.Position
			if pos == "" {
				pos = "cursor"
			}
			k.Select(desktopkit.SelectProps{Label: label, Value: desktopkit.SettingValue(pos, func(next string) {
				if d.host.Busy() {
					return
				}
				cfg.Position = next
				save()
			}), Items: []desktopkit.SelectItem{{Value: "cursor", Label: d.tr("跟随光标")}, {Value: "left", Label: d.tr("左下角")}, {Value: "right", Label: d.tr("右下角")}}, Disabled: d.host.ShowBusy()})
		}).Key("feedback-position")
		seconds := cfg.Seconds()
		d.liveSettingsNumber(k, func() { cfg.Duration = seconds; save() }, "feedback-duration", d.tr("停留时间"), "", &seconds, []int{2, 4, 8}, d.tr("秒"), false, false)
		d.feedbackDemo(k, *cfg)
	})
	liveSettingsGroup(k, "feedback-types", d.tr("内容类型"), func() {
		d.liveSettingsToggle(k, save, "feedback-text", d.tr("文本"), "", &cfg.Text, off, off)
		d.liveSettingsToggle(k, save, "feedback-images", d.tr("图片"), "", &cfg.Images, off, off)
		d.liveSettingsToggle(k, save, "feedback-files", d.tr("文件"), "", &cfg.Files, off, off)
		d.liveSettingsToggle(k, save, "feedback-preview", d.tr("显示图片缩略图"), d.tr("屏幕共享时，其他人也能看到图片。"), &cfg.Preview, off || !cfg.Images, off || !cfg.Images)
	})
}

//go:embed assets/feedback-*.gif
var feedbackExamples embed.FS

func (d *Page) feedbackDemo(k desktopkit.Kit, cfg preferences.CopyFeedback) {
	if d.feedbackKind == "" {
		d.feedbackKind = "image"
	}
	selected := ui.NewSignal(d.feedbackKind)
	ui.Row().Key("feedback-try").Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Padding(12, 16), s.GapX(20), s.GapY(12), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Basis(330), s.Grow(4), s.Shrink(1), s.MinWidth(0)).Children(func() {
			d.feedbackStage(selected, cfg)
		})
		ui.Column().Style(s.Basis(242), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(10)).Children(func() {
			ui.Row().Children(func() {
				k.SegmentedControl(desktopkit.SegmentedControlProps{
					Label: d.tr("内容类型"), Value: selected, Toolbar: true,
					Items: []desktopkit.SegmentedItem{{Value: "text", Label: d.tr("文本")}, {Value: "image", Label: d.tr("图片")}, {Value: "files", Label: d.tr("文件")}},
				}).OnChange(func() { d.feedbackKind = selected.Peek() })
			})
			ui.Column().Style(s.MinHeight(40), s.MinWidth(0), s.Justify(s.Center)).Children(func() {
				ui.DynamicOn(selected.Get, func(kind string) {
					k.Text(d.feedbackDescription(cfg, kind), secondary)
				})
			})
			preview := d.host.Native.PreviewCopy
			ui.Row().Children(func() {
				label := d.tr("体验效果")
				k.Button("▷  "+label, desktopkit.ButtonProps{
					Label: label, Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Disabled: preview == nil,
					Tooltip: d.tr("使用示例内容，不会修改剪贴板。"),
				}).Key("feedback-sample").OnClick(func() {
					sample := desktopmodel.FeedbackSample{Kind: selected.Peek(), Position: cfg.Position, Seconds: cfg.Seconds(), Preview: cfg.Preview}
					d.host.Enqueue(func(ctx context.Context) func() {
						err := preview(ctx, sample)
						return func() {
							if err != nil && d.host.Mounted() {
								d.host.Toasts.Warning(d.tr("暂时无法显示复制反馈。"), desktopkit.ToastOptions{ID: "feedback-preview"})
							}
						}
					})
				})
			})
		})
	})
}

func (d *Page) feedbackDescription(cfg preferences.CopyFeedback, kind string) string {
	if cfg.Position == "" || cfg.Position == "cursor" {
		if kind == "image" && cfg.Preview {
			return fmt.Sprintf(d.tr("在光标旁显示图片缩略图，%d 秒后消失。"), cfg.Seconds())
		}
		return d.tr("在光标旁显示绿色对勾，0.85 秒后消失。")
	}
	corner := d.tr("右下角")
	if cfg.Position == "left" {
		corner = d.tr("左下角")
	}
	detail := d.tr("仅提示复制成功，不显示图片。")
	switch kind {
	case "text":
		detail = d.tr("显示字符数，不显示文本内容。")
	case "files":
		detail = d.tr("显示文件数量和总大小。")
	case "image":
		if cfg.Preview {
			detail = d.tr("显示图片缩略图，点击可放大。")
		}
	}
	return fmt.Sprintf(d.tr("%s · %d 秒"), corner, cfg.Seconds()) + "\n" + detail
}

func (d *Page) feedbackStage(selected *ui.Signal[string], cfg preferences.CopyFeedback) {
	c := ui.Current()
	ui.Box().Key("feedback-stage").Style(s.Width(s.Fill), s.AspectRatio(8.0/3), s.Radius(10), s.Overflow(s.Clip)).Children(func() {
		ui.DynamicOn(selected.Get, func(kind string) {
			if kind == "image" && !cfg.Preview {
				kind = "image-off"
			}
			position := cfg.Position
			if position == "" {
				position = "cursor"
			}
			name := "assets/feedback-" + kind + "-" + position + ".gif"
			file, err := feedbackExamples.Open(name)
			if err != nil {
				return
			}
			defer func() { _ = file.Close() }()
			anim, err := gif.DecodeAll(file)
			if err != nil {
				return
			}
			// Only the mounted example owns decoded frames and the playback timer.
			player := new(stackGIFPlayer)
			previewGIF(c, func() bool { return !c.Preferences().ReduceMotion && d.host.Active() }, func(playing bool, now time.Time) (*ui.Bitmap, time.Duration) {
				return player.animationFrame(name, anim, playing, now)
			})
		})
	})
}
