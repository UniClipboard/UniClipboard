package desktopui

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"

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

func (d *viewState) liveExternalAPISettings(c *ui.Context, k desktopkit.Kit, cfg *config.Config, changed *bool) {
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

	d.externalAPIServiceGroup(c, k, apiCfg, isLAN, hasConflict, changed)
	if apiCfg.Enabled {
		d.externalAPINetworkGroup(c, k, apiCfg, host, port, isLAN, hasConflict, changed)
	}
	d.externalAPIConnectGroup(c, k, apiCfg, port, isLAN)
	d.externalAPIRotateDialog(c, k)
}

func (d *viewState) externalAPIServiceGroup(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, isLAN, hasConflict bool, changed *bool) {
	l := d.live
	k.SettingsGroup(c.Key("external-api"), desktopkit.SettingsGroupProps{}, func() {
		enableDesc := d.externalAPIEnableDesc(apiCfg.Enabled, isLAN)
		var statusExtra func()
		if apiCfg.Enabled {
			statusExtra = func() {
				if hasConflict {
					settingsPill(c.Key("status-pill"), k, d.tr("监听失败"), desktopkit.StatusCritical, true, false)
					return
				}
				settingsPill(c.Key("status-pill"), k, d.tr("监听中"), desktopkit.StatusPositive, true, false)
			}
		}
		k.SettingsRow(c.Key("enabled"), desktopkit.SettingsRowProps{
			Label:       d.tr("启用外部接口"),
			Description: enableDesc,
		}, statusExtra, func() {
			if k.Switch(c, &apiCfg.Enabled, desktopkit.SwitchProps{Label: d.tr("启用外部接口"), Disabled: l.showBusy()}).Changed() && !l.busy {
				*changed = true
				if apiCfg.Enabled {
					d.extAPI.tokenLoaded = false
				}
			}
		})
		if !apiCfg.Enabled {
			return
		}
		d.externalAPIPermissionRows(c, k, apiCfg, changed)
	})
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

func (d *viewState) externalAPIPermissionRows(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, changed *bool) {
	l := d.live
	k.SettingsRow(c.Key("read"), desktopkit.SettingsRowProps{
		Label:       d.tr("允许读取剪贴板"),
		Description: d.tr("读取剪贴板内容并通过 SSE 订阅变更通知。"),
	}, nil, func() {
		if k.Switch(c, &apiCfg.AllowRead, desktopkit.SwitchProps{Label: d.tr("允许读取剪贴板"), Disabled: l.showBusy()}).Changed() && !l.busy {
			*changed = true
		}
	})
	k.SettingsRow(c.Key("write"), desktopkit.SettingsRowProps{
		Label:       d.tr("允许写入剪贴板"),
		Description: d.tr("写入系统剪贴板或向历史与同步流水线提交内容。"),
	}, nil, func() {
		if k.Switch(c, &apiCfg.AllowWrite, desktopkit.SwitchProps{Label: d.tr("允许写入剪贴板"), Disabled: l.showBusy()}).Changed() && !l.busy {
			*changed = true
		}
	})
}

func (d *viewState) externalAPINetworkGroup(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port string, isLAN, hasConflict bool, changed *bool) {
	k.SettingsGroup(c.Key("external-api-network"), desktopkit.SettingsGroupProps{
		Title: d.tr("网络与监听"),
	}, func() {
		d.externalAPIBindRow(c, k, apiCfg, port, isLAN, changed)
		if isLAN {
			externalAPICallout(c.Key("lan-warning"), k, desktopkit.StatusWarning,
				d.tr("安全提示：接口已绑定到 0.0.0.0，同一局域网内的其他设备均可访问此端口。通信使用明文 HTTP，请妥善保管访问令牌，仅在受信任的局域网或内网隧道中使用。"))
		}
		d.externalAPIPortRow(c, k, apiCfg, host, port, changed)
		if hasConflict {
			externalAPICallout(c.Key("port-conflict"), k, desktopkit.StatusCritical,
				fmt.Sprintf(d.tr("端口监听失败：无法监听 %s。请检查端口是否已被占用，或更换其他端口号后点击「应用」。"), apiCfg.Listen))
		}
	})
}

func (d *viewState) externalAPIBindRow(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, port string, isLAN bool, changed *bool) {
	l := d.live
	bindValue := "127.0.0.1"
	bindDesc := d.tr("仅监听 127.0.0.1 回环地址，只接受本机程序连接。")
	var lanExtra func()
	if isLAN {
		bindValue = "0.0.0.0"
		bindDesc = d.tr("监听所有网络接口（0.0.0.0），允许同一局域网内的其他设备访问。")
		lanExtra = func() {
			settingsPill(c.Key("lan-pill"), k, d.tr("局域网可访问"), desktopkit.StatusWarning, true, false)
		}
	}
	k.SettingsRow(c.Key("bind-scope"), desktopkit.SettingsRowProps{
		Label:       d.tr("监听范围"),
		Description: bindDesc,
	}, lanExtra, func() {
		res := k.SegmentedControl(c.Key("bind-seg"), desktopkit.SegmentedControlProps{
			Label: d.tr("监听范围"),
			Value: &bindValue,
			Items: []desktopkit.SegmentedItem{
				{Value: "127.0.0.1", Label: d.tr("仅本机 (127.0.0.1)")},
				{Value: "0.0.0.0", Label: d.tr("局域网 (0.0.0.0)")},
			},
		})
		if res.Changed && !l.busy {
			apiCfg.Listen = net.JoinHostPort(bindValue, port)
			d.extAPI.syncedListen = apiCfg.Listen
			*changed = true
		}
	})
}

func (d *viewState) externalAPIPortRow(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port string, changed *bool) {
	l := d.live
	portNum, portErrKey, portWarnKey := validateExternalPort(d.extAPI.portDraft)
	portDirty := strings.TrimSpace(d.extAPI.portDraft) != port
	portDesc := d.tr("自定义 HTTP 端口（1–65535，默认 17420）。保存后自动应用新监听地址。")
	if portErrKey != "" {
		portDesc = d.tr(portErrKey)
	} else if portWarnKey != "" {
		portDesc = d.tr(portWarnKey)
	}

	applyPort := func() {
		if portErrKey != "" || l.busy {
			return
		}
		nextPort := strconv.FormatUint(uint64(portNum), 10)
		apiCfg.Listen = net.JoinHostPort(host, nextPort)
		d.extAPI.syncedListen = apiCfg.Listen
		d.extAPI.portDraft = nextPort
		*changed = true
	}

	k.SettingsRow(c.Key("listen-port"), desktopkit.SettingsRowProps{
		Label:       d.tr("监听端口"),
		Description: portDesc,
	}, nil, func() {
		d.externalAPIPortControls(c, k, apiCfg, host, port, portErrKey, portDirty, applyPort, changed)
	})
}

func (d *viewState) externalAPIPortControls(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, host, port, portErrKey string, portDirty bool, applyPort func(), changed *bool) {
	l := d.live
	errText := ""
	if portErrKey != "" {
		errText = d.tr(portErrKey)
	}
	ui.Box(c.Key("port-box")).Width(96).Children(func() {
		field := k.TextField(c.Key("port-input"), desktopkit.TextFieldProps{
			Label:     d.tr("监听端口"),
			Value:     &d.extAPI.portDraft,
			MaxLength: 5,
			Disabled:  l.showBusy(),
			Error:     errText,
		})
		if field.Submitted && portDirty && portErrKey == "" {
			applyPort()
		}
		if field.Escaped {
			d.extAPI.portDraft = port
		}
	})
	if portDirty {
		if k.Button(c.Key("port-apply"), d.tr("应用"), desktopkit.ButtonProps{
			Variant:  desktopkit.Primary,
			Size:     desktopkit.SizeSmall,
			Disabled: l.showBusy() || portErrKey != "",
		}).Clicked() && !l.busy && portErrKey == "" {
			applyPort()
		}
	}
	if port != externalAPIDefaultPort || portDirty {
		if k.Button(c.Key("port-reset"), d.tr("恢复默认"), desktopkit.ButtonProps{
			Variant:  desktopkit.Subtle,
			Size:     desktopkit.SizeSmall,
			Disabled: l.showBusy(),
		}).Clicked() && !l.busy {
			apiCfg.Listen = net.JoinHostPort(host, externalAPIDefaultPort)
			d.extAPI.syncedListen = apiCfg.Listen
			d.extAPI.portDraft = externalAPIDefaultPort
			*changed = true
		}
	}
}

func (d *viewState) externalAPIConnectGroup(c *ui.Context, k desktopkit.Kit, apiCfg *config.ExternalAPI, port string, isLAN bool) {
	k.SettingsGroup(c.Key("external-api-connect"), desktopkit.SettingsGroupProps{
		Title: d.tr("连接与文档"),
		Trailing: func() {
			if k.Button(c.Key("docs-top"), d.tr("查看完整文档 ↗"), desktopkit.ButtonProps{
				Variant: desktopkit.Link,
				Size:    desktopkit.SizeSmall,
			}).Clicked() {
				d.openExternalAPIDocs()
			}
		},
		Footer: d.tr("接口仅提供剪贴板读写与变更订阅；设备配对、历史浏览与配置管理仍通过私有控制套接字进行。"),
	}, func() {
		if apiCfg.Enabled {
			endpoint := "http://" + apiCfg.Listen
			k.SettingsRow(c.Key("address"), desktopkit.SettingsRowProps{
				Label:       d.tr("接口地址"),
				Description: d.externalAPIEndpointDesc(port, isLAN),
			}, nil, func() {
				externalAPIEndpointChip(c.Key("endpoint-chip"), k, endpoint, d.tr("复制地址"), func() {
					d.copyPreviewText(endpoint, fmt.Sprintf(d.tr("已复制 %s"), endpoint))
				})
			})
			d.externalAPITokenRow(c.Key("token"), k)
		}
		k.SettingsRow(c.Key("docs-row"), desktopkit.SettingsRowProps{
			Label:       d.tr("外部剪贴板接口文档"),
			Description: d.tr("了解 HTTP 读写端点、SSE 事件订阅、权限模型与 Shell / curl 集成示例。"),
		}, nil, func() {
			if k.Button(c.Key("docs-open"), d.tr("打开文档 ↗"), desktopkit.ButtonProps{
				Variant: desktopkit.Standard,
				Size:    desktopkit.SizeSmall,
			}).Clicked() {
				d.openExternalAPIDocs()
			}
		})
	})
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

func (d *viewState) externalAPIRotateDialog(c *ui.Context, k desktopkit.Kit) {
	if !d.extAPI.rotateDialogOpen {
		return
	}
	res := k.AlertDialog(c.Key("rotate-token-dialog"), desktopkit.AlertDialogProps{
		Open:         &d.extAPI.rotateDialogOpen,
		Title:        d.tr("重新生成访问令牌？"),
		Description:  d.tr("生成新令牌后，旧令牌将立即失效，所有使用旧令牌的脚本与 SSE 事件流都会断开连接，需要使用新令牌重新认证。"),
		CancelLabel:  d.tr("取消"),
		ConfirmLabel: d.tr("确认重新生成"),
		Destructive:  true,
	}, nil)
	if res.Confirmed {
		d.rotateExternalAPIToken()
	}
}

func (d *viewState) externalAPITokenRow(c *ui.Context, k desktopkit.Kit) {
	hasToken := d.extAPI.token != ""
	ui.Column(c).Padding(14, 16).Gap(10).MinWidth(0).Children(func() {
		d.externalAPITokenHeader(c.Key("head"), k, hasToken)
		if hasToken {
			d.externalAPITokenSecretBar(c.Key("secret-bar"), k)
		}
	})
}

func (d *viewState) externalAPITokenHeader(c *ui.Context, k desktopkit.Kit, hasToken bool) {
	ui.Row(c).Wrap().AlignItems(ui.Start).Justify(ui.SpaceBetween).GapX(16).GapY(8).MinWidth(0).Children(func() {
		ui.Column(c.Key("text")).Basis(224).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c.Key("label")).Wrap().Gap(7).AlignItems(ui.Center).Children(func() {
				k.Text(c.Key("l"), d.tr("访问令牌"), desktopkit.TextProps{Emphasized: true})
				if hasToken && d.extAPI.tokenJustUpdated {
					settingsPill(c.Key("updated"), k, d.tr("已更新"), desktopkit.StatusPositive, true, false)
				}
			})
			desc := d.tr("用于 HTTP Bearer 认证，也可在终端运行 unic api token show 查看。")
			if !hasToken {
				desc = d.tr("尚未生成访问令牌，生成后可用于 HTTP Bearer 身份认证。")
			}
			k.Text(c.Key("d"), desc, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		})
		ui.Row(c.Key("actions")).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			d.externalAPITokenHeaderAction(c, k, hasToken)
		})
	})
}

func (d *viewState) externalAPITokenHeaderAction(c *ui.Context, k desktopkit.Kit, hasToken bool) {
	if hasToken {
		if k.Button(c.Key("rotate"), d.tr("重新生成"), desktopkit.ButtonProps{
			Variant:  desktopkit.Subtle,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconRetry,
			Disabled: d.extAPI.tokenBusy,
			Busy:     d.extAPI.tokenBusy,
		}).Clicked() && !d.extAPI.tokenBusy {
			d.extAPI.rotateDialogOpen = true
		}
		return
	}
	if k.Button(c.Key("generate"), d.tr("生成令牌"), desktopkit.ButtonProps{
		Variant:  desktopkit.Primary,
		Size:     desktopkit.SizeSmall,
		Disabled: d.extAPI.tokenBusy,
		Busy:     d.extAPI.tokenBusy,
	}).Clicked() && !d.extAPI.tokenBusy {
		d.ensureExternalAPIToken()
	}
}

func (d *viewState) externalAPITokenSecretBar(c *ui.Context, k desktopkit.Kit) {
	bg := ui.RGB(246, 246, 249)
	border := k.Color("separator-border")
	divColor := k.Color("separator-border")
	if k.Dark {
		bg = ui.RGB(23, 23, 26)
	}
	displayToken := maskExternalAPIToken(d.extAPI.token)
	visLabel := d.tr("显示")
	if d.extAPI.tokenVisible {
		displayToken = d.extAPI.token
		visLabel = d.tr("隐藏")
	}

	ui.Row(c).Height(36).Padding(0, 4, 0, 12).Gap(4).AlignItems(ui.Center).Radius(8).Background(bg).Border(1, border).MinWidth(0).Children(func() {
		ui.Box(c.Key("val-wrap")).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			k.Text(c.Key("val"), displayToken, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true, Truncate: true})
		})
		if k.Button(c.Key("toggle-vis"), visLabel, desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
		}).Clicked() {
			d.extAPI.tokenVisible = !d.extAPI.tokenVisible
		}
		ui.Box(c.Key("div")).Size(1, 16).Background(divColor).Shrink(0)
		if k.Button(c.Key("copy-token"), d.tr("复制"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
			Icon:    desktopkit.IconCopy,
		}).Clicked() {
			d.copyPreviewText(d.extAPI.token, d.tr("已复制访问令牌"))
		}
	})
}

func externalAPIEndpointChip(c *ui.Context, k desktopkit.Kit, endpoint, copyLabel string, onCopy func()) {
	bg := ui.RGB(246, 246, 249)
	border := k.Color("separator-border")
	divColor := k.Color("separator-border")
	if k.Dark {
		bg = ui.RGB(23, 23, 26)
	}
	ui.Row(c).Height(32).Padding(0, 3, 0, 11).Gap(4).AlignItems(ui.Center).Radius(8).Background(bg).Border(1, border).Children(func() {
		k.Text(c.Key("url"), endpoint, desktopkit.TextProps{Role: desktopkit.RoleCaption, Monospace: true})
		ui.Box(c.Key("div")).Size(1, 16).Background(divColor).Shrink(0)
		if k.Button(c.Key("copy"), "", desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
			Icon:    desktopkit.IconCopy,
			Label:   copyLabel,
		}).Clicked() && onCopy != nil {
			onCopy()
		}
	})
}

func externalAPICallout(c *ui.Context, k desktopkit.Kit, tone desktopkit.StatusTone, message string) {
	bg := ui.RGBA(245, 158, 11, .10)
	fg := ui.RGB(146, 64, 14)
	iconColor := ui.RGB(180, 83, 9)
	if k.Dark {
		bg = ui.RGBA(245, 158, 11, .12)
		fg = ui.RGB(226, 194, 120)
		iconColor = ui.RGB(251, 191, 36)
	}
	if tone == desktopkit.StatusCritical {
		bg = ui.RGBA(220, 38, 38, .09)
		fg = ui.RGB(185, 28, 28)
		iconColor = ui.RGB(220, 38, 38)
		if k.Dark {
			bg = ui.RGBA(239, 68, 68, .13)
			fg = ui.RGB(248, 113, 113)
			iconColor = ui.RGB(248, 113, 113)
		}
	}
	ui.Row(c).Padding(11, 16).Gap(10).AlignItems(ui.Start).Background(bg).MinWidth(0).Children(func() {
		ui.Box(c.Key("icon-wrap")).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
			k.Icon(c.Key("ic"), desktopkit.IconWarning, 15).TextColor(iconColor)
		})
		ui.Box(c.Key("msg-wrap")).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			k.Text(c.Key("msg"), message, desktopkit.TextProps{Role: desktopkit.RoleCaption}).TextColor(fg)
		})
	})
}
