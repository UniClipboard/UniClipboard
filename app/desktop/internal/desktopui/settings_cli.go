package desktopui

import (
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
)

const npmCLICommand = "npm install -g @uniclipboard/cli"

type cliInstallState struct {
	commands.Session
	copiedFallback bool
}

// SetCLIInstallActions binds host-owned user-bin CLI inspection, installation,
// and removal. Call on the view thread. Callbacks run on independent workers.
func (s *Desktop) SetCLIInstallActions(read, install, remove commands.Action) {
	s.d.cli.Configure(read, install, remove)
	s.d.cli.copiedFallback = false
	s.d.rebindSettingsPage("general")
}

func defaultCLIBinLabel() string {
	if runtime.GOOS == "windows" {
		return `%LOCALAPPDATA%\Programs\UnicCLI\bin`
	}
	return "~/.local/bin"
}

func (d *viewState) refreshCLIInstall(now time.Time, manual bool) {
	l, s := d.live, &d.cli
	if manual && l.busy {
		return
	}
	s.Refresh(l.Context, l.Events.Post, now, manual, func(failed bool) {
		s.copiedFallback = false
		if failed {
			d.toastWarning(d.tr("命令行状态读取失败，请重试。"), desktopkit.ToastOptions{ID: "cli-install"})
		}
	})
	if manual {
		d.publishView()
	}
}

func (d *viewState) mutateCLIInstall(now time.Time, remove bool) {
	l, s := d.live, &d.cli
	if l.busy {
		return
	}
	s.Change(l.Context, l.Events.Post, now, remove, func(success bool) {
		s.copiedFallback = false
		opts := desktopkit.ToastOptions{ID: "cli-install"}
		switch {
		case s.WriteFailed:
			d.toastError(d.tr("命令行操作失败，请检查目标目录权限后重试。"), opts)
		case success && remove:
			d.toastSuccess(d.tr("已移除 unic 与 uniclip。"), opts)
		case success:
			d.toastSuccess(d.tr("已安装 unic 与 uniclip。"), opts)
		}
	})
	d.publishView()
}

type cliInstallRowState struct {
	description                                    string
	managed, unavailable                           bool
	initialBusy, hostBusy, installBusy, removeBusy bool
}

// Preserve pointer capture across unrelated window publications, including
// an announcement arriving between a press and its release.
func (d *viewState) cliInstallSettings(k desktopkit.Kit) {
	type display struct {
		commands.State
		language                                string
		read, install, remove, hostBusy, copied bool
		waited                                  [3]bool
	}
	c := ui.Current()
	ui.DynamicOn(func() display {
		d.updates.settings.Signal().Get()
		s := &d.cli
		v := display{State: s.State, language: d.currentLanguage(), copied: s.copiedFallback,
			read: s.Read != nil, install: s.Install != nil, remove: s.Remove != nil, hostBusy: d.live.showBusy()}
		for i, start := range [...]time.Time{s.FirstReadAt, s.ManualReadAt, s.MutatingAt} {
			v.waited[i] = !start.IsZero() && c.Now().Sub(start) >= foregroundLoadingIndicatorDelay
		}
		return v
	}, func(_ display) { d.cliInstallSettingsGroup(k) })
}

func (d *viewState) cliInstallSettingsGroup(k desktopkit.Kit) {
	c := ui.Current()
	s := &d.cli
	if s.Read == nil {
		return
	}
	l := d.live
	now := c.Now()
	binPath := s.Status.Bin
	if binPath == "" {
		binPath = defaultCLIBinLabel()
	}

	isManaged, isMissing, isConflict := s.Managed, s.Missing, s.Conflict
	isMacTemp := isManaged && s.Detail == "macOS"
	installUnavailable := isManaged || isMissing

	pillLabel := d.tr("状态未知")
	pillTone := desktopkit.StatusNeutral
	desc := fmt.Sprintf(d.tr("将 unic 与 uniclip 链接到 %s。"), binPath)
	footer := d.tr("将在 ~/.local/bin 创建符号链接；如 shell 找不到命令，请把 ~/.local/bin 加入 PATH。移动或卸载 Unic 前请先移除。")
	if runtime.GOOS == "windows" {
		footer = d.tr("将创建目录联接、.cmd 启动器并写入当前用户 PATH（新终端生效）；移动或卸载 Unic 前请先移除。")
	}

	switch {
	case s.Loaded && isMacTemp:
		pillLabel = d.tr("需移至应用程序")
		pillTone = desktopkit.StatusWarning
		footer = ""
	case s.Loaded && isManaged:
		pillLabel = d.tr("不支持自动安装")
		pillTone = desktopkit.StatusWarning
		footer = ""
	case s.Loaded && isConflict:
		pillLabel = d.tr("检测到命令冲突")
		pillTone = desktopkit.StatusWarning
	case s.Loaded && isMissing:
		pillLabel = d.tr("未随附命令行")
		pillTone = desktopkit.StatusNeutral
	case s.Loaded && s.Status.Complete:
		pillLabel = d.tr("已安装")
		pillTone = desktopkit.StatusPositive
		desc = fmt.Sprintf(d.tr("已将 unic 与 uniclip 链接到 %s。"), binPath)
	case s.Loaded && s.Status.Installed:
		pillLabel = d.tr("部分安装")
		pillTone = desktopkit.StatusWarning
		desc = fmt.Sprintf(d.tr("%s 中的部分命令行条目缺失，可重新安装或移除。"), binPath)
	case s.Loaded:
		pillLabel = d.tr("未安装")
		pillTone = desktopkit.StatusNeutral
	}

	showPill := s.Loaded || d.delayedActionBusy(now, s.FirstReadAt, s.Loading)
	initialBusy := d.delayedActionBusy(now, s.FirstReadAt, !s.Loaded && s.Loading)
	refreshBusy := d.delayedActionBusy(now, s.ManualReadAt, s.Loading)
	installBusy := d.delayedActionBusy(now, s.MutatingAt, s.Mutating && !s.Removing)
	removeBusy := d.delayedActionBusy(now, s.MutatingAt, s.Mutating && s.Removing)
	hostBusy := l.showBusy()
	controls := cliInstallRowState{
		description: desc, managed: isManaged, unavailable: installUnavailable,
		initialBusy: initialBusy, hostBusy: hostBusy, installBusy: installBusy, removeBusy: removeBusy,
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("命令行工具"),
		Footer: footer,
		Trailing: func() {
			if showPill {
				settingsPill(k, pillLabel, pillTone, true, false)
			}
			k.Button(d.tr("刷新"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Label:    d.tr("刷新命令行状态"),
				Tooltip:  d.tr("刷新命令行状态"),
				Disabled: hostBusy,
				Busy:     refreshBusy,
			}).Key("refresh").OnClick(func() {
				d.refreshCLIInstall(c.Now(), true)
			})
		},
	}, func() {
		d.cliInstallCommandRow(k, c, controls)

		d.cliInstallGuidance(k, binPath, isConflict, isMacTemp, isManaged, isMissing)
	}).Key("cli-install")
}

func (d *viewState) cliInstallCommandRow(k desktopkit.Kit, c *ui.Context, controls cliInstallRowState) {
	s := &d.cli
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("安装 unic 到本机 bin 目录"),
		Description: controls.description,
		Dim:         controls.unavailable && !s.Status.Installed,
	}, nil, func() {
		showRemove := s.Loaded && !controls.managed && (s.Status.Complete || s.Status.Installed)
		showInstall := !s.Loaded || !s.Status.Complete || controls.unavailable
		if showRemove {
			k.Button(d.tr("移除"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: s.Remove == nil || controls.initialBusy || controls.hostBusy,
				Busy:     controls.removeBusy,
			}).Key("remove").OnClick(func() {
				d.mutateCLIInstall(c.Now(), true)
			})
		}
		if showInstall {
			k.Button(d.tr("安装"), desktopkit.ButtonProps{
				Variant:  desktopkit.Primary,
				Size:     desktopkit.SizeSmall,
				Label:    d.tr("安装 unic 到本机 bin 目录"),
				Tooltip:  d.tr("安装 unic 到本机 bin 目录"),
				Disabled: controls.unavailable || s.Install == nil || controls.initialBusy || controls.hostBusy,
				Busy:     controls.installBusy,
			}).Key("install").OnClick(func() {
				d.mutateCLIInstall(c.Now(), false)
			})
		}
	}).Key("cli-commands")
}

func (d *viewState) cliInstallGuidance(k desktopkit.Kit, binPath string, isConflict, isMacTemp, isManaged, isMissing bool) {
	s := &d.cli
	if s.Loaded && isConflict {
		detail := s.Detail
		if detail == "" {
			detail = binPath
		}

		settingsFooterBar(k, fmt.Sprintf(d.tr("已保留现有命令：%s。解决冲突后，可刷新状态并重新安装。"), detail), true, nil)
	} else if s.Loaded && isMacTemp {
		settingsNoteRow(k, d.tr("当前正在临时磁盘映像或系统隔离位置运行 Unic。请先将 Unic 移动到“应用程序”文件夹后再安装命令行工具。"))
	} else if s.Loaded && (isManaged || isMissing || s.WriteFailed) {
		guidance := d.tr("无法写入用户命令行目录或 PATH，请检查目录权限后重试，或改用 npm 全局安装：")
		if isManaged {
			guidance = fmt.Sprintf(d.tr("当前通过 %s 运行，沙箱或只读包环境无法自动写入用户命令行目录。你仍可通过 npm 全局安装："), s.Detail)
		} else if isMissing {
			guidance = d.tr("当前构建未包含随附的 unic / unicd 可执行文件。可通过 npm 全局安装：")
		}

		d.cliNPMFallback(k, guidance)
	}
}

func (d *viewState) cliNPMFallback(k desktopkit.Kit, guidance string) {
	s := &d.cli
	ui.Column().Key("npm-fallback").Style(style.Padding(10, 16), style.Gap(8), style.Background(k.SubtleCardSurface()), style.MinWidth(0)).Children(func() {
		ui.Row().Key("note").Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			k.Icon(desktopkit.IconInfo, 14).Key("icon").Style(style.TextColor(k.Color("text-secondary"))).Style(style.Shrink(0))

			ui.Text(guidance).Key("text").Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")), style.Grow(1), style.MinWidth(0))
		})

		ui.Row().Key("cmd-box").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
			k.Text(npmCLICommand, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true}).Key("cmd").Style(style.Grow(1)).Style(style.MinWidth(0))
			copyLabel := d.tr("复制命令")
			if s.copiedFallback {
				copyLabel = d.tr("已复制")
			}
			k.Button(copyLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Key("copy-cmd").OnClick(func() {
				defer d.publishView()
				d.copyAboutText(npmCLICommand)
				s.copiedFallback = true
			})
		})
	})
}
