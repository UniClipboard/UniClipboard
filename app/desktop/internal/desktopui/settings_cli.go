package desktopui

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cliinstall"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const npmCLICommand = "npm install -g @uniclipboard/cli"

// cliInstallState manages async status checks and install/remove actions for
// exposing the bundled unic/uniclip commands in the user's bin directory.
type cliInstallState struct {
	read           func(context.Context) (cliinstall.Status, error)
	install        func(context.Context) (cliinstall.Status, error)
	remove         func(context.Context) (cliinstall.Status, error)
	status         cliinstall.Status
	err            error
	writeFailed    bool
	loaded         bool
	loading        bool
	mutating       bool
	mutatingKind   string
	copiedFallback bool
	generation     uint64
	firstReadAt    time.Time
	manualReadAt   time.Time
	mutatingAt     time.Time
}

// SetCLIInstallActions binds host-owned user-bin CLI inspection, installation,
// and removal. Call on the view thread. Callbacks run on independent workers.
func (s *Desktop) SetCLIInstallActions(
	read func(context.Context) (cliinstall.Status, error),
	install func(context.Context) (cliinstall.Status, error),
	remove func(context.Context) (cliinstall.Status, error),
) {
	previous := s.d.cli.generation
	s.d.cli = cliInstallState{
		read:       read,
		install:    install,
		remove:     remove,
		generation: previous + 1,
	}
}

func isCLIStatusProblem(err error) bool {
	return errors.Is(err, cliinstall.ErrConflict) ||
		errors.Is(err, cliinstall.ErrManagedPackage) ||
		errors.Is(err, cliinstall.ErrMissingBundle)
}

func cliProblemDetail(err error) string {
	var prob *cliinstall.Problem
	if errors.As(err, &prob) {
		return prob.Detail
	}
	return ""
}

func defaultCLIBinLabel() string {
	if runtime.GOOS == "windows" {
		return `%LOCALAPPDATA%\Programs\UnicCLI\bin`
	}
	return "~/.local/bin"
}

// A zero manualAt marks a passive read with no busy presentation.
func (d *viewState) refreshCLIInstall(now, manualAt time.Time) {
	l, s := d.live, &d.cli
	if l == nil || l.ctx.Err() != nil || s.read == nil || s.mutating {
		return
	}
	if !manualAt.IsZero() && l.busy {
		return
	}
	if s.loading {
		if !manualAt.IsZero() && s.manualReadAt.IsZero() {
			s.manualReadAt = manualAt
			d.publishView()
		}
		return
	}
	s.loading = true
	if !s.loaded && s.firstReadAt.IsZero() {
		s.firstReadAt = now
	}
	s.manualReadAt = manualAt
	read, generation := s.read, s.generation
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
		defer cancel()
		status, err := read(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		apply := func() {
			if l.ctx.Err() != nil || s.generation != generation {
				return
			}
			s.loading = false
			s.manualReadAt = time.Time{}
			s.copiedFallback = false
			if err != nil && !isCLIStatusProblem(err) {
				if !s.loaded {
					s.loaded = true
					s.err = err
				}
				d.toastWarning(d.tr("命令行状态读取失败，请重试。"), desktopkit.ToastOptions{ID: "cli-install"})
				return
			}
			s.loaded = true
			s.status = status
			s.err = err
			s.writeFailed = false
		}
		select {
		case l.results <- apply:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
	if !manualAt.IsZero() {
		d.publishView()
	}
}

func (d *viewState) mutateCLIInstall(now time.Time, remove bool) {
	l, s := d.live, &d.cli
	if l == nil || l.ctx.Err() != nil || l.busy || !s.loaded || s.loading || s.mutating {
		return
	}
	action := s.install
	kind := "install"
	if remove {
		action = s.remove
		kind = "remove"
	}
	if action == nil {
		return
	}
	s.mutating = true
	s.mutatingKind = kind
	s.mutatingAt = now
	generation := s.generation
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
		defer cancel()
		status, err := action(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		apply := func() {
			if l.ctx.Err() != nil || s.generation != generation {
				return
			}
			s.mutating = false
			s.mutatingKind = ""
			s.mutatingAt = time.Time{}
			s.copiedFallback = false
			if status.Bin != "" || err == nil {
				s.status = status
			}
			s.err = err
			s.writeFailed = err != nil && !isCLIStatusProblem(err)
			if err != nil {
				if s.writeFailed {
					d.toastError(d.tr("命令行操作失败，请检查目标目录权限后重试。"), desktopkit.ToastOptions{ID: "cli-install"})
				}
				return
			}
			if remove {
				d.toastSuccess(d.tr("已移除 unic 与 uniclip。"), desktopkit.ToastOptions{ID: "cli-install"})
			} else {
				d.toastSuccess(d.tr("已安装 unic 与 uniclip。"), desktopkit.ToastOptions{ID: "cli-install"})
			}
		}
		select {
		case l.results <- apply:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
	d.publishView()
}

type cliInstallRowState struct {
	description                                    string
	managed, unavailable                           bool
	initialBusy, hostBusy, installBusy, removeBusy bool
}

func (d *viewState) cliInstallSettingsGroup(k desktopkit.Kit) {
	c := ui.Current()
	s := &d.cli
	if s.read == nil {
		return
	}
	l := d.live
	now := c.Now()
	if !s.loading && !s.loaded {
		d.refreshCLIInstall(now, time.Time{})
	}

	binPath := s.status.Bin
	if binPath == "" {
		binPath = defaultCLIBinLabel()
	}

	isManaged := s.loaded && errors.Is(s.err, cliinstall.ErrManagedPackage)
	isMacTemp := isManaged && cliProblemDetail(s.err) == "macOS"
	isMissing := s.loaded && errors.Is(s.err, cliinstall.ErrMissingBundle)
	isConflict := s.loaded && errors.Is(s.err, cliinstall.ErrConflict)
	installUnavailable := isManaged || isMissing

	pillLabel := d.tr("状态未知")
	pillTone := desktopkit.StatusNeutral
	desc := fmt.Sprintf(d.tr("将 unic 与 uniclip 链接到 %s。"), binPath)
	footer := d.tr("将在 ~/.local/bin 创建符号链接；如 shell 找不到命令，请把 ~/.local/bin 加入 PATH。移动或卸载 Unic 前请先移除。")
	if runtime.GOOS == "windows" {
		footer = d.tr("将创建目录联接、.cmd 启动器并写入当前用户 PATH（新终端生效）；移动或卸载 Unic 前请先移除。")
	}

	switch {
	case s.loaded && isMacTemp:
		pillLabel = d.tr("需移至应用程序")
		pillTone = desktopkit.StatusWarning
		footer = ""
	case s.loaded && isManaged:
		pillLabel = d.tr("不支持自动安装")
		pillTone = desktopkit.StatusWarning
		footer = ""
	case s.loaded && isConflict:
		pillLabel = d.tr("检测到命令冲突")
		pillTone = desktopkit.StatusWarning
	case s.loaded && isMissing:
		pillLabel = d.tr("未随附命令行")
		pillTone = desktopkit.StatusNeutral
	case s.loaded && s.status.Complete:
		pillLabel = d.tr("已安装")
		pillTone = desktopkit.StatusPositive
		desc = fmt.Sprintf(d.tr("已将 unic 与 uniclip 链接到 %s。"), binPath)
	case s.loaded && s.status.Installed:
		pillLabel = d.tr("部分安装")
		pillTone = desktopkit.StatusWarning
		desc = fmt.Sprintf(d.tr("%s 中的部分命令行条目缺失，可重新安装或移除。"), binPath)
	case s.loaded:
		pillLabel = d.tr("未安装")
		pillTone = desktopkit.StatusNeutral
	}

	showPill := s.loaded || d.delayedActionBusy(now, s.firstReadAt, s.loading)
	initialBusy := d.delayedActionBusy(now, s.firstReadAt, !s.loaded && s.loading)
	refreshBusy := d.delayedActionBusy(now, s.manualReadAt, s.loading)
	installBusy := d.delayedActionBusy(now, s.mutatingAt, s.mutating && s.mutatingKind == "install")
	removeBusy := d.delayedActionBusy(now, s.mutatingAt, s.mutating && s.mutatingKind == "remove")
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
				clickTime := c.Now()
				d.refreshCLIInstall(clickTime, clickTime)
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
		Dim:         controls.unavailable && !s.status.Installed,
	}, nil, func() {
		showRemove := s.loaded && !controls.managed && (s.status.Complete || s.status.Installed)
		showInstall := !s.loaded || !s.status.Complete || controls.unavailable
		if showRemove {
			k.Button(d.tr("移除"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: s.remove == nil || controls.initialBusy || controls.hostBusy,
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
				Disabled: controls.unavailable || s.install == nil || controls.initialBusy || controls.hostBusy,
				Busy:     controls.installBusy,
			}).Key("install").OnClick(func() {
				d.mutateCLIInstall(c.Now(), false)
			})
		}
	}).Key("cli-commands")
}

func (d *viewState) cliInstallGuidance(k desktopkit.Kit, binPath string, isConflict, isMacTemp, isManaged, isMissing bool) {
	s := &d.cli
	if s.loaded && isConflict {
		detail := cliProblemDetail(s.err)
		if detail == "" {
			detail = binPath
		}

		settingsFooterBar(k, fmt.Sprintf(d.tr("已保留现有命令：%s。解决冲突后，可刷新状态并重新安装。"), detail), true, nil)
	} else if s.loaded && isMacTemp {
		settingsNoteRow(k, d.tr("当前正在临时磁盘映像或系统隔离位置运行 Unic。请先将 Unic 移动到“应用程序”文件夹后再安装命令行工具。"))
	} else if s.loaded && (isManaged || isMissing || s.writeFailed) {
		guidance := d.tr("无法写入用户命令行目录或 PATH，请检查目录权限后重试，或改用 npm 全局安装：")
		if isManaged {
			guidance = fmt.Sprintf(d.tr("当前通过 %s 运行，沙箱或只读包环境无法自动写入用户命令行目录。你仍可通过 npm 全局安装："), cliProblemDetail(s.err))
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
