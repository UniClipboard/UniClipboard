package reportui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/reports"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func supportingText(k desktopkit.Kit, text string) ui.Element {
	tone := k.Color("text-secondary")
	if k.Dark {
		tone = tone.MixOklab(k.Color("text-primary"), 0.43)
	}
	return k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCallout}).Style(s.TextColor(tone))
}

func (p *Panel) Mount(k desktopkit.Kit, tr func(string) string, copyID func(string) bool) {
	if p.open == nil {
		p.open = ui.NewSignal(false)
		p.revision = ui.NewSignal(0)
	}
	ui.OnCleanup(func() { p.Hide(); p.view = state{} })
	k.Sheet(desktopkit.SheetProps{
		Open: p.open, Variant: desktopkit.SheetCompact, Width: func() float32 { return 480 },
		OnClose: p.stop, OnClosed: func() { p.view = state{} },
		Header: func() {
			ui.DynamicOn(p.revision.Get, func(_ int) { p.heading(k, tr) })
		},
		Footer: func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.DynamicOn(p.revision.Get, func(_ int) { p.footer(k, tr) })
			})
		},
	}, func() {
		ui.DynamicOn(p.revision.Get, func(_ int) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() { p.body(k, tr, copyID) })
		})
	})
}

func (v state) heading() (string, desktopkit.IconName, string) {
	r := v.current()
	switch {
	case v.confirm:
		return "删除云端报告？", desktopkit.IconDelete, "rose"
	case v.preview != nil:
		return "分享诊断报告", desktopkit.IconFile, "blue"
	case r.Deleting:
		return "删除状态待确认", desktopkit.IconHistory, "yellow"
	case r.ID != "":
		return "报告已上传", desktopkit.IconCheck, "lime"
	case r.Pending():
		return "上传状态待确认", desktopkit.IconHistory, "yellow"
	case v.message == "报告已删除":
		return "报告已删除", desktopkit.IconCheck, "lime"
	case v.message != "":
		return "诊断报告", desktopkit.IconInfo, "blue"
	default:
		return "正在准备报告…", desktopkit.IconFile, "blue"
	}
}

func (p *Panel) heading(k desktopkit.Kit, tr func(string) string) {
	title, icon, tone := p.view.heading()
	bg, fg := k.Color("status-"+tone+"-background"), k.Color("status-"+tone+"-text")
	ui.Row().Style(s.Width(36), s.Height(36), s.Radius(11), s.Background(bg), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true)).AccessHidden(true).Children(func() {
		k.Icon(icon, 20).Style(s.TextColor(fg))
	})
	k.Text(tr(title), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Role(ui.RoleHeading).Level(2).Style(s.MinWidth(0), s.Grow(1))
	k.Button("", desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconDismiss, Label: tr("关闭")}).Key("report-close").OnClick(p.Hide)
}

func note(k desktopkit.Kit, icon desktopkit.IconName, text string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(9)).Children(func() {
		k.Icon(icon, 16).Style(s.NoShrink(true), s.TextColor(k.Color("text-secondary")))
		supportingText(k, text).Style(s.MinWidth(0), s.Grow(1))
	})
}

func (p *Panel) body(k desktopkit.Kit, tr func(string) string, copyID func(string) bool) {
	v := p.view
	r := v.current()
	switch {
	case v.confirm:
		k.Text(tr("删除后，支持团队将无法继续读取这份报告。已经读取的信息无法收回。"), desktopkit.TextProps{})
		return
	case v.preview != nil:
		summary(k, tr, v.preview)
	case r.Deleting:
		if v.message == "" {
			k.Text(tr("请重试删除。确认前，支持团队可能仍能查看报告。"), desktopkit.TextProps{})
		}
	case r.ID != "":
		p.receipt(k, tr, copyID, r)
	case r.Pending():
		if v.message == "" {
			k.Text(tr("报告可能已经上传。请先检查状态，避免重复发送。"), desktopkit.TextProps{})
		}
	case v.message == "报告已删除":
		k.Text(tr("原编号已失效，支持团队无法再查看这份报告。"), desktopkit.TextProps{})
		return
	}
	if v.message != "" {
		k.Text(tr(v.message), desktopkit.TextProps{}).Role(ui.RoleStatus)
	}
	if r.Pending() || r.Deleting {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			supportingText(k, fmt.Sprintf(tr("提交时间 %s"), time.Unix(r.Issued, 0).Local().Format("2006-01-02 15:04")))
			ui.Spacer()
			k.Button(tr("新建报告"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Variant: desktopkit.Subtle, Icon: desktopkit.IconAdd, Disabled: p.working}).OnClick(p.prepare)
		})
	}
}

func summary(k desktopkit.Kit, tr func(string) string, preview *reports.Preview) {
	k.Text(tr("Unic 支持团队和授权的 AI 助手可凭编号查看报告，帮你排查问题。"), desktopkit.TextProps{})
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Padding(12, 14), s.Radius(12), s.Background(k.SubtleCardSurface()), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		k.Text(tr("最近 24 小时的运行记录"), desktopkit.TextProps{Emphasized: true})
		supportingText(k, fmt.Sprintf(tr("%d 条记录 · %s"), preview.Count, desktopkit.FormatBytes(int64(preview.Size()))))
	})
	ui.Column().Style(s.Gap(8)).Children(func() {
		note(k, desktopkit.IconShield, tr("不含剪贴板内容、设备名称或地址。"))
		note(k, desktopkit.IconHistory, tr("报告保留 7 天，你可以提前删除。"))
		if preview.Partial {
			note(k, desktopkit.IconInfo, tr("部分记录未能纳入报告。"))
		}
	})
}

func (p *Panel) receipt(k desktopkit.Kit, tr func(string) string, copyID func(string) bool, r reports.Record) {
	k.Text(tr("复制报告编号，发给支持团队即可。"), desktopkit.TextProps{})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(12, 12, 12, 16), s.Gap(8), s.Radius(12), s.Background(k.SubtleCardSurface()), s.Wrap(true)).Children(func() {
		k.Text(r.ID, desktopkit.TextProps{Role: desktopkit.RoleHeadline, Monospace: true, Emphasized: true}).Key("report-id").Selectable().Style(s.Grow(1), s.NoShrink(true), s.FontSize(17))
		label, icon := tr("复制编号"), desktopkit.IconCopy
		width := copyWidth(label, tr("已复制"))
		if p.view.copied {
			label, icon = tr("已复制"), desktopkit.IconCheck
		}
		k.Button(label, desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: icon}).Key("report-copy").Style(s.Width(width), s.NoShrink(true)).OnClick(func() {
			if p.cancel != nil || !p.open.Peek() {
				return
			}
			p.view.copied = time.Now().Before(r.Expires) && copyID(r.ID)
			p.view.message = ""
			if !p.view.copied {
				p.view.message = "未能复制编号。"
			}
			p.refresh()
		})
	})
	note(k, desktopkit.IconHistory, fmt.Sprintf(tr("有效期至 %s"), r.Expires.Local().Format("2006-01-02 15:04")))
}

// Reserve the larger label so feedback never moves the button or report ID.
func copyWidth(label, feedback string) float32 {
	t := boardui.Typography("body-medium")
	attrs := s.Of(s.Font(boardui.FontFamily), s.FontSize(t.Size), s.FontWeight(s.Weight(t.Weight)))
	text := max(ui.ShapeText(label, attrs, 0).Width, ui.ShapeText(feedback, attrs, 0).Width)
	m := boardui.Geometry("button", "medium")
	return max(110, text+2*(m.PaddingX+boardui.Number("button-label-padding-medium"))+m.IconSize+m.Gap+4)
}

func (p *Panel) footer(k desktopkit.Kit, tr func(string) string) {
	v := p.view
	r := v.current()
	action := func(label string, variant desktopkit.ButtonVariant, icon desktopkit.IconName, fn func()) {
		k.Button(tr(label), desktopkit.ButtonProps{Variant: variant, Icon: icon, Busy: p.working && (variant == desktopkit.Primary || variant == desktopkit.Destructive), Disabled: p.working}).Key(label).OnClick(func() {
			if p.cancel == nil && p.open.Peek() {
				fn()
			}
		})
	}
	if v.confirm {
		ui.Spacer()
		action("取消", desktopkit.Standard, "", func() { p.view.confirm = false; p.refresh() })
		action("确认删除", desktopkit.Destructive, desktopkit.IconDelete, func() { p.change(p.client.Delete) })
		return
	}
	if len(v.history) > 1 || (len(v.history) > 0 && v.index < 0) {
		label := tr("以往报告")
		if v.index >= 0 {
			label = fmt.Sprintf("%s %d/%d", label, v.index+1, len(v.history))
		}
		k.Button(label, desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconHistory, Variant: desktopkit.Subtle, Disabled: p.working}).OnClick(func() {
			if p.cancel == nil {
				p.view = state{history: v.history, index: (v.index + 1) % len(v.history)}
				p.refresh()
			}
		})
	}
	if v.preview != nil {
		if len(v.history) == 0 {
			supportingText(k, tr("仅分享这一次")).Style(s.MinWidth(0))
		}
		ui.Spacer()
		action("取消", desktopkit.Standard, "", p.Hide)
		action("上传报告", desktopkit.Primary, desktopkit.IconUpdate, p.submit)
		return
	}
	if r.Issued != 0 && !r.Deleting {
		action("删除报告", desktopkit.Subtle, desktopkit.IconDelete, func() { p.view.confirm = true; p.view.message = ""; p.refresh() })
	}
	ui.Spacer()
	switch {
	case r.Deleting:
		action("重试删除", desktopkit.Destructive, desktopkit.IconRetry, func() { p.change(p.client.Delete) })
	case r.CanRetry():
		action("重试上传", desktopkit.Primary, desktopkit.IconRetry, func() { p.change(p.client.Retry) })
	case r.Pending():
		action("检查上传状态", desktopkit.Primary, desktopkit.IconRetry, func() { p.change(p.client.Check) })
	case r.ID != "":
		action("新建报告", desktopkit.Subtle, desktopkit.IconAdd, p.prepare)
	case v.message != "":
		action("新建报告", desktopkit.Subtle, desktopkit.IconAdd, p.prepare)
		action("完成", desktopkit.Primary, "", p.Hide)
	}
}
