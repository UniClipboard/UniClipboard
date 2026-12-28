package devices

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

const (
	pairingModalWideWidth    float32 = 640
	pairingModalCompactWidth float32 = 432
)

func isTempLabelInput(raw string) bool {
	return devices.Classify(raw) == devices.TemporaryLabel
}

func (d *Page) pairingModalIsCompactOutcome() bool {
	switch d.actions.Discovery.State.Outcome {
	case "connecting", "ok", "deny", "expired":
		return true
	}
	return false
}

func (d *Page) pairingModalWidth() float32 {
	if d.pairingModalIsCompactOutcome() {
		return pairingModalCompactWidth
	}
	return pairingModalWideWidth
}

func (d *Page) pairingSheetTitle() string {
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

func (d *Page) deviceTaskSheetHeader(k desktopkit.Kit, open *ui.Signal[bool]) {
	ui.DynamicOn(d.revision.Signal().Get, func(_ uint64) {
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

func (d *Page) pairingNearbyView(k desktopkit.Kit) {
	denied := d.actions.Discovery.State.Status == "denied" || d.actions.Discovery.State.Status == "failed"
	dup := d.actions.Discovery.Duplicates()
	hasPeers := !denied && len(d.actions.Discovery.State.Peers) > 0
	c := ui.Current()
	now := c.Now()
	if d.nearbyOpened.IsZero() {
		d.nearbyOpened = now
	}
	phase := desktopkit.ResolveLazyLoadPhase(d.actions.Discovery.State.Label != "" || hasPeers, !denied, d.nearbyOpened, now, desktopkit.LazyLoadDelay)
	if phase == desktopkit.LazyLoadPending {
		ui.OnCleanup(c.After(desktopkit.LazyLoadDelay-now.Sub(d.nearbyOpened), d.host.Publish))
	}

	ui.Column().Key("nearby-root").Style(style.Gap(16)).Children(func() {
		ui.Column().Key("nearby-top").Style(style.Gap(8)).Children(func() {
			d.pairingNearbyHeading(k, denied, hasPeers)
			ui.Row().Key("nearby-grid").Style(style.MinHeight(184), style.Gap(12), style.Align(style.Stretch)).Children(func() {
				d.pairingNearbyListCard(k, denied, dup, hasPeers, phase)
				d.pairingLocalLabelCard(k, denied, phase)
			})
		})

		if dup {
			d.pairingDuplicateBanner(k)
		}
		d.pairingAltDivider(k)
		d.pairingAltMethodsGrid(k)
	})
}

func (d *Page) pairingNearbyHeading(k desktopkit.Kit, denied, hasPeers bool) {
	ui.Row().Key("nearby-head").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(d.tr("附近的设备")).Key("t").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
		if !denied {
			ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(k.Color("status-lime-text")), style.NoShrink(true))
			statusTxt := d.tr("搜索中")
			if hasPeers {
				statusTxt = d.tr("同一局域网")
			}
			k.Text(statusTxt, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("st")
		}
		ui.Spacer()
		k.Text(d.tr("在另一台设备上也打开「添加设备」"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("hint")
	})
}

func (d *Page) pairingNearbyListCard(k desktopkit.Kit, denied, dup, hasPeers bool, phase desktopkit.LazyLoadPhase) {
	card := ui.Column().Key("nearby-list").Style(
		style.Grow(1), style.MinWidth(0), style.Radius(13),
		style.Background(desktopkit.InsetSurface(k, false)),
		style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)),
		style.Justify(style.Center),
	)
	card.Children(func() {
		if denied {
			d.pairingNearbyDeniedBody(k)
			return
		}
		if phase != desktopkit.LazyLoadReady {
			k.LazyLoad(desktopkit.LazyLoadProps{
				Label:     d.tr("正在生成…"),
				ReadPhase: func() desktopkit.LazyLoadPhase { return phase },
			}, func() {
				k.SkeletonList(desktopkit.SkeletonListProps{Count: 2}).Style(style.Padding(12))
			}, nil)
			return
		}
		if !hasPeers {
			if d.nearbySearch.IsZero() {
				d.nearbySearch = ui.Current().Now()
			}
			ui.Column().Key("scanning").Style(style.Padding(12, 18), style.Align(style.Center), style.Gap(6)).Children(func() {
				nearbySearchCat(d.nearbySearch, k.Dark)
				ui.Text(d.tr("正在查找附近的设备…")).Key("title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
				k.Text(d.tr("请在另一台设备上也打开「添加设备」，并保持同一局域网。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("desc").Style(style.TextAlign(style.Center))
			})
			return
		}
		for idx, peer := range d.actions.Discovery.State.Peers {
			if idx > 0 {
				ui.Box().Key(fmt.Sprintf("sep-%d", idx)).Style(style.Height(1), style.Background(k.Color("separator-border")))
			}
			d.pairingNearbyPeerRow(k, idx, peer, dup)
		}
	})
}

func (d *Page) pairingNearbyDeniedBody(k desktopkit.Kit) {
	ui.Column().Key("denied").Style(style.Padding(22, 18), style.Align(style.Center), style.Gap(8)).Children(func() {
		d.pairingNearbyIconTile(k, desktopkit.IconLock, true)
		ui.Text(d.tr("附近配对不可用")).Key("title").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
		k.Text(d.tr("请在另一台设备上也打开「添加设备」，并保持同一局域网。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Style(style.TextAlign(style.Center))
		k.Button(d.tr("重试"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("retry-nearby").OnClick(func() {
			defer d.host.Publish()
			d.startNearby()
		})
	})
}

func (d *Page) pairingNearbyPeerRow(k desktopkit.Kit, idx int, peer engineapi.NearbyPeer, dup bool) {
	p := peer
	ui.Row().Key(fmt.Sprintf("peer-%d-%s", idx, p.Handle)).Style(style.Padding(12, 14), style.Gap(11), style.Align(style.Center)).Children(func() {
		d.pairingNearbyIconTile(k, desktopkit.IconDevices, dup)
		ui.Column().Key("meta").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(fmt.Sprintf("%s · %s", d.tr("附近的设备"), p.Label)).Key("name").
				Style(style.FontSize(13.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			sub := d.tr("同一局域网")
			if dup {
				sub = d.tr("标识重复 · 请刷新后重试")
			}
			k.Text(sub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("sub")
		})
		k.Button(d.tr("连接"), desktopkit.ButtonProps{
			Variant:  desktopkit.Primary,
			Size:     desktopkit.SizeSmall,
			Disabled: dup,
		}).Key("connect-" + p.Handle).OnClick(func() {
			defer d.host.Publish()
			d.selectNearbyPeer(p)
		})
	})
}

func (d *Page) pairingNearbyIconTile(k desktopkit.Kit, icon desktopkit.IconName, warn bool) {
	bg := k.CardSurface()
	border := desktopkit.CardBorder(k)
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

func (d *Page) pairingLocalLabelCard(k desktopkit.Kit, denied bool, phase desktopkit.LazyLoadPhase) {
	ui.Column().Key("self-label").Style(
		style.Width(196), style.NoShrink(true), style.Radius(13), style.Padding(14, 14, 12, 14),
		style.Background(desktopkit.InsetSurface(k, false)),
		style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)),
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
						defer d.host.Publish()
						d.startNearby()
					})
			}
		})

		if denied {
			k.Text(d.tr("请检查局域网连接和本地网络权限。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("denied-hint")
			return
		}

		if phase != desktopkit.LazyLoadReady {
			if phase == desktopkit.LazyLoadSkeleton {
				ui.Column().Style(style.Gap(9)).Children(func() {
					k.SkeletonLine(style.Px(112), 26, 0)
					k.SkeletonLine(style.Percent(94), 11, 0.07)
					k.SkeletonLine(style.Percent(58), 11, 0.14)
				})
				ui.Row().Style(style.Justify(style.SpaceBetween)).Children(func() {
					k.SkeletonLine(style.Px(76), 11, 0.21)
					k.SkeletonLine(style.Px(36), 11, 0.21)
				})
			}
			return
		}
		ui.Column().Key("digits-wrap").Style(style.Gap(6)).Children(func() {
			spaced := strings.Join(strings.Split(d.actions.Discovery.State.Label, ""), " ")
			ui.Text(spaced).Key("digits").Style(
				style.Font("monospace"), style.FontSize(26), style.FontWeight(700),
				style.FontFeatures("tnum"), style.TextColor(k.Color("text-primary")), style.SingleLine(true),
			)
			k.Text(fmt.Sprintf(d.tr("在另一台设备上点选 %s 也可连接到本机"), d.actions.Discovery.State.Label), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("self-hint")
		})

		ui.Column().Key("ttl-wrap").Style(style.Gap(6)).Children(func() {
			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			remaining := deviceCountdown(d.actions.Discovery.State.Expires)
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

func (d *Page) pairingDuplicateBanner(k desktopkit.Kit) {
	ui.Row().Key("dup-banner").Style(
		style.Padding(10, 12), style.Radius(10), style.Gap(10), style.Align(style.Center),
		style.Background(k.Color("status-yellow-background")),
	).Children(func() {
		k.Icon(desktopkit.IconWarning, 15).Style(style.TextColor(k.Color("status-yellow-text")), style.Shrink(0)).AccessHidden(true)
		ui.Text(d.tr("附近出现重复临时标识，为防误连已暂停直接连接。")).Key("msg").
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FontWeight(500), style.TextColor(k.Color("status-yellow-text")))
		k.Button(d.tr("刷新标识"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconRetry}).Key("dup-refresh").OnClick(func() {
			defer d.host.Publish()
			d.startNearby()
		})
	})
}

func (d *Page) pairingAltDivider(k desktopkit.Kit) {
	ui.Row().Key("alt-div").Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Box().Key("l").Style(style.Grow(1), style.Height(1), style.Background(k.Color("separator-border")))
		k.Text(d.tr("未找到附近设备？使用其他连接方式"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
		ui.Box().Key("r").Style(style.Grow(1), style.Height(1), style.Background(k.Color("separator-border")))
	})
}

func (d *Page) pairingAltMethodsGrid(k desktopkit.Kit) {
	ui.Row().Key("alt-grid").Style(style.Gap(10), style.Align(style.Stretch)).Children(func() {
		d.pairingAltMethodCard(k, "alt-invite", desktopkit.IconLink, d.tr("显示本机配对码"), d.tr("手机扫码、6 位码或完整票据"), func() {
			d.setDeviceTask("invite")
		})
		d.pairingAltMethodCard(k, "alt-connect", desktopkit.IconKeyboard, d.tr("输入对方配对码"), d.tr("输入 6 位码或粘贴完整票据"), func() {
			d.setDeviceTask("connect")
		})
	})
}

func (d *Page) pairingAltMethodCard(k desktopkit.Kit, key string, icon desktopkit.IconName, title, desc string, onClick func()) {
	btn := ui.ButtonBase().Key(key).Label(title).Description(desc).
		Style(style.Grow(1), style.MinWidth(0), style.Padding(11, 13), style.Radius(12), style.Gap(11), style.Align(style.Center),
			style.Background(desktopkit.InsetSurface(k, false)), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)),
			style.Hover(style.Background(k.Color("background-secondary-hover")), style.BorderColor(k.Color("border-button-hover")))).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	btn.Children(func() {
		ui.Row().Style(style.Width(34), style.Height(34), style.Radius(9), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true),
			style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
			k.Icon(icon, 16).Style(style.TextColor(k.Color("foreground-icon-primary"))).AccessHidden(true)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Key("t").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			k.Text(desc, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("d")
		})
		k.Icon(desktopkit.IconChevronRight, 14).Style(style.TextColor(k.Color("foreground-icon-tertiary")), style.Shrink(0)).AccessHidden(true)
	})
	btn.OnClick(onClick)
}

func (d *Page) selectNearbyPeer(peer engineapi.NearbyPeer) {
	if !d.host.Busy() {
		d.actions.Discovery.Select(peer)
	}
}

func (d *Page) nearbyName() string {
	peer := d.actions.Discovery.State
	if peer.PeerName != "" {
		return peer.PeerName
	}
	if peer.SelectedLabel != "" {
		return fmt.Sprintf("%s · %s", d.tr("附近的设备"), peer.SelectedLabel)
	}
	return d.tr("对方设备")
}

func (d *Page) pairingOutcomeView(k desktopkit.Kit) {
	outcome := d.actions.Discovery.State.Outcome
	peerName := d.nearbyName()
	var emblemBg, emblemFg style.Color
	var icon desktopkit.IconName
	var title, desc, primaryLabel, secondaryLabel string
	switch outcome {
	case "ok":
		emblemBg, emblemFg = k.Color("notification-success-background"), k.Color("notification-success-foreground")
		icon = desktopkit.IconCheck
		title = fmt.Sprintf(d.tr("已连接 %s"), peerName)
		desc = d.tr("双方已确认身份。现在可以通过局域网互相发送内容。")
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
					style.Background(desktopkit.InsetSurface(k, false)), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Grow(1), style.MinWidth(0)).Children(func() {
						k.Icon(desktopkit.IconPhone, 15).Style(style.TextColor(k.Color("foreground-icon-primary")), style.Shrink(0)).AccessHidden(true)
						ui.Text(peerName).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					})
					d.statusPill(k, d.tr("已连接"), desktopkit.StatusPositive)
				})
			}
		})

		if outcome != "connecting" {
			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			ui.Row().Key("foot").Style(style.Justify(style.End), style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Button(secondaryLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle}).Key("outcome-secondary").OnClick(func() {
					if outcome == "ok" {
						d.setDeviceTask("nearby")
					} else {
						d.setDeviceTask("")
					}
				})
				k.Button(primaryLabel, desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("outcome-primary").OnClick(func() {
					if outcome == "ok" {
						d.setDeviceTask("")
					} else {
						d.setDeviceTask("nearby")
					}
				})
			})
		}
	})
}

// pairingModalReview renders the spacious 3-beat approval modal matching the
// adopted 640px Desktop prototype (peer + route -> verify cat/hex -> decision).
func (d *Page) pairingModalReview(k desktopkit.Kit, p pendingDevice, snapshot desktopmodel.DeviceReview, both, busy bool, submit func(desktopmodel.PairingChoice, string)) {
	scope := d.lanSelectedScope(strconv.FormatUint(snapshot.Version, 10), both)
	fpState := p.reviewState()
	hasCat := false
	if _, err := fingerprint.CatFeaturesFromFingerprint(p.Fingerprint); err == nil {
		hasCat = true
	}

	// Beat 1: Peer identity + connection method pill.
	ui.Row().Key("ap-peer").Style(style.Align(style.Center), style.Gap(12)).Children(func() {
		ui.Row().Key("left").Style(style.Align(style.Center), style.Gap(12), style.Grow(1), style.MinWidth(0)).Children(func() {
			d.renderPendingAvatar(k, p, 44)
			ui.Column().Key("meta").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Text(p.Name).Key("name").Style(style.FontSize(16.5), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
				hint := d.tr("请求与本机建立连接")
				if scope == lanScopeBoth {
					hint = d.tr("同网络高速直连，换网络也能继续同步")
				}
				k.Text(hint, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("sub")
			})
		})
		ui.Row().Key("route").Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
			tone := desktopkit.StatusPositive
			d.statusPill(k, d.lanScopeSummary(scope), tone)
			if both {
				d.lanScopeMenu(k, strconv.FormatUint(snapshot.Version, 10), scope, busy)
			}
		})
	})

	// Beat 2: Spacious verification card ("两台设备上的小猫一致吗？" + 3-tab switcher).
	if !snapshot.Trusted {
		features, ferr := fingerprint.CatFeaturesFromFingerprint(p.Fingerprint)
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
				d.fingerprintVisualInner(k, p.Fingerprint, features, fpVisualApproval, fpState)
			} else if p.Fingerprint != "" {
				k.Text(p.Fingerprint, desktopkit.TextProps{Monospace: true})
			}
		})
	}

	ui.Box().Key("ap-sep").Style(style.Height(1), style.Background(k.Color("separator-border")))

	// Beat 3: Clean footer decision bar.
	ui.Row().Key("ap-foot").Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		k.Text(d.tr("请先核对两台设备上的指纹"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("reassure").Style(style.Grow(1))
		ui.Row().Key("acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				submit(desktopmodel.RejectPairing, d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.lanApproveLabel(scope, both), busy).OnClick(func() {
				allowTC := both && scope == lanScopeBoth
				submit(devices.Scope(allowTC), d.tr("已提交授权选择"))
			})
		})
	})
}

func (d *Page) startNearby() {
	d.nearbyOpened, d.nearbySearch = time.Time{}, time.Time{}
	d.host.StartNearby()
}
