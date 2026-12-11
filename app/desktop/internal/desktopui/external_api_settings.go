package desktopui

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

const (
	externalAPIDefaultPort = "17420"
	externalAPIDocsURLZH   = "https://docs.uniclipboard.app/zh/cli/external-clipboard-api"
	externalAPIDocsURLEN   = "https://docs.uniclipboard.app/en/cli/external-clipboard-api"
)

type externalAPISettingsState struct {
	portDraft        string
	syncedListen     string
	token            string
	tokenLoaded      bool
	tokenLoading     bool
	tokenBusy        bool
	tokenVisible     bool
	tokenJustUpdated bool
	rotateDialogOpen bool
}

var (
	lanIPOnce   sync.Once
	cachedLANIP string
)

func detectLANIPv4() string {
	lanIPOnce.Do(func() {
		ifaces, err := net.Interfaces()
		if err != nil {
			return
		}
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				ip4 := ip.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
					continue
				}
				cachedLANIP = ip4.String()
				return
			}
		}
	})
	return cachedLANIP
}

func splitExternalListen(listen string) (host, port string) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return "127.0.0.1", externalAPIDefaultPort
	}
	if h == "" {
		h = "127.0.0.1"
	}
	if p == "" {
		p = externalAPIDefaultPort
	}
	return h, p
}

func validateExternalPort(raw string) (portNum uint16, errMsg, warnMsg string) {
	trimmed := strings.TrimSpace(raw)
	n, err := strconv.ParseUint(trimmed, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != trimmed {
		return 0, "请输入 1 至 65535 之间的整数端口号。", ""
	}
	if n < 1024 {
		return uint16(n), "", "1024 以下为系统保留端口，部分系统可能需要管理员权限才能监听。"
	}
	return uint16(n), "", ""
}

func maskExternalAPIToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 13 {
		return strings.Repeat("•", len(token))
	}
	prefixLen := 9
	if !strings.HasPrefix(token, "unic_ext_") {
		prefixLen = 5
	}
	return token[:prefixLen] + "••••••••••••••••" + token[len(token)-4:]
}

func (d *viewState) externalAPIDocsURL() string {
	if strings.HasPrefix(strings.ToLower(d.currentLanguage()), "en") {
		return externalAPIDocsURLEN
	}
	return externalAPIDocsURLZH
}

func (d *viewState) openExternalAPIDocs() {
	if err := d.openExternalURL(d.externalAPIDocsURL()); err != nil {
		d.toastError(d.tr("无法打开文档链接"))
	}
}

func (d *viewState) loadExternalAPIToken() {
	l := d.live
	if l == nil || l.client == nil || d.extAPI.tokenLoading {
		return
	}
	d.extAPI.tokenLoading = true
	client := l.client
	if !l.enqueue(func(ctx context.Context) func() {
		res, err := client.ExternalAPIToken(ctx)
		return func() {
			d.extAPI.tokenLoading = false
			d.extAPI.tokenLoaded = true
			if err == nil {
				d.extAPI.token = res.Token
			}
		}
	}) {
		d.extAPI.tokenLoading = false
	}
}

func (d *viewState) ensureExternalAPIToken() {
	l := d.live
	if l == nil || l.client == nil || d.extAPI.tokenBusy {
		return
	}
	d.extAPI.tokenBusy = true
	client := l.client
	if !l.enqueue(func(ctx context.Context) func() {
		res, err := client.EnsureExternalAPIToken(ctx)
		return func() {
			d.extAPI.tokenBusy = false
			if err != nil {
				d.toastError(d.tr("生成访问令牌失败"))
				return
			}
			d.extAPI.token = res.Token
			d.extAPI.tokenLoaded = true
			d.extAPI.tokenVisible = true
			d.extAPI.tokenJustUpdated = true
			d.toastSuccess(d.tr("已生成新的访问令牌"))
		}
	}) {
		d.extAPI.tokenBusy = false
	}
}

func (d *viewState) rotateExternalAPIToken() {
	l := d.live
	if l == nil || l.client == nil || d.extAPI.tokenBusy {
		return
	}
	d.extAPI.tokenBusy = true
	client := l.client
	if !l.enqueue(func(ctx context.Context) func() {
		res, err := client.RotateExternalAPIToken(ctx)
		return func() {
			d.extAPI.tokenBusy = false
			if err != nil {
				d.toastError(d.tr("重新生成访问令牌失败"))
				return
			}
			d.extAPI.token = res.Token
			d.extAPI.tokenLoaded = true
			d.extAPI.tokenVisible = true
			d.extAPI.tokenJustUpdated = true
			d.toastSuccess(d.tr("已重新生成访问令牌，旧令牌已失效"))
		}
	}) {
		d.extAPI.tokenBusy = false
	}
}

func (d *viewState) liveExternalAPISettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	apiCfg := &cfg.ExternalAPI
	host, port := splitExternalListen(apiCfg.Listen)
	if d.extAPI.syncedListen != apiCfg.Listen {
		d.extAPI.syncedListen = apiCfg.Listen
		d.extAPI.portDraft = port
	}
	if apiCfg.Enabled && !d.extAPI.tokenLoaded && !d.extAPI.tokenLoading {
		d.loadExternalAPIToken()
	}

	isLAN := host == "0.0.0.0"
	hasConflict := apiCfg.Enabled && apiCfg.ListenError != ""

	d.externalAPIServiceGroup(k, apiCfg, isLAN, hasConflict, save)
	if apiCfg.Enabled {
		d.externalAPINetworkGroup(k, apiCfg, host, port, isLAN, hasConflict, save)
	}
	d.externalAPIConnectGroup(k, apiCfg, port, isLAN)
	d.externalAPIRotateDialog(k)
}

func (d *viewState) externalAPIServiceGroup(k desktopkit.Kit, apiCfg *config.ExternalAPI, isLAN, hasConflict bool, save func()) {
	l := d.live

	k.SettingsGroup(desktopkit.SettingsGroupProps{}, func() {
		enableDesc := d.externalAPIEnableDesc(apiCfg.Enabled, isLAN)
		var statusExtra func()
		if apiCfg.Enabled {
			statusExtra = func() {
				if hasConflict {
					settingsPill(k, d.tr("监听失败"), desktopkit.StatusCritical, true, false)
					return
				}

				settingsPill(k, d.tr("监听中"), desktopkit.StatusPositive, true, false)
			}
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("启用外部接口"),
			Description: enableDesc,
		}, statusExtra, func() {
			k.Switch(settingsValue(apiCfg.Enabled, func(next bool) {
				if l.busy {
					return
				}
				apiCfg.Enabled = next
				save()
				if apiCfg.Enabled {
					d.extAPI.tokenLoaded = false
				}
			}), desktopkit.SwitchProps{Label: d.tr("启用外部接口"), Disabled: l.showBusy()})
		}).Key("enabled")
		if !apiCfg.Enabled {
			return
		}
		d.externalAPIPermissionRows(k, apiCfg, save)
	}).Key("external-api")
}

func (d *viewState) externalAPIEnableDesc(enabled, isLAN bool) string {
	if !enabled {
		return d.tr("允许其他程序通过 HTTP 访问剪贴板。所有请求均需携带访问令牌。")
	}
	if isLAN {
		return d.tr("允许本机及同局域网设备通过 HTTP 访问剪贴板。所有请求均需携带访问令牌。")
	}
	return d.tr("允许本机程序通过 HTTP 访问剪贴板。所有请求均需携带访问令牌。")
}

func (d *viewState) externalAPIPermissionRows(k desktopkit.Kit, apiCfg *config.ExternalAPI, save func()) {
	l := d.live

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("允许读取剪贴板"),
		Description: d.tr("读取剪贴板内容并通过 SSE 订阅变更通知。"),
	}, nil, func() {
		k.Switch(settingsValue(apiCfg.AllowRead, func(next bool) {
			if l.busy {
				return
			}
			apiCfg.AllowRead = next
			save()
		}), desktopkit.SwitchProps{Label: d.tr("允许读取剪贴板"), Disabled: l.showBusy()})
	}).Key("read")
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("允许写入剪贴板"),
		Description: d.tr("写入系统剪贴板或向历史与同步流水线提交内容。"),
	}, nil, func() {
		k.Switch(settingsValue(apiCfg.AllowWrite, func(next bool) {
			if l.busy {
				return
			}
			apiCfg.AllowWrite = next
			save()
		}), desktopkit.SwitchProps{Label: d.tr("允许写入剪贴板"), Disabled: l.showBusy()})
	}).Key("write")
}

func (d *viewState) externalAPINetworkGroup(k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port string, isLAN, hasConflict bool, save func()) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("网络与监听"),
	}, func() {
		d.externalAPIBindRow(k, apiCfg, port, isLAN, save)
		if isLAN {
			externalAPICallout(k, desktopkit.StatusWarning,
				d.tr("安全提示：接口已绑定到 0.0.0.0，同一局域网内的其他设备均可访问此端口。通信使用明文 HTTP，请妥善保管访问令牌，仅在受信任的局域网或内网隧道中使用。"))
		}
		d.externalAPIPortRow(k, apiCfg, host, port, save)
		if hasConflict {
			externalAPICallout(k, desktopkit.StatusCritical,
				fmt.Sprintf(d.tr("端口监听失败：无法监听 %s。请检查端口是否已被占用，或更换其他端口号后点击「应用」。"), apiCfg.Listen))
		}
	}).Key("external-api-network")
}

func (d *viewState) externalAPIBindRow(k desktopkit.Kit, apiCfg *config.ExternalAPI, port string, isLAN bool, save func()) {
	l := d.live
	bindValue := "127.0.0.1"
	bindDesc := d.tr("仅监听 127.0.0.1 回环地址，只接受本机程序连接。")
	var lanExtra func()
	if isLAN {
		bindValue = "0.0.0.0"
		bindDesc = d.tr("监听所有网络接口（0.0.0.0），允许同一局域网内的其他设备访问。")
		lanExtra = func() {
			settingsPill(k, d.tr("局域网可访问"), desktopkit.StatusWarning, true, false)
		}
	}

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("监听范围"),
		Description: bindDesc,
	}, lanExtra, func() {
		k.SegmentedControl(desktopkit.SegmentedControlProps{
			Label: d.tr("监听范围"),
			Value: settingsValue(bindValue, func(value string) {
				if !l.busy {
					apiCfg.Listen = net.JoinHostPort(value, port)
					d.extAPI.syncedListen = apiCfg.Listen
					save()
				}
			}),
			Items: []desktopkit.SegmentedItem{
				{Value: "127.0.0.1", Label: d.tr("仅本机 (127.0.0.1)")},
				{Value: "0.0.0.0", Label: d.tr("局域网 (0.0.0.0)")},
			},
		}).Key("bind-seg")
	}).Key("bind-scope")
}

func (d *viewState) externalAPIPortRow(k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port string, save func()) {
	l := d.live
	portDesc := d.tr("自定义 HTTP 端口（1–65535，默认 17420）。保存后自动应用新监听地址。")
	applyPort := func() {
		portNum, errorKey, _ := validateExternalPort(d.extAPI.portDraft)
		if errorKey != "" || l.busy {
			return
		}
		nextPort := strconv.FormatUint(uint64(portNum), 10)
		apiCfg.Listen = net.JoinHostPort(host, nextPort)
		d.extAPI.syncedListen = apiCfg.Listen
		d.extAPI.portDraft = nextPort
		save()
	}

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("监听端口"),
		Description: portDesc,
	}, nil, func() {
		d.externalAPIPortControls(k, apiCfg, host, port, applyPort, save)
	}).Key("listen-port")
}

func (d *viewState) externalAPIPortControls(k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port string, applyPort, save func()) {
	l := d.live
	props := settingsDraft(&d.extAPI.portDraft, desktopkit.TextFieldProps{
		Label: d.tr("监听端口"), MaxLength: 5, Disabled: l.showBusy(),
		OnSubmit: applyPort,
	})
	props.OnEscape = func() {
		d.extAPI.portDraft = port
		props.Value.Set(port)
	}
	issue := func() (string, string) {
		_, err, warn := validateExternalPort(props.Value.Get())
		return err, warn
	}
	dirty := func() bool { return strings.TrimSpace(props.Value.Get()) != port }
	ui.Box().Key("port-box").Style(s.Width(96)).Children(func() {
		field := k.TextField(props)
		field.Input.Invalid(func() bool { err, _ := issue(); return err != "" })
		ui.Text(func() string {
			err, warn := issue()
			if err != "" {
				return d.tr(err)
			}
			return d.tr(warn)
		}).Style(s.FontSize(11), s.TextColor(k.Color("text-secondary")))
	})
	ui.Show(dirty, func() {
		k.Button(d.tr("应用"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).
			Key("port-apply").Disabled(func() bool { err, _ := issue(); return l.showBusy() || err != "" }).OnClick(applyPort)
	})
	ui.Show(func() bool { return port != externalAPIDefaultPort || dirty() }, func() {
		k.Button(d.tr("恢复默认"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Disabled: l.showBusy()}).
			Key("port-reset").OnClick(func() {
			if l.busy {
				return
			}
			apiCfg.Listen = net.JoinHostPort(host, externalAPIDefaultPort)
			d.extAPI.syncedListen = apiCfg.Listen
			d.extAPI.portDraft = externalAPIDefaultPort
			save()
		})
	})
}

func (d *viewState) externalAPIConnectGroup(k desktopkit.Kit, apiCfg *config.ExternalAPI, port string, isLAN bool) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("连接与文档"),
		Trailing: func() {
			k.Button(d.tr("查看完整文档 ↗"), desktopkit.ButtonProps{
				Variant: desktopkit.Link,
				Size:    desktopkit.SizeSmall,
			}).Key("docs-top").OnClick(func() {
				defer d.publishView()
				d.openExternalAPIDocs()
			})
		},
		Footer: d.tr("接口仅提供剪贴板读写与变更订阅；设备配对、历史浏览与配置管理仍通过私有控制套接字进行。"),
	}, func() {
		if apiCfg.Enabled {
			endpoint := "http://" + apiCfg.Listen
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("接口地址"),
				Description: d.externalAPIEndpointDesc(port, isLAN),
			}, nil, func() {
				externalAPIEndpointChip(k, endpoint, d.tr("复制地址"), func() {
					d.copyPreviewText(endpoint, fmt.Sprintf(d.tr("已复制 %s"), endpoint))
				})
			}).Key("address")

			d.externalAPITokenRow(k)
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("外部剪贴板接口文档"),
			Description: d.tr("了解 HTTP 读写端点、SSE 事件订阅、权限模型与 Shell / curl 集成示例。"),
		}, nil, func() {
			k.Button(d.tr("打开文档 ↗"), desktopkit.ButtonProps{
				Variant: desktopkit.Standard,
				Size:    desktopkit.SizeSmall,
			}).Key("docs-open").OnClick(func() {
				defer d.publishView()
				d.openExternalAPIDocs()
			})
		}).Key("docs-row")
	}).Key("external-api-connect")
}

func (d *viewState) externalAPIEndpointDesc(port string, isLAN bool) string {
	if !isLAN {
		return d.tr("本机 HTTP 监听地址，所有端点以 /ext/v1 开头。")
	}
	if lanIP := detectLANIPv4(); lanIP != "" {
		return fmt.Sprintf(d.tr("局域网访问示例：http://%s:%s"), lanIP, port)
	}
	return d.tr("已监听所有网络接口，可使用本机局域网 IP 访问 /ext/v1 端点。")
}

func (d *viewState) externalAPIRotateDialog(k desktopkit.Kit) {
	if !d.extAPI.rotateDialogOpen {
		return
	}

	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(value, previous bool) {
		if !value && previous {
			d.extAPI.rotateDialogOpen = false
			d.publishView()
		}
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open:         open,
		Title:        d.tr("重新生成访问令牌？"),
		Description:  d.tr("生成新令牌后，旧令牌将立即失效，所有使用旧令牌的脚本与 SSE 事件流都会断开连接，需要使用新令牌重新认证。"),
		CancelLabel:  d.tr("取消"),
		ConfirmLabel: d.tr("确认重新生成"),
		Destructive:  true,
		OnConfirm:    d.rotateExternalAPIToken,
	}, nil)
}

func (d *viewState) externalAPITokenRow(k desktopkit.Kit) {
	hasToken := d.extAPI.token != ""
	ui.Column().Style(s.Padding(14, 16), s.Gap(10), s.MinWidth(0)).Children(func() {
		d.externalAPITokenHeader(k, hasToken)
		if hasToken {
			d.externalAPITokenSecretBar(k)
		}
	})
}

func (d *viewState) externalAPITokenHeader(k desktopkit.Kit, hasToken bool) {
	ui.Row().Style(s.Wrap(true), s.Align(s.Start), s.Justify(s.SpaceBetween), s.GapX(16), s.GapY(8), s.MinWidth(0)).Children(func() {
		ui.Column().Key("text").Style(s.Basis(224), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Key("label").Style(s.Wrap(true), s.Gap(7), s.Align(s.Center)).Children(func() {
				k.Text(d.tr("访问令牌"), desktopkit.TextProps{Emphasized: true}).Key("l")
				if hasToken && d.extAPI.tokenJustUpdated {
					settingsPill(k, d.tr("已更新"), desktopkit.StatusPositive, true, false)
				}
			})
			desc := d.tr("用于 HTTP Bearer 认证，也可在终端运行 unic api token show 查看。")
			if !hasToken {
				desc = d.tr("尚未生成访问令牌，生成后可用于 HTTP Bearer 身份认证。")
			}
			k.Text(desc, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("d")
		})
		ui.Row().Key("actions").Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			d.externalAPITokenHeaderAction(k, hasToken)
		})
	})
}

func (d *viewState) externalAPITokenHeaderAction(k desktopkit.Kit, hasToken bool) {
	if hasToken {
		k.Button(d.tr("重新生成"), desktopkit.ButtonProps{
			Variant:  desktopkit.Subtle,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconRetry,
			Disabled: d.extAPI.tokenBusy,
			Busy:     d.extAPI.tokenBusy,
		}).Key("rotate").OnClick(func() {
			if d.extAPI.tokenBusy {
				return
			}
			defer d.publishView()
			d.extAPI.rotateDialogOpen = true
		})
		return
	}
	k.Button(d.tr("生成令牌"), desktopkit.ButtonProps{
		Variant:  desktopkit.Primary,
		Size:     desktopkit.SizeSmall,
		Disabled: d.extAPI.tokenBusy,
		Busy:     d.extAPI.tokenBusy,
	}).Key("generate").OnClick(func() {
		if d.extAPI.tokenBusy {
			return
		}
		defer d.publishView()
		d.ensureExternalAPIToken()
	})
}

func (d *viewState) externalAPITokenSecretBar(k desktopkit.Kit) {
	bg := s.RGB(246, 246, 249)
	border := k.Color("separator-border")
	divColor := k.Color("separator-border")
	if k.Dark {
		bg = s.RGB(23, 23, 26)
	}
	displayToken := maskExternalAPIToken(d.extAPI.token)
	visLabel := d.tr("显示")
	if d.extAPI.tokenVisible {
		displayToken = d.extAPI.token
		visLabel = d.tr("隐藏")
	}

	ui.Row().Style(s.Height(36), s.Padding(0, 4, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(8), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.MinWidth(0)).Children(func() {
		ui.Box().Key("val-wrap").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			k.Text(displayToken, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true, Truncate: true}).Key("val")
		})
		k.Button(visLabel, desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
		}).Key("toggle-vis").OnClick(func() {
			defer d.publishView()
			d.extAPI.tokenVisible = !d.extAPI.tokenVisible
		})

		ui.Box().Key("div").Style(s.Width(1), s.Height(16), s.Background(divColor), s.NoShrink(true))
		k.Button(d.tr("复制"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
			Icon:    desktopkit.IconCopy,
		}).Key("copy-token").OnClick(func() {
			defer d.publishView()
			d.copyPreviewText(d.extAPI.token, d.tr("已复制访问令牌"))
		})
	})
}

func externalAPIEndpointChip(k desktopkit.Kit, endpoint, copyLabel string, onCopy func()) {
	bg := s.RGB(246, 246, 249)
	border := k.Color("separator-border")
	divColor := k.Color("separator-border")
	if k.Dark {
		bg = s.RGB(23, 23, 26)
	}

	ui.Row().Style(s.Height(32), s.Padding(0, 3, 0, 11), s.Gap(4), s.Align(s.Center), s.Radius(8), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)).Children(func() {
		k.Text(endpoint, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true}).Key("url")

		ui.Box().Key("div").Style(s.Width(1), s.Height(16), s.Background(divColor), s.NoShrink(true))
		k.Button("", desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
			Icon:    desktopkit.IconCopy,
			Label:   copyLabel,
		}).Key("copy").OnClick(func() {
			if onCopy == nil {
				return
			}
			onCopy()
		})
	})
}

func externalAPICallout(k desktopkit.Kit, tone desktopkit.StatusTone, message string) {
	bg := s.RGBA(245, 158, 11, .10)
	fg := s.RGB(146, 64, 14)
	iconColor := s.RGB(180, 83, 9)
	if k.Dark {
		bg = s.RGBA(245, 158, 11, .12)
		fg = s.RGB(226, 194, 120)
		iconColor = s.RGB(251, 191, 36)
	}
	if tone == desktopkit.StatusCritical {
		bg = s.RGBA(220, 38, 38, .09)
		fg = s.RGB(185, 28, 28)
		iconColor = s.RGB(220, 38, 38)
		if k.Dark {
			bg = s.RGBA(239, 68, 68, .13)
			fg = s.RGB(248, 113, 113)
			iconColor = s.RGB(248, 113, 113)
		}
	}
	ui.Row().Style(s.Padding(11, 16), s.Gap(10), s.Align(s.Start), s.Background(bg), s.MinWidth(0)).Children(func() {
		ui.Box().Key("icon-wrap").Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
			k.Icon(desktopkit.IconWarning, 15).Key("ic").Style(s.TextColor(iconColor))
		})
		ui.Box().Key("msg-wrap").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			k.Text(message, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("msg").Style(s.TextColor(fg))
		})
	})
}
