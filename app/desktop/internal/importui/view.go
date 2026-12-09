// Package importui renders the host-owned, one-shot history import flow.
package importui

import (
	"fmt"
	"runtime"
	"strconv"

	"github.com/dustin/go-humanize"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

type Stage string

const (
	StageSource   Stage = "source"
	StagePreview  Stage = "preview"
	StageConfirm  Stage = "confirm"
	StageProgress Stage = "progress"
	StageResult   Stage = "result"
)

const (
	RetentionPreserve = "preserve"
	RetentionCurrent  = "current"
)

type Source struct {
	PluginID, Name, Summary string
	Disabled                bool
}

type Preview struct {
	Supported, Unsupported, Missing, Files, AgeRemoval, CountRemoval int
	Bytes, CapacityIncrease                                          int64
	FilesKnown                                                       bool
}

type Options struct {
	Retention string
	CopyFiles bool
}

type Progress struct {
	Phase                               string // snapshot, import, verify, or stopping
	Processed, Total, Imported, Skipped int
}

type Result struct {
	Status                                       string // complete, partial, cancelled, or failed
	Imported, Skipped, Verified, RemovedByPolicy int
}

// Model is owned by the Desktop session. SourceLocation is display text; the
// host keeps the selected path and source snapshot outside the view model.
type Model struct {
	Stage           Stage
	Sources         []Source
	SelectedID      string
	SourceLocation  string
	Preview         Preview
	Options         Options
	Progress        Progress
	Result          Result
	Busy            bool
	CleanupFailed   bool
	ExitOnly        bool
	Error           string // Already safe and localized for display.
	Language        string
	Colors          *boardui.ColorTheme
	WindowControls  func(*ui.Context)
	LeadingControls func(*ui.Context)
	DecorateRoot    func(*ui.Context, ui.Element)
}

type Actions struct {
	SelectSource func(pluginID string)
	PickSource   func()
	Prepare      func()
	Next         func()
	Back         func()
	Start        func(Options)
	Cancel       func()
	Retry        func()
	Close        func()
}

// Render never starts a plugin or reads a source. Every operation comes from
// an explicit host action after the user sees the relevant screen.
func Render(c *ui.Context, m *Model, a Actions) {
	if m == nil {
		return
	}
	k := desktopkit.Kit{Dark: c.Theme().Dark, Colors: m.Colors}
	tr := func(s string) string { return i18n.Translate(m.Language, s) }
	band := float32(0)
	if runtime.GOOS == "darwin" && c.TitleBar().Left > 0 {
		band = max(c.TitleBar().Height, 44)
	}
	if m.WindowControls != nil || m.LeadingControls != nil {
		band = max(band, 40)
	}
	root := k.UiRoot(c, func() {
		ui.Column(c.Key("import-root")).Fill().Background(k.WorkspaceSurface()).Children(func() {
			renderCaption(c, m, band)
			ui.Column(c.Key("main")).FillWidth().Grow(1).MinHeight(0).Children(func() {
				renderHeader(c.Key("header"), k, m, tr)
				k.Scroll(c.Key("scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
					ui.Column(c.Key("body")).FillWidth().MaxWidth(760).Padding(20, 26, 22, 26).Gap(14).Children(func() {
						switch m.Stage {
						case StageSource:
							renderSources(c, k, m, a, tr)
						case StagePreview:
							renderPreview(c, k, m, tr)
						case StageConfirm:
							renderConfirm(c, k, m, tr)
						case StageProgress:
							renderProgress(c, k, m, tr)
						case StageResult:
							renderResult(c, k, m, tr)
						}
						if m.Error != "" {
							renderNotice(c.Key("error"), k, desktopkit.IconInfo, m.Error, "orange")
						}
					})
				})
				renderFooter(c.Key("footer"), k, m, a, tr)
			})
		})
	})
	if m.DecorateRoot != nil {
		m.DecorateRoot(c, root)
	}
}

func renderCaption(c *ui.Context, m *Model, band float32) {
	if band <= 0 {
		return
	}
	ui.Row(c.Key("caption")).FillWidth().Height(band).Padding(0, 12, 0, 12).
		AlignItems(ui.Center).DragWindow().Children(func() {
		if m.LeadingControls != nil {
			m.LeadingControls(c)
		}
		ui.Spacer(c)
		if m.WindowControls != nil {
			m.WindowControls(c)
		}
	})
}

func renderHeader(c *ui.Context, k desktopkit.Kit, m *Model, tr func(string) string) {
	ui.Column(c).FillWidth().Padding(10, 26, 16, 26).Gap(12).
		Border(0, k.Color("separator-border")).Children(func() {
		ui.Row(c.Key("title-row")).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			k.Icon(c.Key("icon"), desktopkit.IconFolder, 24).TextColor(k.Color("accent-500"))
			ui.Column(c.Key("title")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				k.Text(c.Key("name"), tr("导入历史"), desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true}).FontSize(19)
				k.Text(c.Key("subtitle"), tr("从其他应用导入本机历史记录。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
		})
		steps := []struct {
			stage Stage
			label string
		}{
			{StageSource, "选择来源"}, {StagePreview, "查看预览"}, {StageConfirm, "确认导入"},
			{StageProgress, "导入进度"}, {StageResult, "导入结果"},
		}
		ui.Row(c.Key("steps")).FillWidth().Wrap().Gap(6).Children(func() {
			for i, step := range steps {
				color := desktopkit.TagColor("gray")
				if m.Stage == step.stage {
					color = "blue"
				} else if stageIndex(m.Stage) > i {
					color = "green"
				}
				k.Tag(c.Key(step.stage), tr(step.label), desktopkit.TagProps{Color: color})
			}
		})
	})
}

func stageIndex(stage Stage) int {
	switch stage {
	case StageSource:
		return 0
	case StagePreview:
		return 1
	case StageConfirm:
		return 2
	case StageProgress:
		return 3
	case StageResult:
		return 4
	default:
		return 0
	}
}

func selectedSourceAvailable(m *Model) bool {
	for _, source := range m.Sources {
		if source.PluginID == m.SelectedID {
			return !source.Disabled
		}
	}
	return false
}

func validRetention(choice string) bool {
	return choice == RetentionPreserve || choice == RetentionCurrent
}

func renderSources(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	renderSectionTitle(c.Key("title"), k, tr("选择来源"), tr("选择已安装的导入插件，然后检查源数据。"))
	if len(m.Sources) == 0 {
		renderNotice(c.Key("empty"), k, desktopkit.IconInfo, tr("未找到已安装的导入插件。请先从插件市场安装。"), "gray")
	}
	for _, source := range m.Sources {
		renderSourceCard(c, k, m, source, a, tr)
	}
	if m.SelectedID != "" {
		ui.Row(c.Key("location")).FillWidth().Padding(13, 15).Gap(10).AlignItems(ui.Center).
			Radius(12).Background(k.SubtleCardSurface()).Children(func() {
			k.Icon(c.Key("icon"), desktopkit.IconFolder, 18).TextColor(k.Color("text-secondary"))
			ui.Column(c.Key("text")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				k.Text(c.Key("label"), tr("源数据位置"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
				location := m.SourceLocation
				if location == "" {
					location = tr("尚未选择源数据")
				}
				k.Text(c.Key("value"), location, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true, Truncate: true}).FillWidth()
			})
			if a.PickSource != nil {
				if k.Button(c.Key("pick"), tr("选择其他位置"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: m.Busy}).Clicked() && !m.Busy {
					a.PickSource()
				}
			}
		})
	}
}

func renderSourceCard(c *ui.Context, k desktopkit.Kit, m *Model, source Source, a Actions, tr func(string) string) {
	selected := source.PluginID == m.SelectedID
	border := k.Color("separator-border")
	if selected {
		border = k.Color("accent-500")
	}
	button := ui.ButtonBase(c.Key("source-"+source.PluginID)).Label(source.Name).
		FillWidth().MinWidth(0).Padding(14, 16).Radius(12).Border(1, border).
		Background(k.CardSurface()).Disabled(source.Disabled || m.Busy).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	button.AccessSelected(selected)
	button.Children(func() {
		ui.Row(c.Key("row")).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			k.Icon(c.Key("icon"), desktopkit.IconHistory, 22).TextColor(k.Color("accent-500"))
			ui.Column(c.Key("text")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				k.Text(c.Key("name"), source.Name, desktopkit.TextProps{Emphasized: true})
				if source.Summary != "" {
					k.Text(c.Key("summary"), source.Summary, desktopkit.TextProps{Tone: desktopkit.ToneSecondary, Role: desktopkit.RoleCaption})
				}
			})
			if source.Disabled {
				k.Tag(c.Key("state"), tr("此平台不可用"), desktopkit.TagProps{Color: "gray"})
			} else if selected {
				k.Tag(c.Key("state"), tr("已选择"), desktopkit.TagProps{Color: "blue"})
			}
		})
	})
	if button.Clicked() && !m.Busy && !source.Disabled && a.SelectSource != nil {
		a.SelectSource(source.PluginID)
	}
}

func renderPreview(c *ui.Context, k desktopkit.Kit, m *Model, tr func(string) string) {
	renderSectionTitle(c.Key("title"), k, tr("查看预览"), tr("预览只读取源数据。确认前不会写入历史。"))
	counts := []countItem{
		{tr("支持的记录"), m.Preview.Supported},
		{tr("不支持的记录"), m.Preview.Unsupported},
		{tr("缺失的记录"), m.Preview.Missing},
	}
	if m.Preview.FilesKnown {
		counts = append(counts, countItem{tr("可复制文件"), m.Preview.Files})
	}
	renderCounts(c.Key("counts"), k, counts)
	if !m.Preview.FilesKnown {
		renderNotice(c.Key("files-unknown"), k, desktopkit.IconInfo,
			tr("文件引用数量尚未评估。勾选复制文件后，开始导入前会重新预览。"), "blue")
	}
	ui.Column(c.Key("impact")).FillWidth().Padding(15, 17).Gap(9).Radius(12).
		Background(k.CardSurface()).Border(1, k.Color("separator-border")).Children(func() {
		renderFact(c.Key("bytes"), k, tr("预计读取数据"), humanize.IBytes(uint64(max(m.Preview.Bytes, 0))))
		renderFact(c.Key("capacity"), k, tr("需要增加的目标容量"), humanize.IBytes(uint64(max(m.Preview.CapacityIncrease, 0))))
		renderFact(c.Key("age"), k, tr("按保留天数可能清理"), fmt.Sprintf(tr("%d 条记录"), m.Preview.AgeRemoval))
		renderFact(c.Key("count"), k, tr("按数量上限可能清理"), fmt.Sprintf(tr("%d 条记录"), m.Preview.CountRemoval))
	})
	if m.Preview.Unsupported > 0 || m.Preview.Missing > 0 {
		renderNotice(c.Key("partial"), k, desktopkit.IconInfo,
			tr("不支持或缺失的记录会计入跳过数量。"), "orange")
	}
}

func renderConfirm(c *ui.Context, k desktopkit.Kit, m *Model, tr func(string) string) {
	renderSectionTitle(c.Key("title"), k, tr("确认导入"), tr("选择文件处理方式和历史保留策略。"))
	ui.Column(c.Key("policy")).FillWidth().Gap(8).Children(func() {
		k.Text(c.Key("label"), tr("历史保留策略"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
		renderRetentionChoice(c.Key("preserve"), k, m, RetentionPreserve,
			tr("保留导入的历史"), tr("关闭自动清理，保留导入记录。"))
		renderRetentionChoice(c.Key("current"), k, m, RetentionCurrent,
			tr("沿用当前策略"), tr("重开后仍按当前天数和数量上限清理历史。"))
	})
	ui.Row(c.Key("files")).FillWidth().Padding(14, 16).Gap(11).AlignItems(ui.Center).
		Radius(12).Background(k.CardSurface()).Border(1, k.Color("separator-border")).Children(func() {
		k.Checkbox(c.Key("check"), &m.Options.CopyFiles, desktopkit.CheckboxProps{
			Label: tr("复制文件引用的当前内容"), Disabled: m.Busy,
		})
		fileHint := tr("文件引用数量尚未评估。勾选复制文件后，开始导入前会重新预览。")
		if m.Preview.FilesKnown {
			fileHint = fmt.Sprintf(tr("%d 个可复制文件；只复制当前可读取的文件。"), m.Preview.Files)
		}
		k.Text(c.Key("hint"), fileHint,
			desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Grow(1).MinWidth(0)
	})
	renderNotice(c.Key("pause"), k, desktopkit.IconInfo,
		tr("导入期间会暂停剪贴板采集和同步。完成后会恢复。"), "blue")
	if m.Preview.CapacityIncrease > 0 {
		renderNotice(c.Key("capacity"), k, desktopkit.IconInfo,
			fmt.Sprintf(tr("本机历史容量将按需增加 %s。请确保磁盘空间充足。"), humanize.IBytes(uint64(m.Preview.CapacityIncrease))), "orange")
	}
}

func renderRetentionChoice(c *ui.Context, k desktopkit.Kit, m *Model, value, label, detail string) {
	selected := m.Options.Retention == value
	border := k.Color("separator-border")
	if selected {
		border = k.Color("accent-500")
	}
	button := ui.ButtonBase(c).Label(label).Disabled(m.Busy).FillWidth().Padding(12, 15).
		Radius(12).Background(k.CardSurface()).Border(1, border).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	button.AccessSelected(selected)
	button.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			mark := "○"
			if selected {
				mark = "●"
			}
			k.Text(c.Key("mark"), mark, desktopkit.TextProps{Role: desktopkit.RoleCaption}).TextColor(k.Color("accent-500"))
			ui.Column(c.Key("text")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				k.Text(c.Key("label"), label, desktopkit.TextProps{Emphasized: true})
				k.Text(c.Key("detail"), detail, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
		})
	})
	if button.Clicked() && !m.Busy {
		m.Options.Retention = value
	}
}

func renderProgress(c *ui.Context, k desktopkit.Kit, m *Model, tr func(string) string) {
	title := "正在导入…"
	switch m.Progress.Phase {
	case "snapshot":
		title = "正在更新预览…"
	case "verify":
		title = "正在校验…"
	case "stopping":
		title = "正在安全停止…"
	}
	renderSectionTitle(c.Key("title"), k, tr(title), tr("已提交的记录会保留。取消后可以重试。"))
	ui.Column(c.Key("progress")).FillWidth().Padding(18).Gap(14).Radius(12).
		Background(k.CardSurface()).Border(1, k.Color("separator-border")).Children(func() {
		var pct *float64
		if m.Progress.Total > 0 {
			value := 100 * float64(m.Progress.Processed) / float64(m.Progress.Total)
			pct = &value
		}
		k.ProgressBar(c.Key("bar"), desktopkit.ProgressBarProps{Label: tr("导入进度"), Value: pct}).FillWidth()
		if m.Progress.Total > 0 {
			k.Text(c.Key("count"), fmt.Sprintf(tr("已处理 %d / %d 条"), m.Progress.Processed, m.Progress.Total),
				desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		}
	})
	renderCounts(c.Key("counts"), k, []countItem{
		{tr("已导入"), m.Progress.Imported}, {tr("已跳过"), m.Progress.Skipped},
	})
}

func renderResult(c *ui.Context, k desktopkit.Kit, m *Model, tr func(string) string) {
	label, color := "已完成", desktopkit.TagColor("green")
	switch m.Result.Status {
	case "partial":
		label, color = "部分完成", "orange"
	case "cancelled":
		label, color = "已取消", "gray"
	case "failed":
		label, color = "失败", "orange"
	}
	ui.Row(c.Key("status")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		k.Text(c.Key("title"), tr("导入结果"), desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true}).FontSize(17)
		k.Tag(c.Key("tag"), tr(label), desktopkit.TagProps{Color: color})
	})
	renderCounts(c.Key("counts"), k, []countItem{
		{tr("已导入"), m.Result.Imported}, {tr("已跳过"), m.Result.Skipped},
		{tr("重开校验通过"), m.Result.Verified}, {tr("按策略清理"), m.Result.RemovedByPolicy},
	})
	if m.CleanupFailed || m.ExitOnly {
		return
	}
	if m.Result.Status == "complete" {
		renderNotice(c.Key("done"), k, desktopkit.IconCheck,
			tr("导入记录已在重开后校验。可以继续使用历史。"), "green")
	} else {
		renderNotice(c.Key("retry"), k, desktopkit.IconInfo,
			tr("已提交的记录会保留。重试会跳过已导入的记录。"), "orange")
	}
}

type countItem struct {
	label string
	value int
}

func renderCounts(c *ui.Context, k desktopkit.Kit, counts []countItem) {
	ui.Row(c).FillWidth().Wrap().Gap(9).Children(func() {
		for i, item := range counts {
			ui.Column(c.Key(i)).Grow(1).MinWidth(130).Padding(13, 15).Gap(4).Radius(12).
				Background(k.CardSurface()).Border(1, k.Color("separator-border")).Children(func() {
				k.Text(c.Key("value"), strconv.Itoa(item.value), desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true}).FontSize(21)
				k.Text(c.Key("label"), item.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
		}
	})
}

func renderFact(c *ui.Context, k desktopkit.Kit, label, value string) {
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		k.Text(c.Key("label"), label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Grow(1)
		k.Text(c.Key("value"), value, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
	})
}

func renderSectionTitle(c *ui.Context, k desktopkit.Kit, title, detail string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		k.Text(c.Key("title"), title, desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true}).FontSize(17)
		k.Text(c.Key("detail"), detail, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
	})
}

func renderNotice(c *ui.Context, k desktopkit.Kit, icon desktopkit.IconName, message string, color desktopkit.TagColor) {
	bg, fg := k.TagTint(color)
	ui.Row(c).FillWidth().Padding(11, 13).Gap(9).AlignItems(ui.Start).Radius(10).Background(bg).Children(func() {
		k.Icon(c.Key("icon"), icon, 16).TextColor(fg)
		k.Text(c.Key("message"), message, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Grow(1).MinWidth(0)
	})
}

func renderFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	ui.Row(c).FillWidth().Padding(13, 26, 15, 26).Gap(9).AlignItems(ui.Center).
		Background(k.CardSurface()).Border(1, k.Color("separator-border")).Children(func() {
		if m.Stage == StagePreview || m.Stage == StageConfirm {
			if k.Button(c.Key("back"), tr("返回"), desktopkit.ButtonProps{Icon: desktopkit.IconBack, Disabled: m.Busy || a.Back == nil}).Clicked() && !m.Busy && a.Back != nil {
				a.Back()
			}
		}
		ui.Spacer(c)
		switch m.Stage {
		case StageSource:
			renderSourceFooter(c, k, m, a, tr)
		case StagePreview:
			renderPreviewFooter(c, k, m, a, tr)
		case StageConfirm:
			renderConfirmFooter(c, k, m, a, tr)
		case StageProgress:
			renderProgressFooter(c, k, m, a, tr)
		case StageResult:
			renderResultFooter(c, k, m, a, tr)
		}
	})
}

func renderSourceFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	if m.Busy && a.Cancel != nil {
		if k.Button(c.Key("cancel"), tr("取消"), desktopkit.ButtonProps{}).Clicked() {
			a.Cancel()
		}
	} else if k.Button(c.Key("close"), tr("关闭"), desktopkit.ButtonProps{Disabled: a.Close == nil}).Clicked() && a.Close != nil {
		a.Close()
	}
	available := selectedSourceAvailable(m) && m.SourceLocation != ""
	if k.Button(c.Key("prepare"), tr("查看预览"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Busy: m.Busy, Disabled: !available || m.Busy || a.Prepare == nil}).Clicked() && !m.Busy && available && a.Prepare != nil {
		a.Prepare()
	}
}

func renderPreviewFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	if m.Busy && a.Cancel != nil {
		if k.Button(c.Key("cancel"), tr("取消"), desktopkit.ButtonProps{}).Clicked() {
			a.Cancel()
		}
	} else if k.Button(c.Key("next"), tr("继续"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: m.Busy || a.Next == nil}).Clicked() && !m.Busy && a.Next != nil {
		a.Next()
	}
}

func renderConfirmFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	valid := validRetention(m.Options.Retention)
	if k.Button(c.Key("start"), tr("开始导入"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Busy: m.Busy, Disabled: m.Busy || !valid || a.Start == nil}).Clicked() && !m.Busy && valid && a.Start != nil {
		a.Start(m.Options)
	}
}

func renderProgressFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	if k.Button(c.Key("cancel"), tr("停止导入"), desktopkit.ButtonProps{Disabled: m.Progress.Phase == "stopping" || a.Cancel == nil}).Clicked() && m.Progress.Phase != "stopping" && a.Cancel != nil {
		a.Cancel()
	}
}

func renderResultFooter(c *ui.Context, k desktopkit.Kit, m *Model, a Actions, tr func(string) string) {
	if m.Result.Status != "complete" && a.Retry != nil {
		if k.Button(c.Key("retry"), tr("重试导入"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: m.Busy}).Clicked() && !m.Busy {
			a.Retry()
		}
	}
	closeLabel := "关闭"
	if m.ExitOnly {
		closeLabel = "退出桌面端"
	} else if m.CleanupFailed {
		closeLabel = "重试清理"
	} else if m.Result.Status == "complete" {
		closeLabel = "完成"
	}
	if k.Button(c.Key("close"), tr(closeLabel), desktopkit.ButtonProps{Disabled: m.Busy || a.Close == nil}).Clicked() && !m.Busy && a.Close != nil {
		a.Close()
	}
}
