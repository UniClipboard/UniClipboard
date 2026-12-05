package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/identity"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type derpRecoveryState struct {
	peerID, fingerprint string
	issue, confirmed    bool
	input, message      string
	output              api.DERPRecoveryTicket
}

func derpRecoveryPeer(v *device) bool {
	return v != nil && slices.ContainsFunc(v.bindings, func(b deviceBinding) bool {
		return b.instanceID == string(engine.BackendTailcat) && b.state == "authorized"
	})
}

func (d *viewState) derpRecoveryCard(c *ui.Context, k desktopkit.Kit, v *device) {
	l := d.live
	if l == nil || l.config.DERP == nil || !derpRecoveryPeer(v) {
		return
	}
	if _, err := identity.NormalizeFingerprint(v.fingerprint); err != nil {
		return
	}
	status := l.config.DERP
	canIssue := status.MigrationState == "prepared" || status.MigrationState == "committed" ||
		(status.MigrationState == "required" && status.EnrollmentState == "pending" && status.ErrorCode == "")
	canIssue = canIssue && !slices.Contains(l.config.RestartRequired, "sync.relay.managed_derp") &&
		!slices.Contains(l.config.RestartRequired, "sync.derp_map_url")
	deviceSectionCard(c, k).Children(func() {
		deviceSectionHeader(c.Key("head"), k, d.tr("恢复 DERP 连接"), d.tr("旧地址不可用时，可与此设备交换一次性恢复票据。"), func() {
			ui.Row(c.Key("actions")).Wrap().Gap(8).Children(func() {
				d.recoveryOpenButton(c.Key("issue"), k, v, true, canIssue)
				d.recoveryOpenButton(c.Key("join"), k, v, false, true)
			})
		})
	})
}

func (d *viewState) recoveryOpenButton(c *ui.Context, k desktopkit.Kit, v *device, issue, available bool) {
	l := d.live
	label := d.tr("使用恢复票据")
	if issue {
		label = d.tr("生成恢复票据")
	}
	enabled := available && l.config.Config.Sync.Enabled
	if k.Button(c, label, desktopkit.ButtonProps{
		Size: desktopkit.SizeSmall, Disabled: !enabled || l.showBusy(),
	}).Clicked() && enabled && !l.busy {
		d.derpRecovery = &derpRecoveryState{peerID: v.id, fingerprint: v.fingerprint, issue: issue}
	}
}

func (d *viewState) derpRecoveryDialog(c *ui.Context, k desktopkit.Kit) {
	s := d.derpRecovery
	if s == nil || d.live == nil {
		return
	}
	v := d.deviceByID(s.peerID)
	if d.page != "devices" || !derpRecoveryPeer(v) || v.fingerprint != s.fingerprint {
		d.derpRecovery = nil
		return
	}
	if s.output.Ticket != "" && time.Now().UnixMilli() >= s.output.ExpiresAtMs {
		s.output = api.DERPRecoveryTicket{}
		s.confirmed = false
		s.message = "恢复票据已过期。请生成新票据。"
	}
	label := d.tr("使用恢复票据")
	if s.issue {
		label = d.tr("生成恢复票据")
	}
	open := true
	k.Dialog(c, desktopkit.DialogProps{Open: &open, Title: label, Description: v.displayName(), Width: 500}, func() {
		ui.Column(c.Key("content")).Gap(12).Children(func() {
			k.Text(c.Key("instructions"), d.tr("请与对方核对下面的完整设备指纹。"), secondary)
			k.Text(c.Key("fingerprint"), identity.FormatFingerprintGroups(s.fingerprint), desktopkit.TextProps{Monospace: true, Emphasized: true})
			if s.output.Ticket != "" {
				d.derpRecoveryOutput(c, k, s)
			} else {
				d.derpRecoveryInput(c, k, s, label)
			}
			if s.message != "" {
				k.Text(c.Key("message"), d.tr(s.message), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneCritical}).Role(ui.RoleAlert)
			}
		})
	})
	if !open {
		if d.live.derpBusy == "recovery" {
			c.Invalidate()
		} else {
			d.derpRecovery = nil
		}
	}
}

func (d *viewState) derpRecoveryOutput(c *ui.Context, k desktopkit.Kit, s *derpRecoveryState) {
	k.Text(c.Key("sharing"), d.tr("仅将票据发送给已核对指纹的设备。"), secondary)
	expiry := time.UnixMilli(s.output.ExpiresAtMs).Format("15:04:05")
	k.Text(c.Key("expiry"), fmt.Sprintf(d.tr("票据有效至 %s。"), expiry), footnote)
	ui.Row(c.Key("actions")).Gap(8).Justify(ui.End).Children(func() {
		if k.Button(c.Key("close"), d.tr("关闭"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).Clicked() {
			d.derpRecovery = nil
		}
		if k.Button(c.Key("copy"), d.tr("复制票据"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Clicked() && time.Now().UnixMilli() < s.output.ExpiresAtMs {
			if err := mygo.Clipboard.Write(transfer.TextData(s.output.Ticket), mygo.ClipboardOptions{Concealed: true}); err != nil {
				s.message = "无法复制恢复票据。"
				return
			}
			s.message = ""
			d.toastInfo(d.tr("已复制完整票据"))
		}
	})
}

func (d *viewState) derpRecoveryInput(c *ui.Context, k desktopkit.Kit, s *derpRecoveryState, label string) {
	l := d.live
	busy := l.showDelayedBusy()
	if !s.issue {
		field := k.FormField(c.Key("ticket"), desktopkit.FormFieldProps{
			Label: d.tr("恢复票据"), Value: &s.input, Password: true, Disabled: busy,
			RevealShow: d.tr("显示口令"), RevealHide: d.tr("隐藏口令"),
		})
		if field.Edited && !l.busy {
			s.confirmed = false
			s.message = ""
		}
	}
	k.Checkbox(c.Key("confirm"), &s.confirmed, desktopkit.CheckboxProps{Label: d.tr("我已核对完整指纹，两台设备上的指纹一致。"), Disabled: busy})
	enabled := s.confirmed && (s.issue || strings.TrimSpace(s.input) != "")
	ui.Row(c.Key("actions")).Gap(8).Justify(ui.End).Children(func() {
		if k.Button(c.Key("cancel"), d.tr("取消"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: busy}).Clicked() && !l.busy {
			d.derpRecovery = nil
		}
		if k.Button(c.Key("submit"), label, desktopkit.ButtonProps{
			Size: desktopkit.SizeSmall, Variant: desktopkit.Primary, Disabled: !enabled || busy, Busy: l.derpBusy == "recovery" && busy,
		}).Clicked() && enabled && !l.busy {
			d.submitDERPRecovery(s)
		}
	})
}

func (d *viewState) submitDERPRecovery(s *derpRecoveryState) {
	l := d.live
	if l.busy || d.derpRecovery != s || !s.confirmed {
		return
	}
	input := strings.TrimSpace(s.input)
	if !s.issue && (!strings.HasPrefix(input, "unic-recovery-v1:") || len(input) > 20<<10) {
		s.message = "恢复票据无效。请粘贴完整票据。"
		return
	}
	s.message = ""
	l.startBusy("正在处理…")
	l.derpBusy = "recovery"
	if !l.enqueueWithin(func(ctx context.Context) func() {
		var output api.DERPRecoveryTicket
		var err error
		if s.issue {
			output, err = l.client.ExportDERPRecovery(ctx, s.peerID, s.fingerprint)
		} else {
			err = l.client.JoinDERPRecovery(ctx, input, s.fingerprint)
		}
		return func() {
			defer l.stopBusy()
			if d.derpRecovery != s {
				return
			}
			if err != nil {
				s.message = derpRecoveryError(api.ReasonOf(err), s.issue)
				return
			}
			if s.issue {
				if output.Ticket == "" || time.Now().UnixMilli() >= output.ExpiresAtMs {
					s.message = "无法生成恢复票据。请检查本机的托管 DERP 设置。"
					return
				}
				s.output = output
				return
			}
			d.derpRecovery = nil
			l.nextRefresh = time.Time{}
			d.toastInfo(d.tr("已恢复此设备的连接。"))
		}
	}, 30*time.Second) {
		l.stopBusy()
	}
}

func derpRecoveryError(reason string, issue bool) string {
	switch reason {
	case "expired", "resource_expired":
		return "恢复票据已过期。请生成新票据。"
	case "invalid", "invalid_argument":
		if !issue {
			return "恢复票据无效。请粘贴完整票据。"
		}
	case "identity_mismatch", "permission_denied":
		return "请重新核对所选设备的指纹和信任状态。"
	case "restart_required":
		return "需要重启"
	}
	if issue {
		return "无法生成恢复票据。请检查本机的托管 DERP 设置。"
	}
	return "无法恢复连接。请确认对方设备在线，且两台设备都已启用同一个托管 DERP。"
}
