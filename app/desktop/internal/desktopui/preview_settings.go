package desktopui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

type previewSettingsState struct {
	revision      string
	excludedDraft string
	excludedError string
}

func (d *viewState) smartPreviewSettings(k desktopkit.Kit, cfg config.Config, instance config.Instance) {
	l := d.live
	ps := &d.pluginSettings.preview
	var s builtinpreview.Settings
	if instance.Preview != nil {
		s = *instance.Preview
	}
	if ps.revision != l.config.Current().Revision {
		ps.revision = l.config.Current().Revision
		ps.excludedDraft = strings.Join(s.ExcludedDomains, ", ")
		ps.excludedError = ""
	}
	busy := l.showBusy()
	enabled := cfg.PluginEnabled(builtinpreview.ID)
	linkOn := ui.NewSignal(s.LinkPreviewEnabled())
	favOn := ui.NewSignal(s.FetchFaviconEnabled())
	thumbOn := ui.NewSignal(s.FetchThumbnailEnabled())
	otpOn := ui.NewSignal(s.OTPPreviewEnabled())
	colorOn := ui.NewSignal(s.ColorPreviewEnabled())
	jsonOn := ui.NewSignal(s.JSONPreviewEnabled())
	qrOn := ui.NewSignal(s.QRPreviewEnabled())
	videoOn := ui.NewSignal(s.VideoPreviewEnabled())
	archiveOn := ui.NewSignal(s.ArchivePreviewEnabled())
	csvOn := ui.NewSignal(s.CSVPreviewEnabled())
	sheetOn := ui.NewSignal(s.SpreadsheetPreviewEnabled())

	reviewed := l.config.Current().Config.Plugins
	save := func(nextEnabled bool, next builtinpreview.Settings) {
		if l.busy {
			return
		}
		d.editSettings(settings.Preview(nextEnabled, next).ForPlugins(reviewed))
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("网页链接预览"),
		Footer: d.tr("仅处理整段为单个 HTTP/HTTPS 链接的条目，自动拦截本机与内网地址。重启桌面端后生效。"),
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("网页链接预览"),
			Description: d.tr("自动抓取网页标题与摘要，并支持按标题和摘要检索。"),
		}, nil, func() {
			k.Switch(linkOn, desktopkit.SwitchProps{
				Label:    d.tr("网页链接预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := linkOn.Peek()
				s.LinkPreview = &v
				save(enabled, s)
			})
		}).Key("link-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("抓取网站图标"),
			Description: d.tr("抓取并缓存站点图标用于列表和详情页展示。"),
		}, nil, func() {
			k.Switch(favOn, desktopkit.SwitchProps{
				Label:    d.tr("抓取网站图标"),
				Disabled: busy || !enabled || !linkOn.Peek(),
			}).OnChange(func() {
				v := favOn.Peek()
				s.FetchFavicon = &v
				save(enabled, s)
			})
		}).Key("fetch-favicon")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("抓取网页封面图"),
			Description: d.tr("默认抓取网页 og:image 封面图用于链接预览卡片。"),
		}, nil, func() {
			k.Switch(thumbOn, desktopkit.SwitchProps{
				Label:    d.tr("抓取网页封面图"),
				Disabled: busy || !enabled || !linkOn.Peek(),
			}).OnChange(func() {
				v := thumbOn.Peek()
				s.FetchThumbnail = &v
				save(enabled, s)
			})
		}).Key("fetch-thumbnail")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("排除域名"),
			Description: d.tr("不抓取匹配的域名（支持子域名，多个域名用逗号分隔，回车保存）。"),
		}, nil, func() {
			ui.Box().Key("excluded-domains-box").Style(style.Width(240)).Children(func() {
				k.TextField(desktopkit.TextFieldProps{
					Label:       d.tr("排除域名"),
					Placeholder: "intranet.example, corp.local",
					Value:       ui.NewSignal(ps.excludedDraft),
					OnEdit:      func(value string) { ps.excludedDraft = value },
					Disabled:    busy || !enabled || !linkOn.Peek(),
					Error:       d.tr(ps.excludedError),
					OnSubmit: func() {
						if l.busy {
							return
						}
						domains := parseExcludedDomainsDraft(ps.excludedDraft)
						candidate := s
						candidate.ExcludedDomains = domains
						if err := candidate.Validate(); err != nil {
							ps.excludedError = "域名格式无效，请以逗号分隔合法主机名（最多 64 个）。"
						} else {
							ps.excludedError = ""
							s.ExcludedDomains = domains
							save(enabled, s)
						}
						d.publishView()
					},
				})
			})
		}).Key("excluded-domains")
	}).Key("smart-preview-link")

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("文本与图片智能预览"),
		Footer: d.tr("纯本地轻量解析，不发起网络请求。修改后重启桌面端生效。"),
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("验证码识别"),
			Description: d.tr("自动提取短信或消息中的一次性验证码，支持高亮展示与一键复制。"),
		}, nil, func() {
			k.Switch(otpOn, desktopkit.SwitchProps{
				Label:    d.tr("验证码识别"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := otpOn.Peek()
				s.OTPPreview = &v
				save(enabled, s)
			})
		}).Key("otp-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("颜色值预览"),
			Description: d.tr("识别 #RGB、#RRGGBB 与 rgb() 色值并展示色块预览。"),
		}, nil, func() {
			k.Switch(colorOn, desktopkit.SwitchProps{
				Label:    d.tr("颜色值预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := colorOn.Peek()
				s.ColorPreview = &v
				save(enabled, s)
			})
		}).Key("color-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("JSON 结构化预览"),
			Description: d.tr("对 32 KB 以内的完整 JSON 对象或数组展示结构摘要与格式化视图。"),
		}, nil, func() {
			k.Switch(jsonOn, desktopkit.SwitchProps{
				Label:    d.tr("JSON 结构化预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := jsonOn.Peek()
				s.JSONPreview = &v
				save(enabled, s)
			})
		}).Key("json-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("图片二维码识别"),
			Description: d.tr("自动解析 PNG 图片中的二维码内容，支持直接复制或打开。"),
		}, nil, func() {
			k.Switch(qrOn, desktopkit.SwitchProps{
				Label:    d.tr("图片二维码识别"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := qrOn.Peek()
				s.QRPreview = &v
				save(enabled, s)
			})
		}).Key("qr-preview")
	}).Key("smart-preview-text-image")

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("文件智能预览"),
		Footer: d.tr("均采用纯 Go 轻量头信息/流式解析，不解压或加载完整大文件。重启桌面端后生效。"),
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("视频文件元数据预览"),
			Description: d.tr("展示 MP4 / MOV / WebM / MKV / AVI 时长、画幅、分辨率与编解码信息，并支持按 4K、竖屏、HEVC、无音轨 等特征检索。"),
		}, nil, func() {
			k.Switch(videoOn, desktopkit.SwitchProps{
				Label:    d.tr("视频文件元数据预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := videoOn.Peek()
				s.VideoPreview = &v
				save(enabled, s)
			})
		}).Key("video-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("压缩包第一层预览"),
			Description: d.tr("无需解压即可查看 ZIP / TAR / TAR.GZ / TAR.ZST 压缩包第一层目录与文件列表。"),
		}, nil, func() {
			k.Switch(archiveOn, desktopkit.SwitchProps{
				Label:    d.tr("压缩包第一层预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := archiveOn.Peek()
				s.ArchivePreview = &v
				save(enabled, s)
			})
		}).Key("archive-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("CSV / TSV 表格预览"),
			Description: d.tr("仅读取前 64 KB 自动识别分隔符并预览表头与前 5 行数据。"),
		}, nil, func() {
			k.Switch(csvOn, desktopkit.SwitchProps{
				Label:    d.tr("CSV / TSV 表格预览"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := csvOn.Peek()
				s.CSVPreview = &v
				save(enabled, s)
			})
		}).Key("csv-preview")

		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("电子表格预览 (XLSX)"),
			Description: d.tr("流式解析 XLSX 工作表名称、表头与前 5 行数据，不加载整表。"),
		}, nil, func() {
			k.Switch(sheetOn, desktopkit.SwitchProps{
				Label:    d.tr("电子表格预览 (XLSX)"),
				Disabled: busy || !enabled,
			}).OnChange(func() {
				v := sheetOn.Peek()
				s.SpreadsheetPreview = &v
				save(enabled, s)
			})
		}).Key("spreadsheet-preview")
	}).Key("smart-preview-files")

	k.Text(d.tr("智能预览的异步富化与预览注解能力同时开放给第三方插件；你也可以安装外部预览插件并在高级设置中调整优先级。"), footnote).Key("preview-ext-note")
}

func parseExcludedDomainsDraft(raw string) []string {
	normalized := strings.ReplaceAll(raw, "，", ",")
	parts := strings.Split(normalized, ",")
	var out []string
	for _, p := range parts {
		d := strings.TrimSpace(p)
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}
