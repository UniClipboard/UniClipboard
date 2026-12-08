package desktopui

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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
	} else if owner != "direct" {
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
	if d.live == nil {
		autoCheck := true
		if v, ok := d.options["autoCheckUpdate"]; ok {
			autoCheck = v
		}
		return UpdateStatus{
			Supported:          true,
			Owner:              "direct",
			AutoCheckUpdate:    autoCheck,
			AutoDownloadUpdate: d.options["autoDownloadUpdate"],
		}
	}
	if d.about.updateRead != nil {
		return d.about.updateRead()
	}
	return UpdateStatus{Owner: "direct"}
}

func (d *viewState) currentUpdateChannel() string {
	if d.live != nil {
		if ch := d.live.config.Config.Desktop.UpdateChannel; ch == "alpha" || ch == "stable" {
			return ch
		}
		return "stable"
	}
	if ch := d.choices["updateChannel"]; ch == "alpha" || ch == "stable" {
		return ch
	}
	return "stable"
}

func (d *viewState) ownerDisplayName(owner string) string {
	switch owner {
	case "portable archive":
		return d.tr("便携版")
	case "system package manager":
		return d.tr("系统包管理器")
	default:
		return owner
	}
}

func (d *viewState) manualUpdateDetails(owner string) (title, hint, command string) {
	switch owner {
	case "portable archive":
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
	if d.live == nil {
		d.choices["updateChannel"] = channel
		if checkAfter {
			d.about.updateNotice = "当前已是最新版本。"
		}
		return
	}
	cfg := d.live.config.Config
	cfg.Desktop.UpdateChannel = channel
	var after func()
	if checkAfter {
		st := d.currentUpdateStatus()
		if (st.Supported || st.Owner == "") && d.about.updateCheck != nil {
			after = d.about.updateCheck
		}
	}
	d.saveLiveConfigThen(cfg, after)
}

func (d *viewState) aboutContent(c *ui.Context, k desktopkit.Kit) {
	if d.live != nil {
		d.ensureSponsorsLoaded()
	}
	status := d.currentUpdateStatus()
	channel := d.currentUpdateChannel()
	ver, _ := d.aboutVersionParts()
	badgeChannel := parseAboutChannel(ver, channel)
	busy := d.live != nil && d.live.showBusy()
	logicBusy := d.live != nil && d.live.busy
	isExternalOwner := status.Owner != "" && status.Owner != "direct"

	// 1. Top Bento Row: Hero identity card (2/3) + Update Radar card (1/3).
	ui.Row(c.Key("about-bento-top")).Wrap().Gap(12).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
		d.aboutHeroCard(c.Key("about-hero"), k, badgeChannel)
		d.aboutUpdateRadarCard(c.Key("about-radar"), k, status, isExternalOwner, busy, logicBusy)
	})

	// 2. Middle Bento Row: Update strategy card (7/12) + 2x2 Resource tiles card (5/12).
	ui.Row(c.Key("about-bento-mid")).Wrap().Gap(12).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
		d.aboutUpdatePrefsCard(c.Key("updates"), k, status, channel, isExternalOwner, busy, logicBusy)
		d.aboutResourceTilesCard(c.Key("resources"), k)
	})

	// 3. Bottom Bento Card: G2 Sponsors Pill Cloud.
	d.aboutSponsorsSection(c.Key("sponsors"), k)

	// 4. Minimal legal footer.
	d.aboutFooter(c.Key("about-footer"), k)
}

func (d *viewState) aboutHeroCard(c *ui.Context, k desktopkit.Kit, badgeChannel string) {
	ui.Column(c).Grow(2).Basis(380).MinWidth(260).Padding(18).Radius(14).
		Background(k.CardSurface()).Border(1, k.Color("separator-border")).
		Justify(ui.SpaceBetween).Gap(14).Children(func() {
		ui.Row(c.Key("about-header")).Gap(14).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Box(c.Key("icon-wrap")).Size(52, 52).Radius(12).Clip().Shrink(0).Children(func() {
				ui.Image(c.Key("app-icon"), appIcon()).Size(52, 52).Fit(ui.Cover)
			})
			ui.Column(c.Key("identity")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c.Key("title-row")).Wrap().Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
					k.Text(c.Key("app-name"), "Unic", desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Level(2)
					settingsPill(c.Key("channel-badge"), k, aboutChannelLabel(badgeChannel), aboutChannelTone(badgeChannel), false, badgeChannel == "dev")
				})
				k.Text(c.Key("tagline"), d.tr("跨设备剪贴板同步"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary})
			})
		})
		ui.Row(c.Key("version-row")).Wrap().Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
			k.Text(c.Key("version"), fmt.Sprintf(d.tr("版本 %s"), d.aboutDisplayVersion()), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary, Monospace: true})
			if k.Button(c.Key("copy-version"), d.tr("复制版本"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Clicked() {
				d.copyAboutText(d.aboutDiagnosticVersion())
				d.toastSuccess(d.tr("已复制版本信息"), desktopkit.ToastOptions{ID: "about-copy-version"})
			}
		})
	})
}

func (d *viewState) aboutUpdateRadarCard(c *ui.Context, k desktopkit.Kit, status UpdateStatus, isExternalOwner, busy, logicBusy bool) {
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
	} else if d.live != nil && isExternalOwner {
		iconBg = k.Color("background-tertiary-default")
		iconFg = k.Color("text-secondary")
		iconName = desktopkit.IconPackage
		statusTitle = d.ownerDisplayName(status.Owner)
		statusSub = d.tr("由包管理器托管更新")
	}

	ui.Column(c).Grow(1).Basis(200).MinWidth(180).Padding(16).Radius(14).
		Background(cardBg).Border(1, cardBorder).
		Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Row(c.Key("radar-status")).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Row(c.Key("pulse")).Size(32, 32).Radius(9).Center().Shrink(0).
				Background(iconBg).AccessHidden(true).Children(func() {
				k.Icon(c.Key("ic"), iconName, 16).TextColor(iconFg)
			})
			ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				k.Text(c.Key("title"), statusTitle, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Tooltip(statusTitle)
				k.Text(c.Key("sub"), statusSub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Tooltip(statusSub)
			})
		})

		checkVariant := desktopkit.Standard
		if hasUpdate {
			checkVariant = desktopkit.Primary
		}
		if k.Button(c.Key("check-update"), d.tr("检查更新"), desktopkit.ButtonProps{
			Variant:  checkVariant,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconUpdate,
			Disabled: busy || d.about.updateChecking,
			Busy:     d.about.updateChecking,
		}).FillWidth().Clicked() && !logicBusy && !d.about.updateChecking {
			d.triggerAboutUpdateCheck(status, isExternalOwner)
		}
	})
}

func (d *viewState) triggerAboutUpdateCheck(status UpdateStatus, isExternalOwner bool) {
	if d.live == nil {
		d.about.updateNotice = "当前已是最新版本。"
		d.toastInfo(d.tr(d.about.updateNotice), desktopkit.ToastOptions{ID: "about-update"})
		return
	}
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

func (d *viewState) aboutUpdatePrefsCard(c *ui.Context, k desktopkit.Kit, status UpdateStatus, channel string, isExternalOwner, busy, logicBusy bool) {
	ui.Column(c).Role(ui.RoleGroup).Label(d.tr("更新")).Grow(7).Basis(360).MinWidth(260).
		Radius(14).Background(k.CardSurface()).Border(1, k.Color("separator-border")).
		Dividers(1, k.Color("separator-border")).Clip().Children(func() {
		if d.live != nil && isExternalOwner {
			settingsNoteRow(c.Key("external-owner"), k, fmt.Sprintf(d.tr("此安装由 %s 管理更新，应用内自动更新已关闭。"), d.ownerDisplayName(status.Owner)))
		}
		prefsDisabled := busy || (d.live != nil && (!status.Supported || d.about.updateSetPrefs == nil))
		autoCheck := status.AutoCheckUpdate
		k.SettingsRow(c.Key("auto-check"), desktopkit.SettingsRowProps{
			Label:       d.tr("自动检查更新"),
			Description: d.tr("应用启动时自动检查是否有新版本"),
		}, nil, func() {
			if k.Switch(c, &autoCheck, desktopkit.SwitchProps{Label: d.tr("自动检查更新"), Disabled: prefsDisabled}).Changed() && !logicBusy {
				d.applyAutoCheckUpdate(autoCheck)
			}
		})

		downloadDesc := d.tr("检测到新版本时静默下载安装包，点击安装时无需等待。")
		if !autoCheck {
			downloadDesc = d.tr("请先开启「自动检查更新」")
		}
		autoDownload := status.AutoDownloadUpdate && autoCheck
		k.SettingsRow(c.Key("auto-download"), desktopkit.SettingsRowProps{
			Label:       d.tr("后台下载更新"),
			Description: downloadDesc,
			Dim:         !autoCheck,
		}, nil, func() {
			if k.Switch(c, &autoDownload, desktopkit.SwitchProps{Label: d.tr("后台下载更新"), Disabled: prefsDisabled || !autoCheck}).Changed() && !logicBusy {
				d.applyAutoDownloadUpdate(autoDownload)
			}
		})

		selectedChannel := channel
		k.SettingsRow(c.Key("update-channel"), desktopkit.SettingsRowProps{
			Label:       d.tr("更新渠道"),
			Description: d.tr("选择接收更新的发布渠道"),
		}, nil, func() {
			res := k.SegmentedControl(c, desktopkit.SegmentedControlProps{
				Label:   d.tr("更新渠道"),
				Value:   &selectedChannel,
				Toolbar: true,
				Items: []desktopkit.SegmentedItem{
					{Value: "stable", Label: d.tr("稳定版")},
					{Value: "alpha", Label: d.tr("内测版")},
				},
			})
			if res.Changed && !logicBusy && selectedChannel != channel {
				if selectedChannel == "alpha" {
					d.about.pendingChannel = "alpha"
					d.about.alphaWarningOpen = true
				} else {
					d.commitUpdateChannel(selectedChannel, false)
				}
			}
		})
	})
}

func (d *viewState) applyAutoCheckUpdate(next bool) {
	if d.live == nil {
		d.options["autoCheckUpdate"] = next
		return
	}
	if d.about.updateSetPrefs != nil {
		v := next
		d.about.updateSetPrefs(&v, nil)
	}
}

func (d *viewState) applyAutoDownloadUpdate(next bool) {
	if d.live == nil {
		d.options["autoDownloadUpdate"] = next
		return
	}
	if d.about.updateSetPrefs != nil {
		v := next
		d.about.updateSetPrefs(nil, &v)
	}
}

func (d *viewState) aboutResourceTilesCard(c *ui.Context, k desktopkit.Kit) {
	ui.Column(c).Role(ui.RoleGroup).Label(d.tr("项目与资源")).Grow(5).Basis(240).MinWidth(220).
		Padding(12).Radius(14).Background(k.CardSurface()).Border(1, k.Color("separator-border")).
		Gap(8).Children(func() {
		ui.Row(c.Key("row-1")).Grow(1).Gap(8).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
			d.aboutResourceTile(c.Key("github"), k, desktopkit.IconCode, "GitHub", d.tr("源码与 Star"), githubRepositoryURL, false)
			d.aboutResourceTile(c.Key("website"), k, desktopkit.IconGlobe, d.tr("官方网站"), d.tr("文档与下载"), websiteURL, false)
		})
		ui.Row(c.Key("row-2")).Grow(1).Gap(8).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
			d.aboutResourceTile(c.Key("maintainers"), k, desktopkit.IconInfo, d.tr("关于与维护者"), d.tr("项目背景"), aboutMaintainersURL, false)
			d.aboutResourceTile(c.Key("support"), k, desktopkit.IconSend, d.tr("赞助支持"), d.tr("爱发电"), sponsorChannelURL, true)
		})
	})
}

func (d *viewState) aboutResourceTile(c *ui.Context, k desktopkit.Kit, icon desktopkit.IconName, title, sub, targetURL string, gold bool) {
	tile := ui.ButtonBase(c).Label(title).Grow(1).Basis(0).MinWidth(0).MinHeight(74).
		Padding(10, 12).Radius(10).Clip()

	if gold {
		restAlpha, hoverAlpha := float32(0.20), float32(0.32)
		if k.Dark {
			restAlpha, hoverAlpha = 0.14, 0.22
		}
		bg := k.Color("status-yellow-background").Alpha(restAlpha)
		if tile.Hovered() {
			bg = k.Color("status-yellow-background").Alpha(hoverAlpha)
		}
		tile.Background(bg).Border(1, k.Color("status-yellow-text").Alpha(0.30))
	} else {
		bg := k.DrawerInnerSurface()
		if tile.Hovered() {
			bg = k.Color("background-tertiary-default")
		}
		tile.Background(bg).Border(1, k.Color("border-button-default"))
	}

	tile.Children(func() {
		ui.Column(c.Key("body")).FillWidth().FillHeight().Justify(ui.SpaceBetween).Gap(8).MinWidth(0).Children(func() {
			iconCol := k.Color("text-secondary")
			if gold {
				iconCol = k.Color("status-yellow-text")
			}
			k.Icon(c.Key("ic"), icon, 15).TextColor(iconCol)
			ui.Column(c.Key("txt")).MinWidth(0).Gap(2).Children(func() {
				titleEl := k.Text(c.Key("t"), title, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Tooltip(title)
				if gold {
					titleEl.TextColor(k.Color("status-yellow-text"))
				}
				k.Text(c.Key("s"), sub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Tooltip(sub)
			})
		})
	})

	if tile.Clicked() {
		_ = d.openExternalURL(targetURL)
	}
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

func (d *viewState) aboutSponsorsSection(c *ui.Context, k desktopkit.Kit) {
	// Loaded and empty (or fetch failed) → hide the entire section, matching v1.
	if d.about.sponsorsLoaded && len(d.about.sponsors) == 0 {
		return
	}
	allGold := d.about.sponsorsLoaded && allGoldSponsors(d.about.sponsors)

	ui.Column(c).Role(ui.RoleRegion).Label(d.tr("赞助者")).Padding(16).Radius(14).
		Background(k.CardSurface()).Border(1, k.Color("separator-border")).Gap(12).MinWidth(0).Children(func() {
		ui.Row(c.Key("head")).Wrap().Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			if allGold {
				settingsPill(c.Key("gold-title"), k, fmt.Sprintf(d.tr("金牌赞助者 · %d"), len(d.about.sponsors)), desktopkit.StatusWarning, false, false)
			} else {
				k.Text(c.Key("title"), d.tr("赞助者"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Level(3)
				if d.about.sponsorsLoaded && len(d.about.sponsors) > 0 {
					settingsPill(c.Key("count"), k, fmt.Sprintf(d.tr("%d 位支持者"), len(d.about.sponsors)), desktopkit.StatusNeutral, false, false)
				}
			}
			k.Text(c.Key("thanks"), d.tr("感谢以下朋友的赞助支持，让 Unic 持续向前。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		})

		if !d.about.sponsorsLoaded {
			ui.Row(c.Key("skeletons")).Wrap().Gap(8).MinWidth(0).Children(func() {
				for i := range 4 {
					ui.Row(c.Key(fmt.Sprintf("sk-%d", i))).Height(34).Padding(0, 12, 0, 5).Gap(7).
						AlignItems(ui.Center).Radius(17).Background(k.DrawerInnerSurface()).
						Border(1, k.Color("border-button-default")).Children(func() {
						ui.Box(c.Key("av")).Size(24, 24).Radius(12).Background(k.Color("background-tertiary-default"))
						ui.Box(c.Key("n")).Size(72, 11).Radius(4).Background(k.Color("background-tertiary-default"))
					})
				}
			})
			return
		}

		ui.Row(c.Key("grid")).Wrap().Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			for _, sp := range d.about.sponsors {
				d.aboutSponsorChip(c.Key("sp-"+sp.ID), k, sp, allGold)
			}
			if k.Button(c.Key("become-sponsor"), d.tr("成为赞助者"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle,
				Size:    desktopkit.SizeSmall,
				Icon:    desktopkit.IconAdd,
			}).Clicked() {
				_ = d.openExternalURL(sponsorChannelURL)
			}
		})
	})
}

func (d *viewState) aboutSponsorChip(c *ui.Context, k desktopkit.Kit, sp Sponsor, allGold bool) {
	isGold := sp.Tier == "gold"
	clickable := allowedExternalURL(sp.URL)

	var chip ui.Element
	if clickable {
		chip = ui.ButtonBase(c).Label(sp.Name)
	} else {
		chip = ui.Box(c)
	}
	chip.Height(34).Padding(0, 11, 0, 5).Radius(17).Clip()

	if isGold {
		restAlpha, hoverAlpha := float32(0.18), float32(0.30)
		if k.Dark {
			restAlpha, hoverAlpha = 0.14, 0.22
		}
		bg := k.Color("status-yellow-background").Alpha(restAlpha)
		if clickable && chip.Hovered() {
			bg = k.Color("status-yellow-background").Alpha(hoverAlpha)
		}
		chip.Background(bg).Border(1, k.Color("status-yellow-text").Alpha(0.30))
	} else {
		bg := k.DrawerInnerSurface()
		if clickable && chip.Hovered() {
			bg = k.Color("background-tertiary-default")
		}
		chip.Background(bg).Border(1, k.Color("border-button-default"))
	}

	chip.Children(func() {
		ui.Row(c.Key("body")).FillHeight().Gap(7).AlignItems(ui.Center).MinWidth(0).Children(func() {
			d.aboutSponsorChipAvatar(c.Key("av"), k, sp, isGold)
			k.Text(c.Key("name"), sp.Name, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Tooltip(sp.Name)
			if isGold && !allGold {
				k.Text(c.Key("gold"), d.tr("金牌"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).
					TextColor(k.Color("status-yellow-text"))
			}
			if sp.Note != "" {
				k.Text(c.Key("note"), "· "+sp.Note, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).
					MaxWidth(130).Tooltip(sp.Note)
			}
		})
	})

	if clickable && chip.Clicked() {
		_ = d.openExternalURL(sp.URL)
	}
}

func (d *viewState) aboutSponsorChipAvatar(c *ui.Context, k desktopkit.Kit, sp Sponsor, isGold bool) {
	avatarBorder := k.Color("border-button-default")
	if isGold {
		avatarBorder = k.Color("status-yellow-text").Alpha(0.55)
	}
	if img := d.about.sponsorAvatars[sp.ID]; img != nil {
		ui.Box(c.Key("img-wrap")).Size(24, 24).Radius(12).Border(1, avatarBorder).Clip().Shrink(0).Children(func() {
			ui.Image(c.Key("img"), img).Size(24, 24).Fit(ui.Cover)
		})
		return
	}
	avatarBg := k.Color("background-tertiary-default")
	if k.Dark {
		avatarBg = k.Color("background-secondary-default")
	}
	ui.Row(c.Key("fallback")).Size(24, 24).Radius(12).Center().Shrink(0).
		Background(avatarBg).Border(1, avatarBorder).AccessHidden(true).Children(func() {
		k.Text(c.Key("initials"), sponsorInitials(sp.Name), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true})
	})
}

func (d *viewState) aboutFooter(c *ui.Context, k desktopkit.Kit) {
	ui.Row(c).Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).GapX(16).GapY(6).Padding(2, 4, 8).MinWidth(0).Children(func() {
		ui.Row(c.Key("links")).Wrap().AlignItems(ui.Center).GapX(16).GapY(4).Children(func() {
			if k.Button(c.Key("privacy"), d.tr("隐私政策"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Clicked() {
				_ = d.openExternalURL(privacyPolicyURL)
			}
			if k.Button(c.Key("terms"), d.tr("使用条款"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Clicked() {
				_ = d.openExternalURL(termsOfServiceURL)
			}
		})
		k.Text(c.Key("copyright"), d.tr("© 2025 Unic. All rights reserved."), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
	})
}

func (d *viewState) aboutDialogs(c *ui.Context, k desktopkit.Kit) {
	if d.about.alphaWarningOpen {
		r := k.AlertDialog(c.Key("alpha-warning"), desktopkit.AlertDialogProps{
			Open:         &d.about.alphaWarningOpen,
			Title:        d.tr("切换到内测版？"),
			Description:  d.tr("内测版可能包含未充分验证的功能和回归问题。切换后会立即检查内测版更新。"),
			ConfirmLabel: d.tr("继续切换"),
			CancelLabel:  d.tr("取消"),
		}, nil)
		if r.Confirmed && d.about.pendingChannel == "alpha" {
			d.about.pendingChannel = ""
			d.commitUpdateChannel("alpha", true)
		} else if !d.about.alphaWarningOpen {
			d.about.pendingChannel = ""
		}
	}

	if d.about.manualUpdateOpen {
		status := d.currentUpdateStatus()
		title, hint, command := d.manualUpdateDetails(status.Owner)
		r := k.AlertDialog(c.Key("manual-update"), desktopkit.AlertDialogProps{
			Open:         &d.about.manualUpdateOpen,
			Title:        title,
			Description:  hint,
			ConfirmLabel: d.tr("知道了"),
			CancelLabel:  d.tr("打开发布页"),
		}, func() {
			ui.Row(c.Key("current-ver")).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				k.Text(c.Key("l"), d.tr("当前版本"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary})
				k.Text(c.Key("v"), d.aboutDisplayVersion(), desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true})
			})
			if command != "" {
				ui.Row(c.Key("cmd-box")).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).
					Background(k.SubtleCardSurface()).Border(1, k.Color("border-button-default")).Children(func() {
					k.Text(c.Key("cmd"), command, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true}).Grow(1).MinWidth(0)
					copyLabel := d.tr("复制命令")
					if d.about.copiedCommand {
						copyLabel = d.tr("已复制")
					}
					if k.Button(c.Key("copy-cmd"), copyLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Clicked() {
						d.copyAboutText(command)
						d.about.copiedCommand = true
					}
				})
			}
		})
		if r.Cancelled {
			_ = d.openExternalURL(releaseDownloadURL)
		}
		if !d.about.manualUpdateOpen {
			d.about.copiedCommand = false
		}
	}
}
