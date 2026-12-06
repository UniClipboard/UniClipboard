package desktopui

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/tcnet"
)

func managedDERPOrigin(raw string) bool {
	origin, err := relaycrypto.NormalizeRelayOrigin(raw)
	if err != nil || origin == relayclient.DefaultURL {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Path == ""
}

func (d *viewState) managedDERPSettings(c *ui.Context, k desktopkit.Kit, cfg *config.Config) {
	l := d.live
	relay := &cfg.Sync.Relay
	managed := relay.ManagedDERP
	eligible := managedDERPOrigin(relay.URL)
	status := l.config.DERP
	active := status != nil && (status.EffectiveMode == "managed" || status.MigrationState != "none" && status.MigrationState != "")
	if !eligible && !managed && !active {
		return
	}
	manual := strings.TrimSpace(cfg.Sync.DERPMapURL) != ""
	desc := d.tr("使用自建服务注册设备的 DERP 连接。")
	switch {
	case manual:
		desc = d.tr("当前设置优先使用手动 DERP 映射。")
	case !eligible:
		desc = d.tr("请填写自建 HTTPS 服务地址。")
	}
	label := d.tr("托管 DERP")
	blocked := !managed && (!eligible || manual)
	k.SettingsRow(c.Key("relay-managed-derp"), desktopkit.SettingsRowProps{Label: label, Description: desc}, nil, func() {
		if k.Switch(c.Key("relay-managed-derp-switch"), &managed, desktopkit.SwitchProps{
			Label: label, Disabled: blocked || l.showDelayedBusy(),
		}).Changed() && !l.busy && !blocked {
			relay.ManagedDERP = managed
			d.saveLiveConfig(*cfg)
			if l.busy {
				l.derpBusy = "save"
			}
		}
	})

	restartKeys := l.config.RestartRequired
	restart := slices.Contains(restartKeys, "sync.relay.managed_derp") || slices.Contains(restartKeys, "sync.derp_map_url")
	if status != nil {
		d.managedDERPStatus(c, k, *status)
		d.managedDERPTransitionRow(c, k, *status, cfg.Sync.Enabled && !restart, eligible && managed && !manual)
	}
	if restart {
		settingsNoteRow(c.Key("relay-managed-derp-restart"), k, d.tr("需要重启"))
	}
}

func (d *viewState) managedDERPStatus(c *ui.Context, k desktopkit.Kit, status tcnet.DERPStatus) {
	mode := "不可用"
	switch status.EffectiveMode {
	case "public":
		mode = "公共 DERP"
	case "manual":
		mode = "手动配置"
	case "managed":
		mode = "托管 DERP"
	}
	enrollment, tone := "未启用", desktopkit.StatusNeutral
	desc := ""
	switch status.EnrollmentState {
	case "registered":
		enrollment, tone = "已注册", desktopkit.StatusPositive
	case "pending":
		enrollment = "等待注册"
	case "unsupported":
		enrollment = "不支持托管 DERP"
	}
	if status.EnrollmentState == "failed" || status.ErrorCode != "" {
		enrollment, tone = "DERP 设置失败", desktopkit.StatusWarning
		desc = d.tr(managedDERPError(status.ErrorCode))
	}
	k.SettingsRow(c.Key("relay-managed-derp-status"), desktopkit.SettingsRowProps{
		Label: d.tr("当前 DERP") + " · " + d.tr(mode), Description: desc,
	}, nil, func() {
		settingsPill(c.Key("relay-managed-derp-status-pill"), k, d.tr(enrollment), tone, true, false)
	})
}

func managedDERPError(code string) string {
	switch code {
	case "invalid_origin":
		return "请填写自建 HTTPS 服务地址。"
	case "missing_access_key", "unauthorized", "permission_denied":
		return "请检查接入密钥和设备权限。"
	case "tls_verification_failed":
		return "请检查中转服务的 TLS 证书。"
	case "invalid_discovery", "invalid_map", "redirect_rejected":
		return "请检查自建服务的 DERP 配置。"
	case "bad_credentials", "credentials_write_failed":
		return "无法读取或保存此设备的 DERP 凭据。"
	default:
		return "请检查 DERP 服务是否可达。"
	}
}

func (d *viewState) managedDERPTransitionRow(c *ui.Context, k desktopkit.Kit, status tcnet.DERPStatus, running, configured bool) {
	l := d.live
	var desc string
	switch status.MigrationState {
	case "required":
		desc = "仍使用原有连接地址。切换时请让已配对设备保持在线。"
	case "prepared":
		desc = "正在验证新地址。原有连接仍可使用。"
	case "committed":
		desc = "已切换连接地址。可恢复到上一个地址。"
	case "rolled_back":
		desc = "已恢复原有连接地址。"
	default:
		return
	}
	start := configured && status.ErrorCode == "" &&
		(status.MigrationState == "required" && status.EnrollmentState == "pending" || status.MigrationState == "rolled_back")
	rollback := status.MigrationState == "committed" || status.MigrationState == "prepared"
	k.SettingsRow(c.Key("relay-derp-transition"), desktopkit.SettingsRowProps{Label: d.tr("设备连接地址"), Description: d.tr(desc)}, nil, func() {
		if !start && !rollback {
			return
		}
		button := "切换连接地址"
		if rollback {
			button = "恢复上一个地址"
		}
		if status.MigrationState == "prepared" {
			button = "取消"
		}
		busy := l.showDelayedBusy()
		if k.Button(c.Key("relay-derp-transition-action"), d.tr(button), desktopkit.ButtonProps{
			Size: desktopkit.SizeSmall, Disabled: !running || busy, Busy: l.derpBusy == "transition" && busy,
		}).Clicked() && !l.busy && running {
			d.beginManagedDERPTransition(rollback)
		}
	})
}

func (d *viewState) beginManagedDERPTransition(rollback bool) {
	l := d.live
	if l.busy {
		return
	}
	l.startBusy("正在处理…")
	l.derpBusy = "transition"
	l.message = ""
	if !l.enqueue(func(ctx context.Context) func() {
		state, err := l.client.BeginDERPTransition(ctx, rollback)
		return func() {
			defer l.stopBusy()
			if err != nil {
				msg := "无法切换连接地址。请确认设备在线后重试。"
				if api.ReasonOf(err) == "restart_required" {
					msg = "需要重启"
				}
				d.toastError(d.tr(msg), desktopkit.ToastOptions{ID: toastIDLiveMessage})
				return
			}
			l.config = state
			d.projectLiveConfig()
		}
	}) {
		l.stopBusy()
	}
}
