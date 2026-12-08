package desktopui

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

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
	if d.live == nil || (d.live.client == nil && d.cloud.usageFetchFn == nil) || !showsOfficialRelayQuota(cfg) || !d.cloud.signedIn || d.cloud.busy || d.cloud.usageLoading {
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
	if d.live == nil || !showsOfficialRelayQuota(cfg) ||
		!d.cloud.signedIn || d.cloud.busy || d.cloud.usageLoading {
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
			if !showsOfficialRelayQuota(live.config.Config) {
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
	if d.live == nil || strings.TrimSpace(d.live.config.Path) == "" {
		return ""
	}
	return filepath.Dir(d.live.config.Path)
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

func (d *viewState) cloudSettingsContent(c *ui.Context, k desktopkit.Kit, cfg *config.Config) {
	d.cloudAccountGroup(c, k, cfg)
	d.cloudServicesGroup(c, k, cfg)
}

func (d *viewState) cloudAccountGroup(c *ui.Context, k desktopkit.Kit, cfg *config.Config) {
	d.ensureCloudSessionLoaded()
	l := d.live

	trailing := func() {
		switch {
		case d.cloud.showBusy():
			settingsPill(c.Key("cloud-pill"), k, d.cloud.busyLabel, desktopkit.StatusWarning, true, false)
		case d.cloud.signedIn:
			settingsPill(c.Key("cloud-pill"), k, d.tr("已登录"), desktopkit.StatusPositive, true, false)
		case d.cloud.reauthRequired:
			settingsPill(c.Key("cloud-pill"), k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
		default:
			settingsPill(c.Key("cloud-pill"), k, d.tr("未登录"), desktopkit.StatusNeutral, false, false)
		}
	}

	k.SettingsGroup(c.Key("cloud-account"), desktopkit.SettingsGroupProps{
		Title:    d.tr("账号"),
		Trailing: trailing,
	}, func() {
		switch {
		case d.cloud.signedIn:
			var tierExtra func()
			if d.cloud.usageLoaded {
				if tier := d.relayUsageMetrics().tierLabel; tier != "" {
					tierExtra = func() {
						settingsPill(c.Key("cloud-tier-pill"), k, tier, desktopkit.StatusInfo, false, false)
					}
				}
			}
			k.SettingsRow(c.Key("cloud-user"), desktopkit.SettingsRowProps{
				Label:       d.cloud.session.User.DisplayLabel(),
				Description: d.tr("已连接，可使用云服务功能。"),
			}, tierExtra, func() {
				if k.Button(c.Key("cloud-logout"), d.tr("退出登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Destructive,
					Disabled: l.showBusy() || d.cloud.showBusy(),
				}).Clicked() && !l.busy && !d.cloud.busy {
					d.startCloudLogout(*cfg)
				}
			})
		case d.cloud.reauthRequired:
			accountLabel := d.cloud.session.User.DisplayLabel()
			if accountLabel == "" {
				accountLabel = d.tr("云服务账号")
			}
			k.SettingsRow(c.Key("cloud-reauth"), desktopkit.SettingsRowProps{
				Label:       accountLabel,
				Description: d.tr("登录已失效，请重新登录以恢复官方服务。"),
			}, nil, func() {
				if k.Button(c.Key("cloud-reauth-btn"), d.tr("重新登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: l.showBusy() || d.cloud.showBusy(),
				}).Clicked() && !l.busy && !d.cloud.busy {
					d.startCloudLogin(*cfg, true)
				}
			})
		default:
			k.SettingsRow(c.Key("cloud-signin"), desktopkit.SettingsRowProps{
				Label:       d.tr("登录账号"),
				Description: d.tr("登录后可使用官方中转等云功能。"),
			}, nil, func() {
				if d.cloud.showBusy() {
					if k.Button(c.Key("cloud-cancel"), d.tr("取消"), desktopkit.ButtonProps{
						Size: desktopkit.SizeSmall,
					}).Clicked() {
						if d.cloud.cancel != nil {
							d.cloud.cancel()
							d.cloud.cancel = nil
						}
						d.cloud.busy = false
						d.cloud.busySince = time.Time{}
						d.cloud.busyLabel = ""
						d.cloud.err = ""
					}
				} else if k.Button(c.Key("cloud-login-btn"), d.tr("登录"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: l.showBusy() || d.cloud.showBusy(),
				}).Clicked() && !l.busy && !d.cloud.busy {
					d.startCloudLogin(*cfg, true)
				}
			})
		}

		if d.cloud.err != "" {
			settingsNoteRow(c.Key("cloud-err"), k, d.cloud.err)
		}
	})
}

func (d *viewState) cloudServicesGroup(c *ui.Context, k desktopkit.Kit, cfg *config.Config) {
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
			if k.Button(c.Key("cloud-refresh-usage"), label, desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: d.cloud.usageLoading,
				Busy:     d.cloud.usageLoading,
			}).Clicked() && !d.cloud.usageLoading {
				d.refreshCloudUsage(*cfg)
			}
		}
	}

	footerText := d.tr("所有登录同一账号的设备共享月度额度，按月（UTC）自动重置；用量统计可能存在短暂结算延迟；设备在线时优先 P2P 直连，不消耗额度。")
	if customRelay {
		footerText = d.tr("自建中转服务独立于 Unic Cloud 账号与月度配额体系。")
	}

	k.SettingsGroup(c.Key("cloud-services"), desktopkit.SettingsGroupProps{
		Title:    d.tr("可用服务"),
		Trailing: svcTrailing,
		Footer:   footerText,
	}, func() {
		switch {
		case customRelay:
			k.SettingsRow(c.Key("cloud-svc-relay"), desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("当前使用自建服务，可在同步设置中调整。"),
			}, nil, func() {
				if k.Button(c.Key("cloud-svc-relay-open"), d.tr("前往同步"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall,
				}).Clicked() {
					d.settings.Value = "sync"
				}
			})
		case officialReady:
			pillText, pillTone := d.tr("已开启"), desktopkit.StatusPositive
			if d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0 {
				switch d.relayUsageMetrics().level {
				case "err":
					pillText, pillTone = d.tr("额度已用完"), desktopkit.StatusCritical
				case "warn":
					pillText, pillTone = d.tr("即将用完"), desktopkit.StatusWarning
				}
			}
			k.SettingsRow(c.Key("cloud-svc-relay"), desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
			}, nil, func() {
				ui.Row(c.Key("cloud-svc-relay-actions")).Gap(8).AlignItems(ui.Center).Children(func() {
					settingsPill(c.Key("cloud-svc-relay-pill"), k, pillText, pillTone, true, false)
					if k.Button(c.Key("cloud-svc-relay-open"), d.tr("设置"), desktopkit.ButtonProps{
						Size: desktopkit.SizeSmall,
					}).Clicked() {
						d.settings.Value = "sync"
					}
				})
			})
		case d.cloud.signedIn:
			k.SettingsRow(c.Key("cloud-svc-relay"), desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，上线后自动接收。"),
			}, nil, func() {
				if k.Button(c.Key("cloud-svc-relay-enable"), d.tr("开启"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Variant:  desktopkit.Primary,
					Disabled: l.showBusy() || d.cloud.showBusy(),
				}).Clicked() && !l.busy && !d.cloud.busy {
					d.provisionCloudRelay(*cfg)
				}
			})
		case d.cloud.reauthRequired:
			k.SettingsRow(c.Key("cloud-svc-relay"), desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("登录已失效，请重新登录。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(c.Key("cloud-svc-relay-pill"), k, d.tr("需重新登录"), desktopkit.StatusWarning, true, false)
			})
		default:
			k.SettingsRow(c.Key("cloud-svc-relay"), desktopkit.SettingsRowProps{
				Label:       d.tr("混合中转"),
				Description: d.tr("设备离线时加密暂存，登录后即可开启。"),
				Dim:         true,
			}, nil, func() {
				settingsPill(c.Key("cloud-svc-relay-pill"), k, d.tr("需登录"), desktopkit.StatusNeutral, false, false)
			})
		}

		if !customRelay && (d.cloud.signedIn || (d.cloud.reauthRequired && d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0)) {
			d.cloudQuotaMeterBlock(c.Key("cloud-quota-meter"), k, cfg)
		}
	})
}

func (d *viewState) cloudQuotaMeterBlock(c *ui.Context, k desktopkit.Kit, cfg *config.Config) {
	if d.cloud.usageLoading && !d.cloud.usageLoaded {
		ui.Column(c.Key("loading")).Padding(14, 16).Gap(10).MinWidth(0).Children(func() {
			k.Text(c.Key("lbl"), d.tr("正在读取本月混合中转用量…"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			k.ProgressBar(c.Key("bar"), desktopkit.ProgressBarProps{Label: d.tr("正在读取本月混合中转用量…")})
		})
		return
	}

	if d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0 {
		u := d.cloud.usage
		m := d.relayUsageMetrics()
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

		block := ui.Column(c.Key("meter")).Padding(15, 16).Gap(11).MinWidth(0)
		if d.cloud.reauthRequired {
			block.Opacity(0.62)
		}
		block.Children(func() {
			ui.Row(c.Key("head")).Wrap().AlignItems(ui.Baseline).Justify(ui.SpaceBetween).Gap(8).MinWidth(0).Children(func() {
				ui.Row(c.Key("left")).Wrap().AlignItems(ui.Baseline).Gap(7).Children(func() {
					ui.Text(c.Key("primary"), humanBytes(u.UsedBytes)).FontSize(20).FontWeight(700).TextColor(k.Color("text-primary"))
					k.Text(c.Key("sub"), d.tr("本月已用"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
				})
				capLabel := fmt.Sprintf("%s %s (%s)", d.tr("额度"), humanBytes(u.QuotaBytes), m.pctLabel)
				k.Text(c.Key("cap"), capLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})

			ui.Row(c.Key("bar")).FillWidth().Height(8).Radius(4).Clip().Background(k.Color("background-tertiary-default")).AccessHidden(true).Children(func() {
				if m.pct > 0 {
					ui.Box(c.Key("used")).Grow(float32(m.pct)).FillHeight().Background(fillCol)
				}
				if remPct > 0 {
					ui.Box(c.Key("rem")).Grow(float32(remPct)).FillHeight()
				}
			})

			ui.Row(c.Key("facts")).Wrap().Gap(8).MinWidth(0).Children(func() {
				tiles := []struct {
					id, label, value string
					col              ui.Color
				}{
					{"remaining", d.tr("剩余可用"), humanBytes(m.remaining), remCol},
					{"reset", d.tr("下次重置（本地时间）"), m.resetText, k.Color("text-primary")},
					{"max", d.tr("服务端单次上限"), humanBytes(m.maxBytes), k.Color("text-primary")},
				}
				for _, tile := range tiles {
					ui.Column(c.Key(tile.id)).Basis(160).Grow(1).MinWidth(130).Padding(9, 11).Gap(2).Radius(9).
						Background(k.SubtleCardSurface()).Border(1, k.Color("border-button-default")).Children(func() {
						k.Text(c.Key("l"), tile.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
						ui.Text(c.Key("v"), tile.value).FontSize(13.5).FontWeight(600).TextColor(tile.col).SingleLine()
					})
				}
			})

			ui.Row(c.Key("foot")).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).MinWidth(0).Children(func() {
				k.Text(c.Key("updated"), m.updateText, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
				if d.cloud.signedIn {
					if k.Button(c.Key("manage"), d.tr("管理额度 ↗"), desktopkit.ButtonProps{
						Variant: desktopkit.Subtle,
						Size:    desktopkit.SizeSmall,
					}).Clicked() {
						_ = d.openExternalURL(d.cloudUsageManageURL())
					}
				}
			})
		})

		if d.cloud.usageErr != "" {
			settingsFooterBar(c.Key("err-bar"), k, d.cloud.usageErr, true, func() {
				if k.Button(c.Key("retry"), d.tr("重试"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: d.cloud.usageLoading,
				}).Clicked() && !d.cloud.usageLoading {
					d.refreshCloudUsage(*cfg)
				}
			})
		} else if !d.cloud.reauthRequired && m.level == "err" {
			ui.Row(c.Key("exhausted-bar")).Wrap().Padding(10, 16).GapX(12).GapY(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Background(k.Color("background-tertiary-error")).MinWidth(0).Children(func() {
				ui.Text(c.Key("msg"), d.tr("本月混合中转额度已用完。设备在线时仍优先 P2P 直连同步，不受影响；您也可切换自建中转。")).
					FontSize(12).TextColor(k.Color("text-error-primary")).Basis(180).Grow(1).MinWidth(0)
				if k.Button(c.Key("switch-self"), d.tr("切换自建"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall,
				}).Clicked() {
					d.settings.Value = "sync"
				}
			})
		} else if !d.cloud.reauthRequired && m.level == "warn" {
			ui.Row(c.Key("warn-bar")).Wrap().Padding(10, 16).GapX(12).GapY(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Background(k.Color("status-yellow-background")).MinWidth(0).Children(func() {
				ui.Text(c.Key("msg"), fmt.Sprintf(d.tr("本月额度即将用完（已用 %s）。设备在线时优先 P2P 直连，不消耗中转额度。"), m.pctLabel)).
					FontSize(12).TextColor(k.Color("status-yellow-text")).Basis(180).Grow(1).MinWidth(0)
			})
		}
		return
	}

	if d.cloud.usageErr != "" {
		settingsFooterBar(c.Key("err-only"), k, d.cloud.usageErr, true, func() {
			if k.Button(c.Key("retry"), d.tr("重试"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: d.cloud.usageLoading,
			}).Clicked() && !d.cloud.usageLoading {
				d.refreshCloudUsage(*cfg)
			}
		})
	}
}

func (d *viewState) startCloudLogin(curCfg config.Config, autoEnableRelay bool) {
	if d.live == nil || d.cloud.busy {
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
	if d.live == nil || d.cloud.busy || !d.cloud.signedIn {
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
	if d.live == nil || d.cloud.busy || !d.cloud.signedIn {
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
			liveCfg := d.live.config.Config
			if strings.TrimSpace(liveCfg.Sync.Relay.URL) == "" && liveCfg.Sync.Relay.Enabled && !hasRelayFallbackKey(liveCfg) {
				nextCfg := liveCfg
				nextCfg.Sync.Relay.Enabled = false
				d.saveLiveConfig(nextCfg)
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
	nextCfg := d.live.config.Config
	nextCfg.Sync.Relay.Enabled = true
	// Keep sync.relay.url empty so official mode stays official even when Cloud
	// advertises a non-default relay origin inside cloud-session.json.
	nextCfg.Sync.Relay.URL = ""
	d.relay.urlDraft = nextCfg.Sync.Relay.URL
	d.relay.urlSynced = nextCfg.Sync.Relay.URL
	d.saveLiveConfig(nextCfg)
}
