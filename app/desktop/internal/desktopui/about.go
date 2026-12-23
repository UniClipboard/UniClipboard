package desktopui

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

// UpdateStatus describes the updater capability and preferences owned by the tray process.
type UpdateStatus struct {
	Supported          bool
	Owner              string
	AutoCheckUpdate    bool
	AutoDownloadUpdate bool
	AvailableVersion   string
}

type aboutState struct {
	version              string
	buildNumber          string
	updateRead           func() UpdateStatus
	updateCheck          func()
	updateSetPrefs       func(autoCheck, autoDownload *bool)
	copyText             func(string) error
	fetchSponsors        func(context.Context) ([]Sponsor, error)
	fetchAvatar          func(context.Context, string) ([]byte, error)
	alphaWarningOpen     bool
	pendingChannel       string
	manualUpdateOpen     bool
	updateNotice         string
	updateChecking       bool
	copiedCommand        bool
	sponsorsStarted      bool
	sponsorsLoaded       bool
	sponsors             []Sponsor
	sponsorAvatars       map[string]ui.ImageSource
	sponsorAvatarStarted map[string]bool
}

// SetUpdater connects the tray-owned native updater status and actions to the About view.
// All callbacks are invoked on the view thread.
func (s *Desktop) SetUpdater(read func() UpdateStatus, check func(), setPrefs func(autoCheck, autoDownload *bool)) {
	s.d.about.updateRead = read
	s.d.about.updateCheck = check
	s.d.about.updateSetPrefs = setPrefs
}

// CompleteUpdateCheck settles the About action on the view thread.
func (s *Desktop) CompleteUpdateCheck(owner string, supported bool, err error) {
	d := s.d
	if !d.about.updateChecking {
		return
	}
	d.about.updateChecking = false
	if err != nil || owner == "" {
		d.about.updateNotice = "无法完成更新。请重试。"
		d.toastInfo(d.tr(d.about.updateNotice), desktopkit.ToastOptions{ID: "about-update"})
	} else if !appupdates.SelfManaged(owner) {
		d.about.copiedCommand = false
		d.about.manualUpdateOpen = true
	} else if !supported {
		d.about.updateNotice = "当前开发构建未启用应用内更新。"
		d.toastInfo(d.tr(d.about.updateNotice), desktopkit.ToastOptions{ID: "about-update"})
	}
}

// SetOpenExternal overrides how external links are opened.
func (s *Desktop) SetOpenExternal(open func(string) error) {
	s.d.openURL = open
}

func (d *viewState) copyAboutText(text string) {
	if text == "" {
		return
	}
	if d.about.copyText != nil {
		_ = d.about.copyText(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}

func (d *viewState) aboutVersionParts() (version, build string) {
	version = strings.TrimSpace(d.about.version)
	build = strings.TrimSpace(d.about.buildNumber)
	if version == "" {
		version = strings.TrimSpace(releaseinfo.Version)
	}
	if build == "" {
		build = strings.TrimSpace(releaseinfo.BuildNumber)
	}
	return version, build
}

func (d *viewState) aboutDisplayVersion() string {
	ver, build := d.aboutVersionParts()
	if ver == "" {
		return "..."
	}
	if ver != "dev" && build != "" && build != "0" && !strings.Contains(ver, "(") {
		return fmt.Sprintf("%s (%s)", ver, build)
	}
	return ver
}

func (d *viewState) aboutDiagnosticVersion() string {
	summary := fmt.Sprintf("Unic %s · %s/%s", d.aboutDisplayVersion(), runtime.GOOS, runtime.GOARCH)
	src := strings.TrimSpace(releaseinfo.Source)
	if src != "" && src != "unknown" {
		if len(src) > 7 {
			src = src[:7]
		}
		summary = fmt.Sprintf("%s (%s)", summary, src)
	}
	return summary
}

func aboutChannelTone(channel string) desktopkit.StatusTone {
	switch channel {
	case "alpha", "beta", "rc":
		return desktopkit.StatusWarning
	case "dev":
		return desktopkit.StatusInfo
	default:
		return desktopkit.StatusNeutral
	}
}

func parseAboutChannel(version, configured string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "-alpha"):
		return "alpha"
	case strings.Contains(lower, "-beta"):
		return "beta"
	case strings.Contains(lower, "-rc"):
		return "rc"
	case lower == "dev":
		if configured == "alpha" {
			return "alpha"
		}
		return "dev"
	case configured == "alpha":
		return "alpha"
	default:
		return "stable"
	}
}

func aboutChannelLabel(channel string) string {
	switch channel {
	case "alpha":
		return "Alpha"
	case "beta":
		return "Beta"
	case "rc":
		return "RC"
	case "dev":
		return "Dev"
	default:
		return "Stable"
	}
}

func (d *viewState) currentUpdateStatus() UpdateStatus {
	if d.about.updateRead != nil {
		return d.about.updateRead()
	}
	return UpdateStatus{Owner: "direct"}
}

func (d *viewState) currentUpdateChannel() string {
	if ch := d.live.config.Current().Config.Desktop.UpdateChannel; ch == "alpha" || ch == "stable" {
		return ch
	}
	return "stable"
}

func (d *viewState) ownerDisplayName(owner string) string {
	switch owner {
	case appupdates.PortableOwner:
		return d.tr("便携版")
	case "system package manager":
		return d.tr("系统包管理器")
	default:
		return owner
	}
}

func (d *viewState) manualUpdateDetails(owner string) (title, hint, command string) {
	switch owner {
	case appupdates.PortableOwner:
		return d.tr("请下载新的便携版"),
			d.tr("你正在运行便携版，它不会原地自更新——请从发布页下载新的便携版压缩包并替换可执行文件（你的数据目录不受影响）。"),
			""
	case "AppImage":
		return d.tr("请下载新的 AppImage"),
			d.tr("当前版本不支持 AppImage 原地自更新——请从发布页下载新的 AppImage 文件（你的数据目录不受影响）。"),
			""
	case "Homebrew":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 Homebrew 安装了 Unic，请在终端执行以下命令升级："),
			"brew upgrade --cask uniclipboard"
	case "Snap":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 Snap 安装了 Unic，请在终端执行以下命令升级："),
			"sudo snap refresh uniclipboard"
	case "Flatpak":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 Flatpak 安装了 Unic，请在终端执行以下命令升级："),
			"flatpak update"
	case "Scoop":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 Scoop 安装了 Unic，请在终端执行以下命令升级："),
			"scoop update uniclipboard"
	case "winget":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 winget 安装了 Unic，请在终端执行以下命令升级："),
			"winget upgrade UniClipboard.UniClipboard"
	case "Chocolatey":
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过 Chocolatey 安装了 Unic，请在终端执行以下命令升级："),
			"choco upgrade uniclipboard"
	default:
		return d.tr("请通过系统包管理器升级"),
			d.tr("你当前通过系统包管理器安装了 Unic，请使用安装时对应的包管理器进行升级。"),
			""
	}
}

func (d *viewState) commitUpdateChannel(channel string, checkAfter bool) {
	if channel != "stable" && channel != "alpha" {
		return
	}

	var after func()
	if checkAfter {
		st := d.currentUpdateStatus()
		if (st.Supported || st.Owner == "") && d.about.updateCheck != nil {
			after = d.about.updateCheck
		}
	}
	d.editSettingsThen(settings.UpdateChannel(channel), after)
}

func (d *viewState) aboutContent(k desktopkit.Kit) {
	d.ensureSponsorsLoaded()

	status := d.currentUpdateStatus()
	channel := d.currentUpdateChannel()
	ver, _ := d.aboutVersionParts()
	badgeChannel := parseAboutChannel(ver, channel)
	busy := d.live.showBusy()
	isExternalOwner := status.Owner != "" && !appupdates.SelfManaged(status.Owner)

	// 1. Top Bento Row: Hero identity card (2/3) + Update Radar card (1/3).
	ui.Row().Key("about-bento-top").Style(style.Wrap(true), style.Gap(12), style.Align(style.Stretch), style.MinWidth(0)).Children(func() {

		d.aboutHeroCard(k, badgeChannel)

		d.aboutUpdateRadarCard(k, status, isExternalOwner, busy)
	})

	// 2. Middle Bento Row: Update strategy card (7/12) + 2x2 Resource tiles card (5/12).
	ui.Row().Key("about-bento-mid").Style(style.Wrap(true), style.Gap(12), style.Align(style.Stretch), style.MinWidth(0)).Children(func() {

		d.aboutUpdatePrefsCard(k, status, channel, isExternalOwner, busy)

		d.aboutResourceTilesCard(k)
	})

	// 3. Bottom Bento Card: G2 Sponsors Pill Cloud.

	d.aboutSponsorsSection(k)

	// 4. Minimal legal footer.

	d.aboutFooter(k)
}

func (d *viewState) aboutHeroCard(k desktopkit.Kit, badgeChannel string) {

	ui.Column().Style(style.Grow(2), style.Basis(380), style.MinWidth(260), style.Padding(18), style.Radius(14), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Justify(style.SpaceBetween), style.Gap(14)).Children(func() {
		ui.Row().Key("about-header").Style(style.Gap(14), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			ui.Box().Key("icon-wrap").Style(style.Width(52), style.Height(52), style.Radius(12), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
				ui.Image(desktopkit.AppIcon).Fit(ui.Cover).Key("app-icon").Style(style.Width(52), style.Height(52))
			})
			ui.Column().Key("identity").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Row().Key("title-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {

					k.Text("Unic", desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("app-name").Level(2)

					settingsPill(k, aboutChannelLabel(badgeChannel), aboutChannelTone(badgeChannel), false, badgeChannel == "dev")
				})
				k.Text(d.tr("跨设备剪贴板同步"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary}).Key("tagline")
			})
		})
		ui.Row().Key("version-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.MinWidth(0)).Children(func() {
			k.Text(fmt.Sprintf(d.tr("版本 %s"), d.aboutDisplayVersion()), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary, Monospace: true}).Key("version")
			k.Button(d.tr("复制版本"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Key("copy-version").OnClick(func() {
				d.copyAboutText(d.aboutDiagnosticVersion())
				d.toastSuccess(d.tr("已复制版本信息"), desktopkit.ToastOptions{ID: "about-copy-version"})
			})
		})
	})
}

func (d *viewState) aboutUpdateRadarCard(k desktopkit.Kit, status UpdateStatus, isExternalOwner, busy bool) {
	availableVersion := strings.TrimSpace(status.AvailableVersion)
	hasUpdate := availableVersion != ""

	cardBg := k.CardSurface()
	cardBorder := k.Color("separator-border")
	iconBg := k.Color("status-lime-background")
	iconFg := k.Color("status-lime-text")
	iconName := desktopkit.IconCheck
	statusTitle := d.tr("已是最新")
	statusSub := d.tr("当前版本可正常接收更新")

	if hasUpdate {
		cardBg = k.Color("status-blue-background").Alpha(0.28)
		cardBorder = k.Color("status-blue-text").Alpha(0.32)
		iconBg = k.Color("status-blue-background")
		iconFg = k.Color("status-blue-text")
		iconName = desktopkit.IconUpdate
		statusTitle = fmt.Sprintf(d.tr("发现新版本 %s"), availableVersion)
		statusSub = d.tr("点击下方按钮查看并更新")
	} else if isExternalOwner {
		iconBg = k.Color("background-tertiary-default")
		iconFg = k.Color("text-secondary")
		iconName = desktopkit.IconPackage
		statusTitle = d.ownerDisplayName(status.Owner)
		statusSub = d.tr("由包管理器托管更新")
	}

	ui.Column().Style(style.Grow(1), style.Basis(200), style.MinWidth(232), style.Padding(16), style.Radius(14), style.Background(cardBg), style.BorderWidth(1), style.BorderColor(cardBorder), style.Justify(style.SpaceBetween), style.Gap(12)).Children(func() {
		ui.Row().Key("radar-status").Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0)).Children(func() {

			ui.Row().Key("pulse").Style(style.Width(32), style.Height(32), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(iconBg)).AccessHidden(true).Children(func() {

				k.Icon(iconName, 16).Key("ic").Style(style.TextColor(iconFg))
			})
			ui.Column().Key("meta").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				k.Text(statusTitle, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Key("title").Tooltip(statusTitle)
				k.Text(statusSub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("sub").Tooltip(statusSub)
			})
		})

		checkVariant := desktopkit.Standard
		if hasUpdate {
			checkVariant = desktopkit.Primary
		}
		k.Button(d.tr("检查更新"), desktopkit.ButtonProps{
			Variant:  checkVariant,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconUpdate,
			Disabled: busy || d.about.updateChecking,
			Busy:     d.about.updateChecking,
		}).Key("check-update").Style(style.Width(style.Fill)).OnClick(func() {
			if !d.live.busy && !d.about.updateChecking {
				d.triggerAboutUpdateCheck(status, isExternalOwner)
				d.publishView()
			}
		})
	})
}

func (d *viewState) triggerAboutUpdateCheck(status UpdateStatus, isExternalOwner bool) {
	if isExternalOwner {
		d.about.copiedCommand = false
		d.about.manualUpdateOpen = true
		return
	}
	if (!status.Supported && status.Owner != "") || d.about.updateCheck == nil {
		d.about.updateNotice = "当前开发构建未启用应用内更新。"
		d.toastInfo(d.tr(d.about.updateNotice), desktopkit.ToastOptions{ID: "about-update"})
		return
	}
	d.about.updateNotice = ""
	d.about.updateChecking = status.Owner == ""
	d.about.updateCheck()
}

func (d *viewState) aboutUpdatePrefsCard(k desktopkit.Kit, status UpdateStatus, channel string, isExternalOwner, busy bool) {

	ui.Column().Role(ui.RoleGroup).Label(d.tr("更新")).Style(style.Grow(7), style.Basis(360), style.MinWidth(260), style.Radius(14), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Overflow(style.Clip)).Dividers(style.Rule{Width: 1, Color: k.Color("separator-border")}).Children(func() {
		if isExternalOwner {

			settingsNoteRow(k, fmt.Sprintf(d.tr("此安装由 %s 管理更新，应用内自动更新已关闭。"), d.ownerDisplayName(status.Owner)))
		}
		prefsDisabled := busy || !status.Supported || d.about.updateSetPrefs == nil
		autoCheck := status.AutoCheckUpdate

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("自动检查更新"),
			Description: d.tr("应用启动时自动检查是否有新版本"),
		}, nil, func() {
			value := ui.NewSignal(autoCheck)
			k.Switch(value, desktopkit.SwitchProps{Label: d.tr("自动检查更新"), Disabled: prefsDisabled}).OnChange(func() {
				if !d.live.busy {
					d.applyAutoCheckUpdate(value.Peek())
					d.publishView()
				} else {
					value.Set(autoCheck)
				}
			})
		}).Key("auto-check")

		downloadDesc := d.tr("检测到新版本时静默下载安装包，点击安装时无需等待。")
		if !autoCheck {
			downloadDesc = d.tr("请先开启「自动检查更新」")
		}
		autoDownload := status.AutoDownloadUpdate && autoCheck
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("后台下载更新"),
			Description: downloadDesc,
			Dim:         !autoCheck,
		}, nil, func() {
			value := ui.NewSignal(autoDownload)
			k.Switch(value, desktopkit.SwitchProps{Label: d.tr("后台下载更新"), Disabled: prefsDisabled || !autoCheck}).OnChange(func() {
				if !d.live.busy {
					d.applyAutoDownloadUpdate(value.Peek())
					d.publishView()
				} else {
					value.Set(autoDownload)
				}
			})
		}).Key("auto-download")

		selectedChannel := ui.NewSignal(channel)
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("更新渠道"),
			Description: d.tr("选择接收更新的发布渠道"),
		}, nil, func() {
			k.SegmentedControl(desktopkit.SegmentedControlProps{
				Label:   d.tr("更新渠道"),
				Value:   selectedChannel,
				Toolbar: true,
				Items: []desktopkit.SegmentedItem{
					{Value: "stable", Label: d.tr("稳定版")},
					{Value: "alpha", Label: d.tr("内测版")},
				},
			}).OnChange(func() {
				next := selectedChannel.Peek()
				if d.live.busy {
					selectedChannel.Set(channel)
					return
				}
				if next == "alpha" {
					selectedChannel.Set(channel)
					d.about.pendingChannel = "alpha"
					d.about.alphaWarningOpen = true
				} else {
					d.commitUpdateChannel(next, false)
				}
				d.publishView()
			})
		}).Key("update-channel")
	})
}

func (d *viewState) applyAutoCheckUpdate(next bool) {
	if d.about.updateSetPrefs != nil {
		v := next
		d.about.updateSetPrefs(&v, nil)
	}
}

func (d *viewState) applyAutoDownloadUpdate(next bool) {
	if d.about.updateSetPrefs != nil {
		v := next
		d.about.updateSetPrefs(nil, &v)
	}
}

func (d *viewState) aboutResourceTilesCard(k desktopkit.Kit) {

	ui.Column().Role(ui.RoleGroup).Label(d.tr("项目与资源")).Style(style.Grow(5), style.Basis(240), style.MinWidth(220), style.Padding(12), style.Radius(14), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Gap(8)).Children(func() {
		ui.Row().Key("row-1").Style(style.Grow(1), style.Gap(8), style.Align(style.Stretch), style.MinWidth(0)).Children(func() {

			d.aboutResourceTile(k, desktopkit.IconCode, "GitHub", d.tr("源码与 Star"), githubRepositoryURL, false)

			d.aboutResourceTile(k, desktopkit.IconGlobe, d.tr("官方网站"), d.tr("文档与下载"), websiteURL, false)
		})
		ui.Row().Key("row-2").Style(style.Grow(1), style.Gap(8), style.Align(style.Stretch), style.MinWidth(0)).Children(func() {

			d.aboutResourceTile(k, desktopkit.IconInfo, d.tr("关于与维护者"), d.tr("项目背景"), aboutMaintainersURL, false)

			d.aboutResourceTile(k, desktopkit.IconSend, d.tr("赞助支持"), d.tr("爱发电"), sponsorChannelURL, true)
		})
	})
}

func (d *viewState) aboutResourceTile(k desktopkit.Kit, icon desktopkit.IconName, title, sub, targetURL string, gold bool) {
	tile := ui.ButtonBase().Label(title).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(74), style.Padding(10, 12), style.Radius(10), style.Overflow(style.Clip))

	if gold {
		restAlpha, hoverAlpha := float32(0.20), float32(0.32)
		if k.Dark {
			restAlpha, hoverAlpha = 0.14, 0.22
		}
		bg := k.Color("status-yellow-background").Alpha(restAlpha)

		tile.Style(style.Hover(style.Background(k.Color("status-yellow-background").Alpha(hoverAlpha))))

		tile.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("status-yellow-text").Alpha(0.30)))
	} else {
		bg := k.DrawerInnerSurface()

		tile.Style(style.Hover(style.Background(k.Color("background-tertiary-default"))))

		tile.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")))
	}

	tile.Children(func() {
		ui.Column().Key("body").Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.SpaceBetween), style.Gap(8), style.MinWidth(0)).Children(func() {
			iconCol := k.Color("text-secondary")
			if gold {
				iconCol = k.Color("status-yellow-text")
			}

			k.Icon(icon, 15).Key("ic").Style(style.TextColor(iconCol))
			ui.Column().Key("txt").Style(style.MinWidth(0), style.Gap(2)).Children(func() {
				titleEl := k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Key("t").Tooltip(title)
				if gold {
					titleEl.Style(style.TextColor(k.Color("status-yellow-text")))
				}
				k.Text(sub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("s").Tooltip(sub)
			})
		})
	})

	tile.OnClick(func() {
		_ = d.openExternalURL(targetURL)
	})
}

func allGoldSponsors(list []Sponsor) bool {
	if len(list) == 0 {
		return false
	}
	for _, sp := range list {
		if sp.Tier != "gold" {
			return false
		}
	}
	return true
}

func (d *viewState) aboutSponsorsSection(k desktopkit.Kit) {
	// Loaded and empty (or fetch failed) → hide the entire section, matching v1.
	if d.about.sponsorsLoaded && len(d.about.sponsors) == 0 {
		return
	}
	allGold := d.about.sponsorsLoaded && allGoldSponsors(d.about.sponsors)

	ui.Column().Role(ui.RoleRegion).Label(d.tr("赞助者")).Style(style.Padding(16), style.Radius(14), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("separator-border")), style.Gap(12), style.MinWidth(0)).Children(func() {
		ui.Row().Key("head").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			if allGold {

				settingsPill(k, fmt.Sprintf(d.tr("金牌赞助者 · %d"), len(d.about.sponsors)), desktopkit.StatusWarning, false, false)
			} else {

				k.Text(d.tr("赞助者"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("title").Level(3)
				if d.about.sponsorsLoaded && len(d.about.sponsors) > 0 {

					settingsPill(k, fmt.Sprintf(d.tr("%d 位支持者"), len(d.about.sponsors)), desktopkit.StatusNeutral, false, false)
				}
			}
			k.Text(d.tr("感谢以下朋友的赞助支持，让 Unic 持续向前。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("thanks")
		})

		if !d.about.sponsorsLoaded {
			ui.Row().Key("skeletons").Style(style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
				for i := range 4 {

					ui.Row().Key(fmt.Sprintf("sk-%d", i)).Style(style.Height(34), style.Padding(0, 12, 0, 5), style.Gap(7), style.Align(style.Center), style.Radius(17), style.Background(k.DrawerInnerSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {

						ui.Box().Key("av").Style(style.Width(24), style.Height(24), style.Radius(12), style.Background(k.Color("background-tertiary-default")))

						ui.Box().Key("n").Style(style.Width(72), style.Height(11), style.Radius(4), style.Background(k.Color("background-tertiary-default")))
					})
				}
			})
			return
		}

		ui.Row().Key("grid").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			for _, sp := range d.about.sponsors {

				d.aboutSponsorChip(k, sp, allGold)
			}
			k.Button(d.tr("成为赞助者"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle,
				Size:    desktopkit.SizeSmall,
				Icon:    desktopkit.IconAdd,
			}).Key("become-sponsor").OnClick(func() {
				_ = d.openExternalURL(sponsorChannelURL)
			})
		})
	})
}

func (d *viewState) aboutSponsorChip(k desktopkit.Kit, sp Sponsor, allGold bool) {
	isGold := sp.Tier == "gold"
	clickable := allowedExternalURL(sp.URL)

	var chip ui.Element

	if clickable {
		chip = ui.ButtonBase().Label(sp.Name)
	} else {
		chip = ui.Box()
	}

	chip.Style(style.Height(34)).Style(style.Padding(0, 11, 0, 5)).Style(style.Radius(17)).Style(style.Overflow(style.Clip))

	if isGold {
		restAlpha, hoverAlpha := float32(0.18), float32(0.30)
		if k.Dark {
			restAlpha, hoverAlpha = 0.14, 0.22
		}
		bg := k.Color("status-yellow-background").Alpha(restAlpha)

		if clickable {
			chip.Style(style.Hover(style.Background(k.Color("status-yellow-background").Alpha(hoverAlpha))))
		}

		chip.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("status-yellow-text").Alpha(0.30)))
	} else {
		bg := k.DrawerInnerSurface()

		if clickable {
			chip.Style(style.Hover(style.Background(k.Color("background-tertiary-default"))))
		}

		chip.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")))
	}

	chip.Children(func() {
		ui.Row().Key("body").Style(style.Height(style.Fill), style.Gap(7), style.Align(style.Center), style.MinWidth(0)).Children(func() {

			d.aboutSponsorChipAvatar(k, sp, isGold)

			k.Text(sp.Name, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Key("name").Tooltip(sp.Name)
			if isGold && !allGold {
				k.Text(d.tr("金牌"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("gold").
					Style(style.TextColor(k.Color("status-yellow-text")))
			}
			if sp.Note != "" {
				k.Text("· "+sp.Note, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("note").
					Style(style.MaxWidth(130)).Tooltip(sp.Note)
			}
		})
	})

	if clickable {
		chip.OnClick(func() { _ = d.openExternalURL(sp.URL) })
	}
}

func (d *viewState) aboutSponsorChipAvatar(k desktopkit.Kit, sp Sponsor, isGold bool) {
	avatarBorder := k.Color("border-button-default")
	if isGold {
		avatarBorder = k.Color("status-yellow-text").Alpha(0.55)
	}

	if img := d.about.sponsorAvatars[sp.ID]; img != nil {

		ui.Box().Key("img-wrap").Style(style.Width(24), style.Height(24), style.Radius(12), style.BorderWidth(1), style.BorderColor(avatarBorder), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
			ui.Image(func() ui.ImageSource { return img }).Fit(ui.Cover).Key("img").Style(style.Width(24), style.Height(24))
		})
		return
	}
	avatarBg := k.Color("background-tertiary-default")
	if k.Dark {
		avatarBg = k.Color("background-secondary-default")
	}

	ui.Row().Key("fallback").Style(style.Width(24), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(avatarBg), style.BorderWidth(1), style.BorderColor(avatarBorder)).AccessHidden(true).Children(func() {

		k.Text(sponsorInitials(sp.Name), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("initials")
	})
}

func (d *viewState) aboutFooter(k desktopkit.Kit) {

	ui.Row().Style(style.Wrap(true), style.Justify(style.SpaceBetween), style.Align(style.Center), style.GapX(16), style.GapY(6), style.MinWidth(0)).Style(style.Padding(2, 4, 8)).Children(func() {
		ui.Row().Key("links").Style(style.Wrap(true), style.Align(style.Center), style.GapX(16), style.GapY(4)).Children(func() {

			k.Button(d.tr("隐私政策"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("privacy").OnClick(func() {
				_ = d.openExternalURL(privacyPolicyURL)
			})
			k.Button(d.tr("使用条款"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("terms").OnClick(func() {
				_ = d.openExternalURL(termsOfServiceURL)
			})
		})
		k.Text(d.tr("© 2025 Unic. All rights reserved."), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Key("copyright")
	})
}

func (d *viewState) aboutDialogs(k desktopkit.Kit) {
	ui.DynamicOn(func() bool {
		d.viewRevision().Get()
		return d.about.alphaWarningOpen
	}, func(open bool) {
		if !open {
			return
		}
		visible := ui.NewSignal(true)
		dismiss := func() {
			d.about.alphaWarningOpen = false
			d.about.pendingChannel = ""
			d.publishView()
		}
		ui.Watch(visible.Get, func(open, wasOpen bool) {
			if !open && wasOpen && d.about.alphaWarningOpen {
				dismiss()
			}
		})
		k.AlertDialog(desktopkit.AlertDialogProps{
			Open:         visible,
			Title:        d.tr("切换到内测版？"),
			Description:  d.tr("内测版可能包含未充分验证的功能和回归问题。切换后会立即检查内测版更新。"),
			ConfirmLabel: d.tr("继续切换"),
			CancelLabel:  d.tr("取消"),
			OnConfirm: func() {
				pending := d.about.pendingChannel
				dismiss()
				if pending == "alpha" {
					d.commitUpdateChannel("alpha", true)
				}
			},
			OnCancel: dismiss,
		}, nil)
	})
	ui.DynamicOn(func() bool {
		d.viewRevision().Get()
		return d.about.manualUpdateOpen
	}, func(open bool) {
		if open {
			d.manualUpdateDialog(k)
		}
	})
}

func (d *viewState) manualUpdateDialog(k desktopkit.Kit) {
	status := d.currentUpdateStatus()
	title, hint, command := d.manualUpdateDetails(status.Owner)
	visible := ui.NewSignal(true)
	copied := ui.NewSignal(d.about.copiedCommand)
	ui.Watch(visible.Get, func(open, wasOpen bool) {
		if !open && wasOpen {
			d.about.manualUpdateOpen = false
			d.about.copiedCommand = false
			d.publishView()
		}
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open:         visible,
		Title:        title,
		Description:  hint,
		ConfirmLabel: d.tr("知道了"),
		CancelLabel:  d.tr("打开发布页"),
		OnCancel:     func() { _ = d.openExternalURL(releaseDownloadURL) },
	}, func() {
		ui.Row().Key("current-ver").Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
			k.Text(d.tr("当前版本"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary}).Key("l")
			k.Text(d.aboutDisplayVersion(), desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("v")
		})
		if command == "" {
			return
		}
		ui.Row().Key("cmd-box").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
			k.Text(command, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true}).Key("cmd").Style(style.Grow(1), style.MinWidth(0))
			ui.DynamicOn(copied.Get, func(isCopied bool) {
				label := d.tr("复制命令")
				if isCopied {
					label = d.tr("已复制")
				}
				k.Button(label, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Key("copy-cmd").OnClick(func() {
					d.copyAboutText(command)
					d.about.copiedCommand = true
					copied.Set(true)
				})
			})
		})
	})
}
