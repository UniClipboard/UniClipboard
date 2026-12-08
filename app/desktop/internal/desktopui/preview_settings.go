package desktopui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

type previewSettingsState struct {
	revision      string
	excludedDraft string
	excludedError string
}

func (d *viewState) smartPreviewSettings(c *ui.Context, k desktopkit.Kit, cfg config.Config, instance config.Instance) {
	l := d.live
	ps := &d.pluginSettings.preview
	var s builtinpreview.Settings
	if instance.Preview != nil {
		s = *instance.Preview
	}
	if ps.revision != l.config.Revision {
		ps.revision = l.config.Revision
		ps.excludedDraft = strings.Join(s.ExcludedDomains, ", ")
		ps.excludedError = ""
	}
	busy := l.showBusy()
	logicBusy := l.busy
	enabled := cfg.PluginEnabled(builtinpreview.ID)
	linkOn := s.LinkPreviewEnabled()
	favOn := s.FetchFaviconEnabled()
	thumbOn := s.FetchThumbnailEnabled()
	otpOn := s.OTPPreviewEnabled()
	colorOn := s.ColorPreviewEnabled()
	jsonOn := s.JSONPreviewEnabled()
	qrOn := s.QRPreviewEnabled()
	videoOn := s.VideoPreviewEnabled()
	archiveOn := s.ArchivePreviewEnabled()
	csvOn := s.CSVPreviewEnabled()
	sheetOn := s.SpreadsheetPreviewEnabled()

	save := func(nextEnabled bool, next builtinpreview.Settings) {
		en := nextEnabled
		instance.Enabled = &en
		copySettings := next
		instance.Preview = &copySettings
		cfg.Plugins.Instances[builtinpreview.ID] = instance
		d.saveLiveConfig(cfg)
	}

	k.SettingsGroup(c.Key("smart-preview-link"), desktopkit.SettingsGroupProps{
		Title:  d.tr("网页链接预览"),
		Footer: d.tr("仅处理整段为单个 HTTP/HTTPS 链接的条目，自动拦截本机与内网地址。重启桌面端后生效。"),
	}, func() {
		k.SettingsRow(c.Key("link-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("网页链接预览"),
			Description: d.tr("自动抓取网页标题与摘要，并支持按标题和摘要检索。"),
		}, nil, func() {
			if k.Switch(c, &linkOn, desktopkit.SwitchProps{
				Label:    d.tr("网页链接预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := linkOn
				s.LinkPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("fetch-favicon"), desktopkit.SettingsRowProps{
			Label:       d.tr("抓取网站图标"),
			Description: d.tr("抓取并缓存站点图标用于列表和详情页展示。"),
		}, nil, func() {
			if k.Switch(c, &favOn, desktopkit.SwitchProps{
				Label:    d.tr("抓取网站图标"),
				Disabled: busy || !enabled || !linkOn,
			}).Changed() {
				v := favOn
				s.FetchFavicon = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("fetch-thumbnail"), desktopkit.SettingsRowProps{
			Label:       d.tr("抓取网页封面图"),
			Description: d.tr("默认抓取网页 og:image 封面图用于链接预览卡片。"),
		}, nil, func() {
			if k.Switch(c, &thumbOn, desktopkit.SwitchProps{
				Label:    d.tr("抓取网页封面图"),
				Disabled: busy || !enabled || !linkOn,
			}).Changed() {
				v := thumbOn
				s.FetchThumbnail = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("excluded-domains"), desktopkit.SettingsRowProps{
			Label:       d.tr("排除域名"),
			Description: d.tr("不抓取匹配的域名（支持子域名，多个域名用逗号分隔，回车保存）。"),
		}, nil, func() {
			field := k.TextField(c, desktopkit.TextFieldProps{
				Label:       d.tr("排除域名"),
				Placeholder: "intranet.example, corp.local",
				Value:       &ps.excludedDraft,
				Disabled:    busy || !enabled || !linkOn,
				Error:       d.tr(ps.excludedError),
			})
			if field.Submitted && !logicBusy {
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
			}
		})
	})

	k.SettingsGroup(c.Key("smart-preview-text-image"), desktopkit.SettingsGroupProps{
		Title:  d.tr("文本与图片智能预览"),
		Footer: d.tr("纯本地轻量解析，不发起网络请求。修改后重启桌面端生效。"),
	}, func() {
		k.SettingsRow(c.Key("otp-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("验证码识别"),
			Description: d.tr("自动提取短信或消息中的一次性验证码，支持高亮展示与一键复制。"),
		}, nil, func() {
			if k.Switch(c, &otpOn, desktopkit.SwitchProps{
				Label:    d.tr("验证码识别"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := otpOn
				s.OTPPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("color-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("颜色值预览"),
			Description: d.tr("识别 #RGB、#RRGGBB 与 rgb() 色值并展示色块预览。"),
		}, nil, func() {
			if k.Switch(c, &colorOn, desktopkit.SwitchProps{
				Label:    d.tr("颜色值预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := colorOn
				s.ColorPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("json-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("JSON 结构化预览"),
			Description: d.tr("对 32 KB 以内的完整 JSON 对象或数组展示结构摘要与格式化视图。"),
		}, nil, func() {
			if k.Switch(c, &jsonOn, desktopkit.SwitchProps{
				Label:    d.tr("JSON 结构化预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := jsonOn
				s.JSONPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("qr-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("图片二维码识别"),
			Description: d.tr("自动解析 PNG 图片中的二维码内容，支持直接复制或打开。"),
		}, nil, func() {
			if k.Switch(c, &qrOn, desktopkit.SwitchProps{
				Label:    d.tr("图片二维码识别"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := qrOn
				s.QRPreview = &v
				save(enabled, s)
			}
		})
	})

	k.SettingsGroup(c.Key("smart-preview-files"), desktopkit.SettingsGroupProps{
		Title:  d.tr("文件智能预览"),
		Footer: d.tr("均采用纯 Go 轻量头信息/流式解析，不解压或加载完整大文件。重启桌面端后生效。"),
	}, func() {
		k.SettingsRow(c.Key("video-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("视频文件元数据预览"),
			Description: d.tr("展示 MP4 / MOV / WebM / MKV / AVI 时长、画幅、分辨率与编解码信息，并支持按 4K、竖屏、HEVC、无音轨 等特征检索。"),
		}, nil, func() {
			if k.Switch(c, &videoOn, desktopkit.SwitchProps{
				Label:    d.tr("视频文件元数据预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := videoOn
				s.VideoPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("archive-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("压缩包第一层预览"),
			Description: d.tr("无需解压即可查看 ZIP / TAR / TAR.GZ / TAR.ZST 压缩包第一层目录与文件列表。"),
		}, nil, func() {
			if k.Switch(c, &archiveOn, desktopkit.SwitchProps{
				Label:    d.tr("压缩包第一层预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := archiveOn
				s.ArchivePreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("csv-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("CSV / TSV 表格预览"),
			Description: d.tr("仅读取前 64 KB 自动识别分隔符并预览表头与前 5 行数据。"),
		}, nil, func() {
			if k.Switch(c, &csvOn, desktopkit.SwitchProps{
				Label:    d.tr("CSV / TSV 表格预览"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := csvOn
				s.CSVPreview = &v
				save(enabled, s)
			}
		})

		k.SettingsRow(c.Key("spreadsheet-preview"), desktopkit.SettingsRowProps{
			Label:       d.tr("电子表格预览 (XLSX)"),
			Description: d.tr("流式解析 XLSX 工作表名称、表头与前 5 行数据，不加载整表。"),
		}, nil, func() {
			if k.Switch(c, &sheetOn, desktopkit.SwitchProps{
				Label:    d.tr("电子表格预览 (XLSX)"),
				Disabled: busy || !enabled,
			}).Changed() {
				v := sheetOn
				s.SpreadsheetPreview = &v
				save(enabled, s)
			}
		})
	})

	k.Text(c.Key("preview-ext-note"), d.tr("智能预览的异步富化与预览注解能力同时开放给第三方插件；你也可以安装外部预览插件并在高级设置中调整优先级。"), footnote)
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
