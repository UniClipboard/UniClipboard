package desktopui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

type previewSettingsState struct {
	revision      string
	excludedDraft string
	excludedError string
}

func (d *viewState) smartPreviewSettings(k desktopkit.Kit, cfg form.Fields) {
	l := d.live
	ps := &d.pluginSettings.preview
	preview := plugins.PreviewSettings(cfg, d.live.Settings)
	if ps.revision != l.Settings.View().Revision {
		ps.revision = l.Settings.View().Revision
		ps.excludedDraft = preview.Domains
		ps.excludedError = ""
	}
	busy := l.showBusy()
	toggle := func(key, label, description string, option plugins.PreviewOption) {
		on := ui.NewSignal(option.On)
		k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr(label), Description: d.tr(description)}, nil, func() {
			k.Switch(on, desktopkit.SwitchProps{Label: d.tr(label), Disabled: busy || !option.Available}).OnChange(func() {
				if !l.busy {
					d.editSettings(option.Edit(on.Peek()))
				}
			})
		}).Key(key)
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("网页链接预览"),
		Footer: d.tr("仅处理整段为单个 HTTP/HTTPS 链接的条目，自动拦截本机与内网地址。重启桌面端后生效。"),
	}, func() {
		toggle("link-preview", "网页链接预览", "自动抓取网页标题与摘要，并支持按标题和摘要检索。", preview.Links)

		toggle("fetch-favicon", "抓取网站图标", "抓取并缓存站点图标用于列表和详情页展示。", preview.Favicons)

		toggle("fetch-thumbnail", "抓取网页封面图", "默认抓取网页 og:image 封面图用于链接预览卡片。", preview.Thumbnails)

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
					Disabled:    busy || !preview.Links.Available || !preview.Links.On,
					Error:       d.tr(ps.excludedError),
					OnSubmit: func() {
						if l.busy {
							return
						}
						edit, valid := preview.EditDomains(ps.excludedDraft)
						if !valid {
							ps.excludedError = "域名格式无效，请以逗号分隔合法主机名（最多 64 个）。"
						} else {
							ps.excludedError = ""
							d.editSettings(edit)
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
		toggle("otp-preview", "验证码识别", "自动提取短信或消息中的一次性验证码，支持高亮展示与一键复制。", preview.OTP)

		toggle("color-preview", "颜色值预览", "识别 #RGB、#RRGGBB 与 rgb() 色值并展示色块预览。", preview.Color)

		toggle("json-preview", "JSON 结构化预览", "对 32 KB 以内的完整 JSON 对象或数组展示结构摘要与格式化视图。", preview.JSON)

		toggle("qr-preview", "图片二维码识别", "自动解析 PNG 图片中的二维码内容，支持直接复制或打开。", preview.QR)
	}).Key("smart-preview-text-image")

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("文件智能预览"),
		Footer: d.tr("均采用纯 Go 轻量头信息/流式解析，不解压或加载完整大文件。重启桌面端后生效。"),
	}, func() {
		toggle("video-preview", "视频文件元数据预览", "展示 MP4 / MOV / WebM / MKV / AVI 时长、画幅、分辨率与编解码信息，并支持按 4K、竖屏、HEVC、无音轨 等特征检索。", preview.Video)

		toggle("archive-preview", "压缩包第一层预览", "无需解压即可查看 ZIP / TAR / TAR.GZ / TAR.ZST 压缩包第一层目录与文件列表。", preview.Archive)

		toggle("csv-preview", "CSV / TSV 表格预览", "仅读取前 64 KB 自动识别分隔符并预览表头与前 5 行数据。", preview.CSV)

		toggle("spreadsheet-preview", "电子表格预览 (XLSX)", "流式解析 XLSX 工作表名称、表头与前 5 行数据，不加载整表。", preview.Spreadsheet)
	}).Key("smart-preview-files")

	k.Text(d.tr("智能预览的异步富化与预览注解能力同时开放给第三方插件；你也可以安装外部预览插件并在高级设置中调整优先级。"), footnote).Key("preview-ext-note")
}
