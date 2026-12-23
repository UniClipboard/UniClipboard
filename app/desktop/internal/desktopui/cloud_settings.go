package desktopui

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/cloudauth"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type cloudAccountState struct {
	loadedDir      string
	loadedMod      time.Time
	loadedSize     int64
	hasFile        bool
	lastStatAt     time.Time
	signedIn       bool
	reauthRequired bool
	session        cloudauth.Session
	busy           bool
	busySince      time.Time
	busyLabel      string
	err            string
	cancel         context.CancelFunc

	usageLoaded    bool
	usageLoading   bool
	usageStale     bool
	usage          cloudauth.RelayUsage
	usageErr       string
	usageFetchedAt time.Time
	usageLastTryAt time.Time

	loginFn      func(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error)
	usageFetchFn func(context.Context, cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error)
	httpClient   *http.Client
}

// SetCloudAccount binds a host-managed account and its cloud I/O.
func (s *Desktop) SetCloudAccount(session cloudauth.Session, client *http.Client,
	login func(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error),
	usage func(context.Context, cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error),
) {
	s.d.cloud.session = session.Clone()
	s.d.cloud.signedIn = session.EffectiveState() == cloudauth.SessionStateActive
	s.d.cloud.reauthRequired = session.EffectiveState() == cloudauth.SessionStateReauthRequired
	s.d.cloud.httpClient = client
	s.d.cloud.loginFn = login
	s.d.cloud.usageFetchFn = usage
}

const (
	cloudUsageTTL      = 30 * time.Second
	cloudUsageCooldown = 3 * time.Second
)

func showsOfficialRelayQuota(cfg config.Config) bool {
	relay := cfg.Sync.Relay
	return strings.TrimSpace(relay.URL) == "" && (relay.OfficialMode == nil || *relay.OfficialMode)
}

func (d *viewState) clearCloudUsage() {
	d.cloud.usageLoaded = false
	d.cloud.usageLoading = false
	d.cloud.usageStale = false
	d.cloud.usage = cloudauth.RelayUsage{}
	d.cloud.usageErr = ""
	d.cloud.usageFetchedAt = time.Time{}
	d.cloud.usageLastTryAt = time.Time{}
}

type relayUsageSummary struct {
	pct        float64
	remaining  int64
	level      string // "ok" | "warn" | "err"
	pctLabel   string
	resetText  string
	maxBytes   int64
	tierLabel  string
	updateText string
}

func (d *viewState) relayUsageMetrics() relayUsageSummary {
	u := d.cloud.usage
	var pct float64
	if u.QuotaBytes > 0 {
		pct = min(100, float64(u.UsedBytes)*100/float64(u.QuotaBytes))
	}
	remaining := u.RemainingBytes
	if remaining == 0 && u.QuotaBytes > u.UsedBytes {
		remaining = u.QuotaBytes - u.UsedBytes
	}
	if remaining < 0 {
		remaining = 0
	}
	level := "ok"
	if u.QuotaBytes > 0 {
		if pct >= 100 || remaining == 0 {
			level = "err"
		} else if pct >= 80 {
			level = "warn"
		}
	}
	pctLabel := fmt.Sprintf("%.1f%%", pct)
	if pct > 0 && pct < 1 {
		pctLabel = "<1%"
	} else if pct == float64(int(pct)) {
		pctLabel = fmt.Sprintf("%d%%", int(pct))
	}
	resetText := "—"
	if raw := strings.TrimSpace(u.PeriodEnd); raw != "" {
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			lt := ts.In(time.Local)
			if strings.HasPrefix(strings.ToLower(d.currentLanguage()), "zh") || d.currentLanguage() == "" {
				resetText = fmt.Sprintf("%d 月 %d 日 %02d:%02d", int(lt.Month()), lt.Day(), lt.Hour(), lt.Minute())
			} else {
				resetText = lt.Format("Jan 2, 15:04")
			}
		} else {
			resetText = raw
		}
	}
	maxBytes := u.MaxTransferBytes
	if maxBytes <= 0 && d.cloud.session.DeviceCredential != nil {
		maxBytes = d.cloud.session.DeviceCredential.MaxTransferBytes
	}
	if maxBytes <= 0 {
		maxBytes = 25 << 20
	}
	tierLabel := ""
	switch strings.ToLower(strings.TrimSpace(u.Tier)) {
	case "", "default", "free":
		if strings.TrimSpace(u.Tier) != "" {
			tierLabel = "Free"
		}
	case "pro":
		tierLabel = "Pro"
	default:
		tierLabel = strings.TrimSpace(u.Tier)
	}
	updateText := d.tr("刚刚更新")
	if !d.cloud.usageFetchedAt.IsZero() {
		age := time.Since(d.cloud.usageFetchedAt)
		switch {
		case age < time.Minute:
			updateText = d.tr("刚刚更新")
		case age < time.Hour:
			updateText = fmt.Sprintf(d.tr("%d 分钟前更新"), int(age/time.Minute))
		default:
			updateText = fmt.Sprintf(d.tr("%d 小时前更新"), int(age/time.Hour))
		}
	}
	return relayUsageSummary{
		pct:        pct,
		remaining:  remaining,
		level:      level,
		pctLabel:   pctLabel,
		resetText:  resetText,
		maxBytes:   maxBytes,
		tierLabel:  tierLabel,
		updateText: updateText,
	}
}

func (d *viewState) ensureCloudUsageLoaded(cfg config.Config) {
	if (d.live.client == nil && d.cloud.usageFetchFn == nil) || !showsOfficialRelayQuota(cfg) || !d.cloud.signedIn || d.cloud.busy || d.cloud.usageLoading {
		return
	}
	now := time.Now()
	if !d.cloud.usageLastTryAt.IsZero() && now.Sub(d.cloud.usageLastTryAt) < cloudUsageCooldown {
		return
	}
	if d.cloud.usageLoaded && !d.cloud.usageStale && !d.cloud.usageFetchedAt.IsZero() && now.Sub(d.cloud.usageFetchedAt) < cloudUsageTTL {
		return
	}
	d.refreshCloudUsage(cfg)
}

func (d *viewState) refreshCloudUsage(cfg config.Config) {
	if !showsOfficialRelayQuota(cfg) || !d.cloud.signedIn || d.cloud.busy || d.cloud.usageLoading {
		return
	}
	baseCtx := d.live.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	d.cloud.usageLoading = true
	startedAt := time.Now()
	d.cloud.usageLastTryAt = startedAt

	profileDir := d.cloudProfileDir()
	deviceName := strings.TrimSpace(cfg.DeviceName)
	mgr := d.newCloudManager(profileDir, deviceName)
	sess := d.cloud.session
	fetchFn := d.cloud.usageFetchFn
	live := d.live
	results := live.results

	go func() {
		defer cancel()
		var usage cloudauth.RelayUsage
		var updated cloudauth.Session
		var err error
		if fetchFn != nil {
			usage, updated, err = fetchFn(ctx, sess)
		} else {
			if profileDir == "" {
				_, _ = mgr.SetSession(sess)
			}
			usage, updated, err = mgr.GetRelayUsage(ctx)
		}
		post := func() {
			if d.cloud.usageLastTryAt != startedAt || d.cloudProfileDir() != profileDir ||
				!d.cloud.session.SameSignIn(sess) {
				return
			}
			d.cloud.usageLoading = false
			if !showsOfficialRelayQuota(live.config.Current().Config) {
				d.clearCloudUsage()
				return
			}
			if updated.EffectiveState() != "" && !updated.SameSignIn(sess) {
				d.clearCloudUsage()
				return
			}
			if profileDir != "" {
				d.cloud.lastStatAt = time.Time{}
				d.ensureCloudSessionLoaded()
				if d.cloud.usageLastTryAt != startedAt || !d.cloud.signedIn {
					return
				}
			}
			if updated.EffectiveState() == cloudauth.SessionStateReauthRequired {
				if profileDir == "" {
					d.cloud.signedIn = false
					d.cloud.reauthRequired = true
					d.cloud.session = updated
				}
				d.cloud.usageErr = ""
				return
			}
			if err != nil {
				if d.cloud.usageLoaded {
					d.cloud.usageErr = d.tr("无法连接到云服务，当前显示上次缓存的用量快照。")
				} else {
					d.cloud.usageErr = d.tr("暂无法获取混合中转用量，请稍后重试。")
				}
				return
			}
			if profileDir == "" && updated.EffectiveState() == cloudauth.SessionStateActive {
				d.cloud.session = updated
			}
			d.cloud.usage = usage
			d.cloud.usageLoaded = true
			d.cloud.usageStale = false
			d.cloud.usageErr = ""
			d.cloud.usageFetchedAt = time.Now()
		}
		select {
		case results <- post:
			live.wake()
		case <-baseCtx.Done():
		}
	}()
}

func (d *viewState) cloudUsageManageURL() string {
	base, err := cloudauth.ResolveCloudURL(d.cloud.session.CloudURL)
	if err != nil || base == "" {
		base = cloudauth.DefaultCloudURL
	}
	return strings.TrimRight(base, "/") + "/account/usage"
}

func (c cloudAccountState) showBusy() bool {
	if !c.busy {
		return false
	}
	if c.busySince.IsZero() {
		return true
	}
	return time.Since(c.busySince) >= foregroundLoadingIndicatorDelay
}

func hasRelayFallbackKey(cfg config.Config) bool {
	return cfg.Sync.Relay.AccessKeySet ||
		cfg.Sync.Relay.EnvAccessKeySet ||
		strings.TrimSpace(cfg.Sync.Relay.AccessKey) != ""
}

func (d *viewState) newCloudManager(profileDir, deviceName string) *cloudauth.Manager {
	return cloudauth.NewManager(profileDir, cloudauth.ManagerOptions{
		HTTPClient: d.cloud.httpClient,
		DeviceName: func() string { return deviceName },
	})
}

func (d *viewState) cloudProfileDir() string {
	if strings.TrimSpace(d.live.config.Current().Path) == "" {
		return ""
	}
	return filepath.Dir(d.live.config.Current().Path)
}

func (d *viewState) ensureCloudSessionLoaded() {
	dir := d.cloudProfileDir()
	if dir == "" {
		return
	}
	now := time.Now()
	if d.cloud.loadedDir == dir && !d.cloud.lastStatAt.IsZero() && now.Sub(d.cloud.lastStatAt) < 400*time.Millisecond {
		return
	}
	d.cloud.lastStatAt = now
	fi, err := os.Stat(cloudauth.SessionPath(dir))
	if err != nil {
		if d.cloud.loadedDir != dir || d.cloud.hasFile || d.cloud.signedIn || d.cloud.reauthRequired {
			d.cloud.loadedDir = dir
			d.cloud.hasFile = false
			d.cloud.loadedMod = time.Time{}
			d.cloud.loadedSize = 0
			d.cloud.signedIn = false
			d.cloud.reauthRequired = false
			d.cloud.session = cloudauth.Session{}
			d.clearCloudUsage()
		}
		return
	}
	if d.cloud.loadedDir == dir && d.cloud.hasFile && fi.ModTime().Equal(d.cloud.loadedMod) && fi.Size() == d.cloud.loadedSize {
		return
	}
	previousDir, previousSession := d.cloud.loadedDir, d.cloud.session
	d.cloud.loadedDir = dir
	d.cloud.hasFile = true
	d.cloud.loadedMod = fi.ModTime()
	d.cloud.loadedSize = fi.Size()
	if sess, ok, lerr := cloudauth.LoadSession(dir); lerr == nil && ok {
		state := sess.EffectiveState()
		d.cloud.signedIn = state == cloudauth.SessionStateActive
		d.cloud.reauthRequired = state == cloudauth.SessionStateReauthRequired
		d.cloud.session = sess
		if previousDir != dir || !previousSession.SameSignIn(sess) {
			d.clearCloudUsage()
		}
	} else {
		d.cloud.signedIn = false
		d.cloud.reauthRequired = false
		d.cloud.session = cloudauth.Session{}
		d.clearCloudUsage()
	}
}

func (d *viewState) cloudSettingsContent(k desktopkit.Kit, cfg *config.Config) {
	d.cloudAccountGroup(k, cfg)
	d.cloudServicesGroup(k, cfg)
}

func (d *viewState) cloudAccountGroup(k desktopkit.Kit, cfg *config.Config) {
	d.ensureCloudSessionLoaded()

	trailing := func() {
		switch {
		case d.cloud.showBusy():

			settingsPill(k, d.cloud.busyLabel, desktopkit.StatusWarning, true, false)
		case d.cloud.signedIn:

			settingsPill(k, d.tr("已登录"), desktopkit.StatusPositive, true, false)
		case d.cloud.reauthRequired:

			settingsPill(k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
		default:

			settingsPill(k, d.tr("未登录"), desktopkit.StatusNeutral, false, false)
		}
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:    d.tr("账号"),
		Trailing: trailing,
	}, func() {
		switch {
		case d.cloud.signedIn:
			d.cloudSignedInRow(k, cfg)
		case d.cloud.reauthRequired:
			d.cloudReauthRow(k, cfg)
		default:
			d.cloudSignInRow(k, cfg)
		}

		if d.cloud.err != "" {
			settingsNoteRow(k, d.cloud.err)
		}
	}).Key("cloud-account")
}

func (d *viewState) cloudSignedInRow(k desktopkit.Kit, cfg *config.Config) {
	l := d.live
	var tierExtra func()
	if d.cloud.usageLoaded {
		if tier := d.relayUsageMetrics().tierLabel; tier != "" {
			tierExtra = func() {
				settingsPill(k, tier, desktopkit.StatusInfo, false, false)
			}
		}
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.cloud.session.User.DisplayLabel(),
		Description: d.tr("已连接，可使用云服务功能。"),
	}, tierExtra, func() {
		k.Button(d.tr("退出登录"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Destructive,
			Disabled: l.showBusy() || d.cloud.showBusy(),
		}).Key("cloud-logout").OnClick(func() {
			if l.busy || d.cloud.busy {
				return
			}
			defer d.publishView()
			d.startCloudLogout(*cfg)
		})
	}).Key("cloud-user")
}

func (d *viewState) cloudReauthRow(k desktopkit.Kit, cfg *config.Config) {
	l := d.live
	accountLabel := d.cloud.session.User.DisplayLabel()
	if accountLabel == "" {
		accountLabel = d.tr("云服务账号")
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       accountLabel,
		Description: d.tr("登录已失效，请重新登录以恢复官方服务。"),
	}, nil, func() {
		k.Button(d.tr("重新登录"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Variant:  desktopkit.Primary,
			Disabled: l.showBusy() || d.cloud.showBusy(),
		}).Key("cloud-reauth-btn").OnClick(func() {
			if l.busy || d.cloud.busy {
				return
			}
			defer d.publishView()
			d.startCloudLogin(*cfg, true)
		})
	}).Key("cloud-reauth")
}

func (d *viewState) cloudSignInRow(k desktopkit.Kit, cfg *config.Config) {
	l := d.live
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("登录账号"),
		Description: d.tr("登录后可使用官方中转等云功能。"),
	}, nil, func() {
		if d.cloud.showBusy() {
			k.Button(d.tr("取消"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("cloud-cancel").OnClick(func() {
				defer d.publishView()
				if d.cloud.cancel != nil {
					d.cloud.cancel()
					d.cloud.cancel = nil
				}
				d.cloud.busy = false
				d.cloud.busySince = time.Time{}
				d.cloud.busyLabel = ""
				d.cloud.err = ""
			})
		} else {
			k.Button(d.tr("登录"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Variant:  desktopkit.Primary,
				Disabled: l.showBusy() || d.cloud.showBusy(),
			}).Key("cloud-login-btn").OnClick(func() {
				if l.busy || d.cloud.busy {
					return
				}
				defer d.publishView()
				d.startCloudLogin(*cfg, true)
			})
		}
	}).Key("cloud-signin")
}

func (d *viewState) cloudServicesGroup(k desktopkit.Kit, cfg *config.Config) {
	l := d.live
	customRelay := !showsOfficialRelayQuota(*cfg)
	hasFallback := hasRelayFallbackKey(*cfg)
	officialReady := !customRelay && cfg.Sync.Relay.Enabled && (hasFallback || (d.cloud.signedIn && d.cloud.session.HasActiveCredential(time.Now())))
	if !customRelay && d.cloud.signedIn {
		d.ensureCloudUsageLoaded(*cfg)
	}

	var svcTrailing func()
	if !customRelay && d.cloud.signedIn {
		svcTrailing = func() {
			label := d.tr("刷新用量")
			if d.cloud.usageLoading {
				label = d.tr("刷新中…")
			}

			k.Button(label, desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: d.cloud.usageLoading,
				Busy:     d.cloud.usageLoading,
			}).Key("cloud-refresh-usage").OnClick(func() {
				if d.cloud.usageLoading {
					return
				}
				defer d.publishView()
				d.refreshCloudUsage(*cfg)
			})
		}
	}

	footerText := d.tr("所有登录同一账号的设备共享月度额度，按月（UTC）自动重置；用量统计可能存在短暂结算延迟；设备在线时优先 P2P 直连，不消耗额度。")
	if customRelay {
		footerText = d.tr("自建中转服务独立于 Unic Cloud 账号与月度配额体系。")
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:    d.tr("可用服务"),
		Trailing: svcTrailing,
		Footer:   footerText,
	}, func() {

		switch {
		case customRelay:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("当前使用自建服务，可在同步设置中调整。"),
			}, nil, func() {
				k.Button(d.tr("前往同步"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall,
				}).Key("cloud-svc-relay-open").OnClick(func() {
					defer d.publishView()
					d.settings.Value = "sync"
				})
			}).Key("cloud-svc-relay")
		case officialReady:
			d.cloudReadyRelayRow(k)
		case d.cloud.signedIn:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
			}, nil, func() {
				k.Button(d.tr("开启"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: l.showBusy() || d.cloud.showBusy(),
				}).Key("cloud-svc-relay-enable").OnClick(func() {
					if l.busy || d.cloud.busy {
						return
					}
					defer d.publishView()
					d.provisionCloudRelay(*cfg)
				})
			}).Key("cloud-svc-relay")
		case d.cloud.reauthRequired:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("登录已失效，请重新登录。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
			}).Key("cloud-svc-relay")
		default:
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，登录后即可开启。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(k, d.tr("需登录"), desktopkit.StatusNeutral, false, false)
			}).Key("cloud-svc-relay")
		}

		if !customRelay && (d.cloud.signedIn || (d.cloud.reauthRequired && d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0)) {
			d.cloudQuotaMeterBlock(k, cfg)
		}
	}).Key("cloud-services")
}

func (d *viewState) cloudReadyRelayRow(k desktopkit.Kit) {
	pillText, pillTone := d.tr("已开启"), desktopkit.StatusPositive
	if d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0 {
		switch d.relayUsageMetrics().level {
		case "err":
			pillText, pillTone = d.tr("额度已用完"), desktopkit.StatusCritical
		case "warn":
			pillText, pillTone = d.tr("即将用完"), desktopkit.StatusWarning
		}
	}
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("混合中转"),
		Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
	}, nil, func() {
		ui.Row().Key("cloud-svc-relay-actions").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			settingsPill(k, pillText, pillTone, true, false)
			k.Button(d.tr("设置"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("cloud-svc-relay-open").OnClick(func() {
				defer d.publishView()
				d.settings.Value = "sync"
			})
		})
	}).Key("cloud-svc-relay")
}

func (d *viewState) cloudQuotaMeterBlock(k desktopkit.Kit, cfg *config.Config) {
	if d.cloud.usageLoading && !d.cloud.usageLoaded {
		ui.Column().Key("loading").Style(style.Padding(14, 16), style.Gap(10), style.MinWidth(0)).Children(func() {
			k.Text(d.tr("正在读取本月混合中转用量…"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("lbl")
			k.ProgressBar(desktopkit.ProgressBarProps{Label: d.tr("正在读取本月混合中转用量…")}).Key("bar")
		})
		return
	}

	if d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0 {
		metrics := d.relayUsageMetrics()
		d.cloudQuotaMeter(k, metrics)
		d.cloudQuotaNotices(k, cfg, metrics)
		return
	}
	if d.cloud.usageErr != "" {
		d.cloudQuotaError(k, cfg)
	}
}

func (d *viewState) cloudQuotaMeter(k desktopkit.Kit, m relayUsageSummary) {
	u := d.cloud.usage
	fillCol := k.Color("accent-500")
	remCol := k.Color("text-primary")
	switch m.level {
	case "warn":
		fillCol = k.Color("status-yellow-text")
		remCol = k.Color("status-yellow-text")
	case "err":
		fillCol = k.Color("text-error-primary")
		remCol = k.Color("text-error-primary")
	}
	remPct := max(0, 100-m.pct)

	block := ui.Column().Key("meter").Style(style.Padding(15, 16), style.Gap(11), style.MinWidth(0))
	if d.cloud.reauthRequired {
		block.Style(ui.LiveOpacity(0.62))
	}
	block.Children(func() {
		ui.Row().Key("head").Style(style.Wrap(true), style.Align(style.Baseline), style.Justify(style.SpaceBetween), style.Gap(8), style.MinWidth(0)).Children(func() {
			ui.Row().Key("left").Style(style.Wrap(true), style.Align(style.Baseline), style.Gap(7)).Children(func() {
				ui.Text(humanBytes(u.UsedBytes)).Key("primary").Style(style.FontSize(20), style.FontWeight(700), style.TextColor(k.Color("text-primary")))
				k.Text(d.tr("本月已用"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("sub")
			})
			capLabel := fmt.Sprintf("%s %s (%s)", d.tr("额度"), humanBytes(u.QuotaBytes), m.pctLabel)
			k.Text(capLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("cap")
		})

		ui.Row().Key("bar").Style(style.Width(style.Fill), style.Height(8), style.Radius(4), style.Overflow(style.Clip), style.Background(k.Color("background-tertiary-default"))).AccessHidden(true).Children(func() {
			if m.pct > 0 {
				ui.Box().Key("used").Style(style.Grow(float32(m.pct)), style.Height(style.Fill), style.Background(fillCol))
			}
			if remPct > 0 {
				ui.Box().Key("rem").Style(style.Grow(float32(remPct)), style.Height(style.Fill))
			}
		})

		ui.Row().Key("facts").Style(style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
			tiles := []struct {
				id, label, value string
				col              style.Color
			}{
				{"remaining", d.tr("剩余可用"), humanBytes(m.remaining), remCol},
				{"reset", d.tr("下次重置（本地时间）"), m.resetText, k.Color("text-primary")},
				{"max", d.tr("服务端单次上限"), humanBytes(m.maxBytes), k.Color("text-primary")},
			}
			for _, tile := range tiles {
				ui.Column().Key(tile.id).Style(style.Basis(160), style.Grow(1), style.MinWidth(130), style.Padding(9, 11), style.Gap(2), style.Radius(9), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
					k.Text(tile.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("l")

					ui.Text(tile.value).Key("v").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(tile.col), style.SingleLine(true))
				})
			}
		})

		ui.Row().Key("foot").Style(style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.MinWidth(0)).Children(func() {
			k.Text(m.updateText, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Key("updated")
			if d.cloud.signedIn {
				k.Button(d.tr("管理额度 ↗"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Size:    desktopkit.SizeSmall,
				}).Key("manage").OnClick(func() {
					defer d.publishView()
					_ = d.openExternalURL(d.cloudUsageManageURL())
				})
			}
		})
	})
}

func (d *viewState) cloudQuotaNotices(k desktopkit.Kit, cfg *config.Config, m relayUsageSummary) {
	if d.cloud.usageErr != "" {
		d.cloudQuotaError(k, cfg)
	} else if !d.cloud.reauthRequired && m.level == "err" {
		ui.Row().Key("exhausted-bar").Style(style.Wrap(true), style.Padding(10, 16), style.GapX(12), style.GapY(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(k.Color("background-tertiary-error")), style.MinWidth(0)).Children(func() {
			ui.Text(d.tr("本月混合中转额度已用完。设备在线时仍优先 P2P 直连同步，不受影响；您也可切换自建中转。")).Key("msg").
				Style(style.FontSize(12), style.TextColor(k.Color("text-error-primary")), style.Basis(180), style.Grow(1), style.MinWidth(0))
			k.Button(d.tr("切换自建"), desktopkit.ButtonProps{
				Size: desktopkit.SizeSmall,
			}).Key("switch-self").OnClick(func() {
				defer d.publishView()
				d.settings.Value = "sync"
			})
		})
	} else if !d.cloud.reauthRequired && m.level == "warn" {
		ui.Row().Key("warn-bar").Style(style.Wrap(true), style.Padding(10, 16), style.GapX(12), style.GapY(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(k.Color("status-yellow-background")), style.MinWidth(0)).Children(func() {
			ui.Textf(d.tr("本月额度即将用完（已用 %s）。设备在线时优先 P2P 直连，不消耗中转额度。"), m.pctLabel).Key("msg").
				Style(style.FontSize(12), style.TextColor(k.Color("status-yellow-text")), style.Basis(180), style.Grow(1), style.MinWidth(0))
		})
	}
}

func (d *viewState) cloudQuotaError(k desktopkit.Kit, cfg *config.Config) {
	settingsFooterBar(k, d.cloud.usageErr, true, func() {
		k.Button(d.tr("重试"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Disabled: d.cloud.usageLoading,
		}).Key("retry").OnClick(func() {
			if d.cloud.usageLoading {
				return
			}
			defer d.publishView()
			d.refreshCloudUsage(*cfg)
		})
	})
}

func (d *viewState) startCloudLogin(curCfg config.Config, autoEnableRelay bool) {
	if d.cloud.busy {
		return
	}
	baseCtx := d.live.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
	d.cloud.busy = true
	d.cloud.busySince = time.Now()
	d.cloud.busyLabel = d.tr("等待浏览器登录…")
	d.cloud.err = ""
	d.cloud.cancel = cancel
	if d.live.ctx != nil {
		d.live.scheduleWake(d)
	}

	loginFn := d.cloud.loginFn
	if loginFn == nil {
		loginFn = cloudauth.Login
	}
	profileDir := d.cloudProfileDir()
	deviceName := strings.TrimSpace(curCfg.DeviceName)
	useOfficialRelay := autoEnableRelay && strings.TrimSpace(curCfg.Sync.Relay.URL) == ""
	mgr := d.newCloudManager(profileDir, deviceName)
	httpCli := d.cloud.httpClient
	live := d.live
	results := live.results

	go func() {
		defer cancel()
		sess, err := loginFn(ctx, cloudauth.LoginOptions{
			DeviceName:  deviceName,
			HTTPClient:  httpCli,
			OpenBrowser: d.openExternalURL,
		})
		if err == nil {
			sess, err = mgr.SetSession(sess)
		}
		var cred cloudauth.DeviceCredential
		var hasCred bool
		if err == nil && useOfficialRelay {
			var rerr error
			cred, sess, rerr = mgr.EnsureDeviceCredential(ctx)
			if rerr == nil {
				hasCred = true
			} else {
				err = rerr
			}
		}
		// Snapshot cancellation before defer cancel() fires on goroutine exit,
		// because live.results is buffered and post() runs later on the view thread.
		canceled := ctx.Err() == context.Canceled
		post := func() {
			d.cloud.busy = false
			d.cloud.busySince = time.Time{}
			d.cloud.busyLabel = ""
			d.cloud.cancel = nil
			d.cloud.lastStatAt = time.Time{}
			if sess.EffectiveState() == cloudauth.SessionStateActive {
				d.clearCloudUsage()
				d.cloud.signedIn = true
				d.cloud.reauthRequired = false
				d.cloud.session = sess
			} else if sess.EffectiveState() == cloudauth.SessionStateReauthRequired {
				d.cloud.signedIn = false
				d.cloud.reauthRequired = true
				d.cloud.session = sess
			}
			if err != nil {
				if canceled {
					return
				}
				d.cloud.err = fmt.Sprintf(d.tr("登录失败：%v"), err)
				return
			}
			d.cloud.err = ""
			if hasCred {
				d.applyCloudRelayCredential(cred)
			}
		}
		select {
		case results <- post:
			live.wake()
		case <-baseCtx.Done():
		}
	}()
}

func (d *viewState) provisionCloudRelay(curCfg config.Config) {
	if d.cloud.busy || !d.cloud.signedIn {
		return
	}
	baseCtx := d.live.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 30*time.Second)
	d.cloud.busy = true
	d.cloud.busySince = time.Now()
	d.cloud.busyLabel = d.tr("正在配置中转…")
	d.cloud.err = ""
	d.cloud.cancel = cancel
	if d.live.ctx != nil {
		d.live.scheduleWake(d)
	}

	profileDir := d.cloudProfileDir()
	deviceName := strings.TrimSpace(curCfg.DeviceName)
	mgr := d.newCloudManager(profileDir, deviceName)
	sess := d.cloud.session
	live := d.live
	results := live.results

	go func() {
		defer cancel()
		if profileDir == "" {
			_, _ = mgr.SetSession(sess)
		}
		cred, updated, err := mgr.EnsureDeviceCredential(ctx)
		post := func() {
			d.cloud.busy = false
			d.cloud.busySince = time.Time{}
			d.cloud.busyLabel = ""
			d.cloud.cancel = nil
			d.cloud.lastStatAt = time.Time{}
			if err != nil {
				if updated.EffectiveState() == cloudauth.SessionStateReauthRequired {
					d.cloud.signedIn = false
					d.cloud.reauthRequired = true
					d.cloud.session = updated
				}
				d.cloud.err = fmt.Sprintf(d.tr("配置中转失败：%v"), err)
				return
			}
			d.cloud.signedIn = true
			d.cloud.reauthRequired = false
			d.cloud.session = updated
			d.cloud.err = ""
			d.applyCloudRelayCredential(cred)
		}
		select {
		case results <- post:
			live.wake()
		case <-baseCtx.Done():
		}
	}()
}

func (d *viewState) startCloudLogout(curCfg config.Config) {
	if d.cloud.busy || !d.cloud.signedIn {
		return
	}
	baseCtx := d.live.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	d.cloud.busy = true
	d.cloud.busySince = time.Now()
	d.cloud.busyLabel = d.tr("正在退出…")
	d.cloud.err = ""
	d.cloud.cancel = cancel

	profileDir := d.cloudProfileDir()
	mgr := d.newCloudManager(profileDir, "")
	sess := d.cloud.session
	live := d.live
	results := live.results

	go func() {
		defer cancel()
		if profileDir == "" {
			_, _ = mgr.SetSession(sess)
		}
		_ = mgr.Logout(ctx)
		post := func() {
			d.cloud.busy = false
			d.cloud.busySince = time.Time{}
			d.cloud.busyLabel = ""
			d.cloud.cancel = nil
			d.cloud.lastStatAt = time.Time{}
			d.cloud.signedIn = false
			d.cloud.reauthRequired = false
			d.cloud.session = cloudauth.Session{}
			d.cloud.err = ""
			d.clearCloudUsage()
			liveCfg := d.live.config.Current().Config
			if strings.TrimSpace(liveCfg.Sync.Relay.URL) == "" && liveCfg.Sync.Relay.Enabled && !hasRelayFallbackKey(liveCfg) {
				relay := liveCfg.Sync.Relay
				relay.Enabled = false
				d.editSettings(settings.Relay(relay))
			}
		}
		select {
		case results <- post:
			live.wake()
		case <-baseCtx.Done():
		}
	}()
}

func (d *viewState) applyCloudRelayCredential(_ cloudauth.DeviceCredential) {
	nextCfg := d.live.config.Current().Config
	nextCfg.Sync.Relay.Enabled = true
	// Keep sync.relay.url empty so official mode stays official even when Cloud
	// advertises a non-default relay origin inside cloud-session.json.
	nextCfg.Sync.Relay.URL = ""
	d.relay.urlDraft = nextCfg.Sync.Relay.URL
	d.relay.urlSynced = nextCfg.Sync.Relay.URL
	d.editSettings(settings.Relay(nextCfg.Sync.Relay))
}
