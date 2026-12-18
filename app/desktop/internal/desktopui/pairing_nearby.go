package desktopui

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/identity"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	pairingModalWideWidth    float32 = 640
	pairingModalCompactWidth float32 = 432
	nearbyPairingWindowTTL           = 2 * time.Minute
)

var tempLabelPattern = regexp.MustCompile(`^\d{4}$`)

type nearbyPeer struct {
	handle   string
	instance string
	label    string
}

type nearbyPairingState struct {
	status       string // "ready" | "scanning" | "duplicate" | "denied" | "expired"
	localLabel   string
	expiresAt    time.Time
	peers        []nearbyPeer
	outcome      string // "" | "connecting" | "ok" | "deny" | "expired"
	outcomePeer  string
	outcomeRoute string
	notice       string
	onConnect    func(nearbyPeer)
	onRefresh    func()
	onGrantPerm  func()
}

func isTempLabelInput(raw string) bool {
	return tempLabelPattern.MatchString(strings.TrimSpace(raw))
}

func generateTempNumericLabel() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%04d", time.Now().UnixNano()%10000)
	}
	return fmt.Sprintf("%04d", binary.BigEndian.Uint32(b[:])%10000)
}

func (d *viewState) ensureNearbySession(rotate bool) {
	if rotate || d.nearby.localLabel == "" {
		d.nearby.localLabel = generateTempNumericLabel()
		d.nearby.expiresAt = time.Now().Add(nearbyPairingWindowTTL)
	} else if d.nearby.expiresAt.IsZero() {
		d.nearby.expiresAt = time.Now().Add(nearbyPairingWindowTTL)
	}
	if d.nearby.status == "" || (rotate && (d.nearby.status == "duplicate" || d.nearby.status == "expired")) {
		if len(d.nearby.peers) > 0 {
			d.nearby.status = "ready"
		} else {
			d.nearby.status = "scanning"
		}
	}
	d.nearby.outcome = ""
	d.nearby.notice = ""
}

func (d *viewState) nearbyHasDuplicateLabels() bool {
	if d.nearby.status == "duplicate" {
		return true
	}
	seen := make(map[string]string, len(d.nearby.peers))
	for _, p := range d.nearby.peers {
		if prev, ok := seen[p.label]; ok && prev != p.instance {
			return true
		}
		seen[p.label] = p.instance
	}
	return false
}

func (d *viewState) pairingModalIsCompactOutcome() bool {
	switch d.nearby.outcome {
	case "connecting", "ok", "deny", "expired":
		return true
	}
	return false
}

func (d *viewState) pairingModalWidth() float32 {
	if d.pairingModalIsCompactOutcome() {
		return pairingModalCompactWidth
	}
	return pairingModalWideWidth
}

func (d *viewState) pairingSheetTitle() string {
	if d.pairingModalIsCompactOutcome() {
		return ""
	}
	if d.matchingInlinePending() != nil {
		return d.tr("核对身份")
	}
	switch d.deviceTask {
	case "invite":
		return d.tr("显示本机配对码")
	case "connect":
		return d.tr("输入对方配对码")
	case "wait":
		return d.tr("等待对方批准")
	default:
		return d.tr("添加设备")
	}
}

func (d *viewState) deviceTaskSheetHeader(k desktopkit.Kit, open *ui.Signal[bool]) {
	ui.DynamicOn(d.viewRevision().Get, func(_ uint64) {
		isSub := !d.pairingModalIsCompactOutcome() && d.matchingInlinePending() == nil &&
			(d.deviceTask == "invite" || d.deviceTask == "connect")
		title := d.pairingSheetTitle()
		ui.Row().Key("pairing-head-inner").Style(style.Grow(1), style.Align(style.Center), style.Gap(8), style.MinWidth(0)).Children(func() {
			if isSub && d.deviceTaskForID == "" {
				k.Button(d.tr("附近设备"), desktopkit.ButtonProps{
					Variant: desktopkit.Subtle,
					Size:    desktopkit.SizeSmall,
					Icon:    desktopkit.IconBack,
				}).Key("back-nearby").OnClick(func() {
					d.setDeviceTask("nearby")
				})
			}
			if title != "" {
				ui.Text(title).Key("sheet-title").Role(ui.RoleHeading).Level(2).
					Style(style.FontSize(16), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			}
			ui.Spacer()
			ui.ButtonBase().Key("close-modal").Label(d.tr("关闭")).Tooltip(d.tr("关闭")).
				Style(style.Width(28), style.Height(28), style.Radius(8), style.Justify(style.Center), style.Align(style.Center),
					style.TextColor(k.Color("foreground-icon-secondary")),
					style.Hover(style.Background(k.Color("background-secondary-hover")), style.TextColor(k.Color("foreground-icon-primary")))).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
				Children(func() { k.Icon(desktopkit.IconDismiss, 15).AccessHidden(true) }).
				OnClick(func() { open.Set(false) })
		})
	})
}

func (d *viewState) pairingNearbyView(k desktopkit.Kit) {
	denied := d.nearby.status == "denied"
	dup := d.nearbyHasDuplicateLabels()
	hasPeers := !denied && len(d.nearby.peers) > 0

	ui.Column().Key("nearby-root").Style(style.Gap(16)).Children(func() {
		ui.Column().Key("nearby-top").Style(style.Gap(8)).Children(func() {
			d.pairingNearbyHeading(k, denied, hasPeers)
			ui.Row().Key("nearby-grid").Style(style.Gap(12), style.Align(style.Stretch)).Children(func() {
				d.pairingNearbyListCard(k, denied, dup, hasPeers)
				d.pairingLocalLabelCard(k, denied)
			})
		})

		if dup && hasPeers {
			d.pairingDuplicateBanner(k)
		}
		if d.nearby.notice != "" {
			k.Text(d.tr(d.nearby.notice), footnote).Key("nearby-notice")
		}

		d.pairingAltDivider(k)
		d.pairingAltMethodsGrid(k)
	})
}

func (d *viewState) pairingNearbyHeading(k desktopkit.Kit, denied, hasPeers bool) {
	ui.Row().Key("nearby-head").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(d.tr("附近的设备")).Key("t").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		if !denied {
			ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(k.Color("status-lime-text")), style.NoShrink(true))
			statusTxt := d.tr("搜索中")
			if hasPeers {
				statusTxt = d.tr("同一局域网")
			}
			k.Text(statusTxt, footnote).Key("st")
		}
		ui.Spacer()
		k.Text(d.tr("在另一台设备上也打开「添加设备」"), footnote).Key("hint")
	})
}

func (d *viewState) pairingNearbyListCard(k desktopkit.Kit, denied, dup, hasPeers bool) {
	card := ui.Column().Key("nearby-list").Style(
		style.Grow(1), style.MinWidth(0), style.Radius(13),
		style.Background(deviceInsetBg(k, false)),
		style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)),
		style.Justify(style.Center),
	)
	card.Children(func() {
		if denied {
			d.pairingNearbyDeniedBody(k)
			return
		}
		if !hasPeers {
			ui.Column().Key("scanning").Style(style.Padding(24, 18), style.Align(style.Center), style.Gap(6)).Children(func() {
				d.pairingNearbyIconTile(k, desktopkit.IconDevices, false)
				ui.Text(d.tr("正在查找附近的设备…")).Key("title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
				k.Text(d.tr("请在另一台设备上也打开「添加设备」，并保持同一局域网。"), footnote).Key("desc").Style(style.TextAlign(style.Center))
			})
			return
		}
		for idx, peer := range d.nearby.peers {
			if idx > 0 {
				ui.Box().Key(fmt.Sprintf("sep-%d", idx)).Style(style.Height(1), style.Background(k.Color("separator-border")))
			}
			d.pairingNearbyPeerRow(k, idx, peer, dup)
		}
	})
}

func (d *viewState) pairingNearbyDeniedBody(k desktopkit.Kit) {
	ui.Column().Key("denied").Style(style.Padding(22, 18), style.Align(style.Center), style.Gap(8)).Children(func() {
		d.pairingNearbyIconTile(k, desktopkit.IconLock, true)
		ui.Text(d.tr("未开启本地网络权限")).Key("title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
		k.Text(d.tr("开启后可直接发现同一局域网中的设备，也可以改用下方配对码连接。"), footnote).Key("desc").Style(style.TextAlign(style.Center))
		if d.nearby.onGrantPerm != nil {
			k.Button(d.tr("开启本地网络权限"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("grant-perm").OnClick(func() {
				defer d.publishView()
				d.nearby.onGrantPerm()
			})
		}
	})
}

func (d *viewState) pairingNearbyPeerRow(k desktopkit.Kit, idx int, peer nearbyPeer, dup bool) {
	p := peer
	ui.Row().Key(fmt.Sprintf("peer-%d-%s", idx, p.handle)).Style(style.Padding(12, 14), style.Gap(11), style.Align(style.Center)).Children(func() {
		d.pairingNearbyIconTile(k, desktopkit.IconDevices, dup)
		ui.Column().Key("meta").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(fmt.Sprintf("%s · %s", d.tr("附近的设备"), p.label)).Key("name").
				Style(style.FontSize(13.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			sub := d.tr("同一局域网")
			if dup {
				sub = d.tr("标识重复 · 请刷新后重试")
			}
			k.Text(sub, footnote).Key("sub")
		})
		k.Button(d.tr("连接"), desktopkit.ButtonProps{
			Variant:  desktopkit.Primary,
			Size:     desktopkit.SizeSmall,
			Disabled: dup,
		}).Key("connect-" + p.handle).OnClick(func() {
			defer d.publishView()
			d.selectNearbyPeer(p)
		})
	})
}

func (d *viewState) pairingNearbyIconTile(k desktopkit.Kit, icon desktopkit.IconName, warn bool) {
	bg := deviceCardBg(k)
	border := deviceCardBorder(k)
	fg := k.Color("accent-500")
	if warn {
		bg = k.Color("status-yellow-background")
		border = bg
		fg = k.Color("status-yellow-text")
	}
	ui.Row().Style(style.Width(34), style.Height(34), style.Radius(9), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true),
		style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
		k.Icon(icon, 16).Style(style.TextColor(fg)).AccessHidden(true)
	})
}

func (d *viewState) pairingLocalLabelCard(k desktopkit.Kit, denied bool) {
	ui.Column().Key("self-label").Style(
		style.Width(196), style.NoShrink(true), style.Radius(13), style.Padding(14, 14, 12, 14),
		style.Background(deviceInsetBg(k, false)),
		style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)),
		style.Gap(8), style.Justify(style.SpaceBetween),
	).Children(func() {
		ui.Row().Key("top").Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			k.Text(d.tr("本机临时标识"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true})
			if !denied {
				ui.ButtonBase().Key("refresh-label").Label(d.tr("刷新临时标识")).Tooltip(d.tr("刷新临时标识")).
					Style(style.Width(24), style.Height(24), style.Radius(6), style.Justify(style.Center), style.Align(style.Center),
						style.TextColor(k.Color("foreground-icon-secondary")),
						style.Hover(style.Background(k.Color("background-secondary-hover")), style.TextColor(k.Color("foreground-icon-primary")))).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1).
					Children(func() { k.Icon(desktopkit.IconRetry, 13).AccessHidden(true) }).
					OnClick(func() {
						defer d.publishView()
						d.refreshNearbySession()
					})
			}
		})

		if denied {
			k.Text(d.tr("开启本地网络权限后将自动生成临时标识。"), footnote).Key("denied-hint")
			return
		}

		ui.Column().Key("digits-wrap").Style(style.Gap(6)).Children(func() {
			spaced := strings.Join(strings.Split(d.nearby.localLabel, ""), " ")
			ui.Text(spaced).Key("digits").Style(
				style.Font("monospace"), style.FontSize(26), style.FontWeight(700),
				style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true),
			)
			k.Text(fmt.Sprintf(d.tr("在另一台设备上点选 %s 也可连接到本机"), d.nearby.localLabel), footnote).Key("self-hint")
		})

		ui.Column().Key("ttl-wrap").Style(style.Gap(6)).Children(func() {
			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			remaining := deviceCountdown(d.nearby.expiresAt)
			ui.Row().Key("ttl-row").Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				k.Text(d.tr("退出窗口失效"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
				ui.Text(func() string {
					sec := remaining.Get()
					return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
				}).Key("ttl").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(k.Color("text-tertiary")))
			})
		})
	})
}

func (d *viewState) pairingDuplicateBanner(k desktopkit.Kit) {
	ui.Row().Key("dup-banner").Style(
		style.Padding(10, 12), style.Radius(10), style.Gap(10), style.Align(style.Center),
		style.Background(k.Color("status-yellow-background")),
	).Children(func() {
		k.Icon(desktopkit.IconWarning, 15).Style(style.TextColor(k.Color("status-yellow-text")), style.Shrink(0)).AccessHidden(true)
		ui.Text(d.tr("附近出现重复临时标识，为防误连已暂停直接连接。")).Key("msg").
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FontWeight(500), style.TextColor(k.Color("status-yellow-text")))
		k.Button(d.tr("刷新标识"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconRetry}).Key("dup-refresh").OnClick(func() {
			defer d.publishView()
			d.refreshNearbySession()
		})
	})
}

func (d *viewState) pairingAltDivider(k desktopkit.Kit) {
	ui.Row().Key("alt-div").Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Box().Key("l").Style(style.Grow(1), style.Height(1), style.Background(k.Color("separator-border")))
		k.Text(d.tr("不在同一局域网？使用其他连接方式"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
		ui.Box().Key("r").Style(style.Grow(1), style.Height(1), style.Background(k.Color("separator-border")))
	})
}

func (d *viewState) pairingAltMethodsGrid(k desktopkit.Kit) {
	ui.Row().Key("alt-grid").Style(style.Gap(10), style.Align(style.Stretch)).Children(func() {
		d.pairingAltMethodCard(k, "alt-invite", desktopkit.IconLink, d.tr("显示本机配对码"), d.tr("手机扫码、6 位码或完整票据"), func() {
			d.setDeviceTask("invite")
		})
		d.pairingAltMethodCard(k, "alt-connect", desktopkit.IconKeyboard, d.tr("输入对方配对码"), d.tr("输入 6 位码或粘贴完整票据"), func() {
			d.setDeviceTask("connect")
		})
	})
}

func (d *viewState) pairingAltMethodCard(k desktopkit.Kit, key string, icon desktopkit.IconName, title, desc string, onClick func()) {
	btn := ui.ButtonBase().Key(key).Label(title).Description(desc).
		Style(style.Grow(1), style.MinWidth(0), style.Padding(11, 13), style.Radius(12), style.Gap(11), style.Align(style.Center),
			style.Background(deviceInsetBg(k, false)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)),
			style.Hover(style.Background(k.Color("background-secondary-hover")), style.BorderColor(deviceCardBorderHover(k)))).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	btn.Children(func() {
		ui.Row().Style(style.Width(34), style.Height(34), style.Radius(9), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true),
			style.Background(deviceCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
			k.Icon(icon, 16).Style(style.TextColor(k.Color("foreground-icon-primary"))).AccessHidden(true)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Key("t").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			k.Text(desc, footnote).Key("d")
		})
		k.Icon(desktopkit.IconChevronRight, 14).Style(style.TextColor(k.Color("foreground-icon-tertiary")), style.Shrink(0)).AccessHidden(true)
	})
	btn.OnClick(onClick)
}

func (d *viewState) selectNearbyPeer(peer nearbyPeer) {
	if d.nearbyHasDuplicateLabels() {
		return
	}
	if d.nearby.onConnect != nil {
		d.nearby.onConnect(peer)
		return
	}
	d.nearby.outcome = "connecting"
	d.nearby.outcomePeer = fmt.Sprintf("%s · %s", d.tr("附近的设备"), peer.label)
	d.nearby.outcomeRoute = d.tr("仅局域网直连")
}

func (d *viewState) refreshNearbySession() {
	if d.nearby.onRefresh != nil {
		d.nearby.onRefresh()
		return
	}
	d.ensureNearbySession(true)
}

func (d *viewState) pairingOutcomeView(k desktopkit.Kit) {
	outcome := d.nearby.outcome
	peerName := d.nearby.outcomePeer
	if peerName == "" {
		peerName = d.tr("对方设备")
	}
	route := d.nearby.outcomeRoute
	if route == "" {
		route = d.tr("仅局域网直连")
	}

	var emblemBg, emblemFg style.Color
	var icon desktopkit.IconName
	var title, desc, primaryLabel, secondaryLabel string
	switch outcome {
	case "ok":
		emblemBg, emblemFg = k.Color("notification-success-background"), k.Color("notification-success-foreground")
		icon = desktopkit.IconCheck
		title = fmt.Sprintf(d.tr("已连接 %s"), peerName)
		desc = d.tr("双方已完成身份验证与授权，后续在同一网络下将自动安全重连。")
		primaryLabel = d.tr("完成")
		secondaryLabel = d.tr("继续添加设备")
	case "expired":
		emblemBg, emblemFg = k.Color("status-yellow-background"), k.Color("status-yellow-text")
		icon = desktopkit.IconWarning
		title = d.tr("配对窗口已超时")
		desc = d.tr("原临时标识已自动失效并停止被附近设备发现，刷新后将生成全新标识。")
		primaryLabel = d.tr("刷新并继续")
		secondaryLabel = d.tr("关闭")
	case "connecting":
		emblemBg, emblemFg = k.Color("notification-information-background"), k.Color("notification-information-foreground")
		icon = desktopkit.IconShield
		title = d.tr("正在建立安全连接…")
		desc = d.tr("正在交换加密身份凭证，稍后将提示核对指纹。")
	default: // "deny"
		emblemBg, emblemFg = k.Color("notification-error-background"), k.Color("notification-error-foreground")
		icon = desktopkit.IconDismiss
		title = d.tr("连接已取消")
		desc = fmt.Sprintf(d.tr("未与 %s 建立关联，你的剪贴板与现有设备均不受影响。"), peerName)
		primaryLabel = d.tr("返回附近设备")
		secondaryLabel = d.tr("关闭")
	}

	ui.Column().Key("outcome-root").Style(style.Gap(16)).Children(func() {
		ui.Column().Key("outcome-hero").Style(style.Padding(6, 10, 4, 10), style.Align(style.Center), style.Gap(10)).Children(func() {
			// Double-ring soft halo circular emblem matching prototype.
			ui.Row().Key("halo").Style(style.Width(64), style.Height(64), style.Radius(32), style.Justify(style.Center), style.Align(style.Center),
				style.Background(emblemBg.Alpha(0.45))).Children(func() {
				ui.Row().Key("emblem").Style(style.Width(52), style.Height(52), style.Radius(26), style.Justify(style.Center), style.Align(style.Center),
					style.Background(emblemBg)).Children(func() {
					k.Icon(icon, 24).Style(style.TextColor(emblemFg)).AccessHidden(true)
				})
			})
			ui.Text(title).Key("title").Style(style.FontSize(17), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.TextAlign(style.Center))
			ui.Text(desc).Key("desc").Style(style.FontSize(13), style.TextColor(k.Color("text-secondary")), style.TextAlign(style.Center), style.MaxWidth(330))

			if outcome == "ok" {
				ui.Row().Key("ok-meta").Style(style.Width(style.Fill), style.Margin(4, 0, 0, 0), style.Padding(10, 13), style.Radius(11), style.Align(style.Center),
					style.Background(deviceInsetBg(k, false)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Grow(1), style.MinWidth(0)).Children(func() {
						k.Icon(desktopkit.IconPhone, 15).Style(style.TextColor(k.Color("foreground-icon-primary")), style.Shrink(0)).AccessHidden(true)
						ui.Text(peerName).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					})
					d.statusPill(k, route, desktopkit.StatusPositive)
				})
			}
		})

		if outcome != "connecting" {
			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			ui.Row().Key("foot").Style(style.Justify(style.End), style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Button(secondaryLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle}).Key("outcome-secondary").OnClick(func() {
					if outcome == "ok" {
						d.ensureNearbySession(true)
						d.setDeviceTask("nearby")
					} else {
						d.setDeviceTask("")
					}
				})
				k.Button(primaryLabel, desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("outcome-primary").OnClick(func() {
					if outcome == "ok" {
						d.setDeviceTask("")
					} else {
						d.ensureNearbySession(true)
						d.setDeviceTask("nearby")
					}
				})
			})
		}
	})
}

// lanApprovalModalReview renders the spacious 3-beat approval modal matching the
// adopted 640px Desktop prototype (peer + route -> verify cat/hex -> decision).
func (d *viewState) lanApprovalModalReview(k desktopkit.Kit, p pendingDevice, snapshot api.PendingPeer, both, busy bool, submit func(api.Approval, string)) {
	scope := d.lanSelectedScope(snapshot.LANRequestID, both)
	fpState := newFingerprintPanelState()
	hasCat := false
	if _, err := identity.CatFeaturesFromFingerprint(p.fingerprint); err == nil {
		hasCat = true
	}

	// Beat 1: Peer identity + connection method pill.
	ui.Row().Key("ap-peer").Style(style.Align(style.Center), style.Gap(12)).Children(func() {
		ui.Row().Key("left").Style(style.Align(style.Center), style.Gap(12), style.Grow(1), style.MinWidth(0)).Children(func() {
			d.renderPendingAvatar(k, p, 44)
			ui.Column().Key("meta").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Text(p.name).Key("name").Style(style.FontSize(16.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				k.Text(d.tr("请求与本机建立连接"), footnote).Key("sub")
			})
		})
		ui.Row().Key("route").Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
			tone := desktopkit.StatusPositive
			if scope == lanScopeTailcat {
				tone = desktopkit.StatusInfo
			}
			d.statusPill(k, d.lanScopeSummary(scope), tone)
			if both {
				d.lanScopeMenu(k, snapshot.LANRequestID, scope, busy)
			}
		})
	})

	// Beat 2: Spacious verification card ("两台设备上的小猫一致吗？" + 3-tab switcher).
	if !snapshot.Trusted {
		features, ferr := identity.CatFeaturesFromFingerprint(p.fingerprint)
		deviceSubCard(k).Key("ap-fp-card").Style(style.Padding(16, 18), style.Gap(14)).Children(func() {
			ui.Row().Key("fp-head").Style(style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Text(func() string {
					switch fpState.tab.Get() {
					case 1:
						return d.tr("扫码核验完整指纹")
					case 2:
						return d.tr("核对完整身份指纹")
					default:
						return d.tr("两台设备上的小猫一致吗？")
					}
				}).Key("fp-q").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.Grow(1))
				if hasCat {
					d.fingerprintModeSwitcher(k, fpState)
				}
			})
			if ferr == nil {
				d.fingerprintVisualInner(k, p.fingerprint, features, fpVisualApproval, fpState)
			} else if p.fingerprint != "" {
				k.Text(p.fingerprint, desktopkit.TextProps{Monospace: true})
			}
		})
	}

	ui.Box().Key("ap-sep").Style(style.Height(1), style.Background(k.Color("separator-border")))

	// Beat 3: Clean footer decision bar.
	ui.Row().Key("ap-foot").Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		k.Text(d.tr("确认后，两台设备后续将自动重连"), footnote).Key("reassure").Style(style.Grow(1))
		ui.Row().Key("acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				d.nearby.outcome = "deny"
				d.nearby.outcomePeer = p.name
				d.nearby.outcomeRoute = d.lanScopeSummary(scope)
				submit(snapshot.LANDecision("reject", false, false), d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.lanApproveLabel(scope, both), busy).OnClick(func() {
				allowLAN := scope == lanScopeBoth || scope == lanScopeLAN
				allowTC := both && (scope == lanScopeBoth || scope == lanScopeTailcat)
				d.nearby.outcomePeer = p.name
				d.nearby.outcomeRoute = d.lanScopeSummary(scope)
				submit(snapshot.LANDecision("allow", allowLAN, allowTC), d.tr("已提交授权选择"))
			})
		})
	})
}
