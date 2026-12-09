// Package fixtures supplies synthetic data for previews and view acceptance only.
package fixtures

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

const QuickReference = "885546c7cf6f6f0d2076104efd1d90d9f73d9744"

// Data holds the synthetic service snapshot and inputs for clipboard records.
type Data struct {
	ImagePNG         []byte
	Config           config.Config
	Status           api.Status
	Entries          []EntrySeed
	QuickEntries     []QuickEntrySeed
	Tags             []string
	Backends         []api.SyncBackendInfo
	Candidates       []api.Candidate
	AuditTraces      []engine.AuditTraceDetail
	Layout, Selected string
}

// EntrySeed is an input record in the recorder's JSON document.
type EntrySeed struct {
	ID, Title, Text, Source, Date, Size             string
	SourceAppName, SourceAppID, SourceAppIcon, Kind string
	Tags                                            []string
	Pinned                                          bool
}

// QuickEntrySeed preserves the recorder's standalone Quick Panel inputs.
type QuickEntrySeed struct {
	ID, Title, Text, Kind, Source, Age        string
	SourceAppName, SourceAppID, SourceAppIcon string
	Tags                                      []string
	Favorite, Lost                            bool
}

// TagSeed is the JSON input for a tag name and desktop presentation.
type TagSeed struct {
	ID, Name, Color string
	Sidebar         bool
}

func (d *Data) SetTags(tags []TagSeed) {
	d.Tags = nil
	d.Config.Desktop.TagColors = make(map[string]string, len(tags))
	d.Config.Desktop.TagSidebar = make(map[string]bool, len(tags))
	for _, tag := range tags {
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(tag.ID)))
		if tag.Color != "" {
			d.Config.Desktop.TagColors[key] = tag.Color
		}
		d.Config.Desktop.TagSidebar[key] = tag.Sidebar
		d.Tags = append(d.Tags, tag.ID)
	}
}

func Desktop(theme string) Data {
	cfg := config.Default()
	cfg.DeviceName = "MacBook Pro"
	cfg.Desktop.Language = "zh-CN"
	cfg.Desktop.ColorMode = theme
	cfg.Sync.Relay.Enabled = true
	cfg.Plugins.Instances = map[string]config.Instance{
		"builtin.tailcat": {Sync: config.BackendSync{AutoFileMaxBytes: 100 << 20}},
	}
	d := Data{Config: cfg, Status: api.Status{ID: "demo-local", Name: cfg.DeviceName}, Layout: "list", Selected: "note"}

	d.Entries = []EntrySeed{
		{ID: "note", Title: "周一产品讨论", Text: "周一产品讨论\n\n1. 确认桌面端布局与导航。\n2. 核对设备连接状态。\n3. 整理本周设计评审记录。\n\n下次评审：周三 14:00。", Source: "local", Date: "今天 10:42", Size: "96 个字符", SourceAppName: "Notion", SourceAppID: "notion.id", SourceAppIcon: "notion", Kind: "text", Tags: []string{"工作"}, Pinned: true},
		{ID: "code", Title: "HTTP 服务示例", Text: "func main() {\n    http.HandleFunc(\"/health\", handler)\n    http.ListenAndServe(\":8080\", nil)\n}", Source: "linux", Date: "今天 10:35", Size: "Go · 4 行", SourceAppName: "VS Code", SourceAppID: "com.microsoft.VSCode", SourceAppIcon: "vscode", Kind: "code", Tags: []string{"开发"}},
		{ID: "link", Title: "Unic", Text: "https://github.com/UniClipboard/UniClipboard", Source: "windows", Date: "今天 10:28", Size: "链接", SourceAppName: "Google Chrome", SourceAppID: "com.google.Chrome", SourceAppIcon: "chrome", Kind: "text", Tags: []string{"工作", plugin.TagLink}},
		{ID: "image", Title: "桌面布局.png", Text: "桌面布局", Source: "phone", Date: "今天 10:16", Size: "1600 × 1000 · PNG · 286 KB", SourceAppName: "Figma", SourceAppID: "com.figma.Desktop", SourceAppIcon: "figma", Kind: "image", Tags: []string{"设计"}},
		{ID: "files", Title: "设计交付 · 3 个文件", Text: "界面规范.pdf\n组件清单.csv\n桌面布局.png", Source: "windows", Date: "今天 09:50", Size: "3 个文件 · 12.8 MB", SourceAppName: "访达", SourceAppID: "com.apple.finder", SourceAppIcon: "finder", Kind: "file", Tags: []string{"设计", "工作"}},
		{ID: "text", Title: "会议室预订", Text: "已预订 3 楼会议室。\n时间：14:00—15:00。\n参会人数：6 人。", Source: "local", Date: "昨天 17:20", Size: "42 个字符", SourceAppName: "Slack", SourceAppID: "com.tinyspeck.slackmacgap", SourceAppIcon: "slack", Kind: "text"},
		{ID: "offline", Title: "发布检查清单", Text: "确认版本号\n确认安装包\n核对更新说明", Source: "linux", Date: "昨天 16:05", Size: "21 个字符", Kind: "text", Tags: []string{"开发"}},
	}
	// Match the reference's eight current-day rows and fourteen older rows.
	// Use fabricated content rather than the user's clipboard data.
	d.Entries = slices.Insert(d.Entries, 5,
		EntrySeed{ID: "schedule", Title: "下午设计评审：确认三栏布局、字体和控件间距", Text: "下午 14:00 开始设计评审。请准备界面规范与组件清单。", Source: "local", Date: "今天 09:30", Size: "26 个字符", SourceAppName: "Slack", SourceAppID: "com.tinyspeck.slackmacgap", SourceAppIcon: "slack", Kind: "text"},
		EntrySeed{ID: "notes", Title: "本周迭代安排", Text: "完成历史窗口、设备管理和设置页面的布局核对。", Source: "local", Date: "今天 09:15", Size: "22 个字符", SourceAppName: "Notion", SourceAppID: "notion.id", SourceAppIcon: "notion", Kind: "text"},
		EntrySeed{ID: "thanks", Title: "收到，评审记录已经整理完成。", Text: "收到，评审记录已经整理完成。", Source: "windows", Date: "今天 08:50", Size: "14 个字符", SourceAppName: "微信", SourceAppID: "com.tencent.xinWeChat", SourceAppIcon: "wechat", Kind: "text"},
	)
	older := []string{"确认设备名称与连接状态的显示方式", "整理桌面端快捷键说明", "历史内容预览与图片缩放", "组件清单与界面规范", "发送文件后的进度显示", "调整列表选中状态与悬停状态", "检查窄窗口中的返回操作", "核对深色模式下的文本对比度", "新增设备的指纹核对步骤", "统一设置页面中的分组间距", "更新设计评审结论", "明天继续核对安装包"}
	for i, title := range older {
		d.Entries = append(d.Entries, EntrySeed{ID: fmt.Sprintf("older-%d", i), Title: title, Text: title, Source: "local", Date: fmt.Sprintf("昨天 %02d:20", 15-i), Kind: "text"})
	}
	d.Backends = []api.SyncBackendInfo{
		{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", TransportKind: "peer_sessions", State: "running", Pairing: true},
		{ID: "e2e.work", ImplementationID: "acme.lan-sync", TransportKind: "peer_sessions", State: "running", Pairing: true},
		{ID: "wx.bridge", ImplementationID: "community.wechat-ime", TransportKind: "external", State: "running", ExternalChannels: true},
		{ID: "e2e.backup", ImplementationID: "acme.lan-sync", TransportKind: "peer_sessions", State: "disabled", Pairing: true},
	}
	now := time.Now()
	policy := engine.DefaultBindingSyncPolicy()
	d.Status.Peers = []api.PeerStatus{
		{ID: "windows", Name: "工作电脑", UserName: "工作电脑", ReportedName: "DESKTOP-8K2F1", Connected: true, Revision: 1,
			DeviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindComputer, OS: engine.DeviceOSWindows}, LastSeen: now.Add(-2 * time.Minute).Unix(),
			Fingerprint: "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
			Bindings: []engine.DeviceBinding{
				{ID: "b1", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Policy: policy, Connection: "connected", ConnectionPath: "direct", LatencyMs: 4, LastCheckedMs: now.UnixMilli(), LastActiveMs: now.Add(-2 * time.Minute).UnixMilli(), Revision: 1},
				{ID: "b2", InstanceID: "e2e.work", State: "pending", SyncEnabled: true, Policy: policy, Connection: "disconnected", Revision: 1},
			},
		},
		{ID: "linux", Name: "Linux 工作站", ReportedName: "Linux 工作站", Connected: true, Revision: 1,
			DeviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindComputer, OS: engine.DeviceOSLinux}, LastSeen: now.Add(-18 * time.Minute).Unix(),
			Fingerprint: "E310 4B6A 92CF 7D05 18A3 CC42 6F9B 20D7",
			Bindings: []engine.DeviceBinding{
				{ID: "b3", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Policy: policy, Connection: "connected", ConnectionPath: "derp", LatencyMs: 42, LastCheckedMs: now.UnixMilli(), LastActiveMs: now.Add(-18 * time.Minute).UnixMilli(), Revision: 1},
				{ID: "b4", InstanceID: "e2e.work", State: "authorized", SyncEnabled: true, Policy: policy, Connection: "disconnected", LastError: "unreachable", Revision: 1},
			},
		},
		{ID: "phone", Name: "我的手机", UserName: "我的手机", ReportedName: "Pixel 9 Pro", Revision: 1,
			DeviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindPhone, OS: engine.DeviceOSAndroid}, LastSeen: now.Add(-3 * time.Hour).Unix(),
			Fingerprint: "5D08 AA13 7E42 9B6C F1D4 30E7 82A5 C619",
			Bindings:    []engine.DeviceBinding{{ID: "b5", InstanceID: "builtin.tailcat", State: "authorized", Policy: policy, Connection: "disconnected", LastActiveMs: now.Add(-3 * time.Hour).UnixMilli(), Revision: 1}},
		},
		{ID: "spare", Name: "备机 Mac mini", UserName: "备机 Mac mini", ReportedName: "Mac-mini.local", Revision: 1,
			DeviceInfo: &engine.DeviceInfo{Kind: engine.DeviceKindUnknown, OS: engine.DeviceOSUnknown}, LastSeen: now.AddDate(0, 0, -5).Unix(),
			Fingerprint: "1C77 90AE 5B24 E6F1 03D9 A78B 4C52 8E10",
		},
		{ID: "ch-wx", Name: "微信输入法 · 个人组", Kind: "external", BackendID: "wx.bridge", Enabled: true, AutoApply: true, Revision: 1, LastSeen: now.Unix()},
	}
	d.Status.Pending = []api.PendingPeer{
		{ID: "windows", Name: "工作电脑", Fingerprint: d.Status.Peers[0].Fingerprint, Revision: 1, Time: now.Unix(),
			Paths:    []engine.DeviceBinding{{ID: "b2", InstanceID: "e2e.work", State: "pending", Revision: 1}},
			Bindings: []api.BindingApproval{{ID: "b2", Revision: 1}}},
		{ID: "p1", Name: "新电脑", ByCode: true, Fingerprint: "4A8C 2E91 7B30 D6F5 08B1 E49A 53C2 7F6D", Revision: 1, Time: now.Unix(),
			Paths:    []engine.DeviceBinding{{ID: "bp1", InstanceID: "builtin.tailcat", State: "pending", Revision: 1}},
			Bindings: []api.BindingApproval{{ID: "bp1", Revision: 1}}},
	}
	d.Candidates = []api.Candidate{{ID: "c1", Name: "书房 iMac", IntroducedBy: []string{"工作电脑"}, BackendID: "builtin.tailcat", LastSeen: now.Unix()}}
	d.SetTags([]TagSeed{
		{ID: "工作", Name: "工作", Color: "blue", Sidebar: true},
		{ID: "设计", Name: "设计", Color: "purple", Sidebar: true},
		{ID: "开发", Name: "开发", Color: "green", Sidebar: true},
		{ID: "自定义标签", Name: "自定义标签", Color: "orange"},
	})
	d.Config.Desktop.TagSidebar[fmt.Sprintf("%x", sha256.Sum256([]byte(plugin.TagCode)))] = true
	d.AuditTraces = AuditTraces()
	d.QuickEntries = quickEntries()
	return d
}

func quickEntries() []QuickEntrySeed {
	entries := []QuickEntrySeed{
		{ID: "note", Title: "周一产品讨论", Text: "周一产品讨论\n\n1. 确认桌面端布局与导航。\n2. 核对设备连接状态。\n3. 整理本周设计评审记录。\n\n下次评审：周三 14:00。", Kind: "文本", Source: "本机", Age: "刚刚", SourceAppName: "Notion", SourceAppID: "notion.id", SourceAppIcon: "notion", Tags: []string{"工作"}},
		{ID: "code", Title: "HTTP 服务示例", Text: "func main() {\n    http.HandleFunc(\"/health\", handler)\n    http.ListenAndServe(\":8080\", nil)\n}", Kind: "代码", Source: "Linux 工作站", Age: "2分钟前", SourceAppName: "VS Code", SourceAppID: "com.microsoft.VSCode", SourceAppIcon: "vscode", Tags: []string{"代码", "开发"}},
		{ID: "link", Title: "github.com/UniClipboard/UniClipboard", Text: "https://github.com/UniClipboard/UniClipboard", Kind: "链接", Source: "工作电脑", Age: "5分钟前", SourceAppName: "Google Chrome", SourceAppID: "com.google.Chrome", SourceAppIcon: "chrome", Tags: []string{"链接", "工作"}},
		{ID: "rich", Title: "设计评审记录", Text: "设计评审记录\n\n确认列表高度与键盘操作。\n保留清晰的选中状态。", Kind: "富文本", Source: "本机", Age: "8分钟前", SourceAppName: "Slack", SourceAppID: "com.tinyspeck.slackmacgap", SourceAppIcon: "slack", Tags: []string{"工作"}},
		{ID: "files", Title: "界面规范.pdf", Text: "界面规范.pdf\n组件清单.csv\n桌面布局.png", Kind: "文件", Source: "工作电脑", Age: "12分钟前", SourceAppName: "访达", SourceAppID: "com.apple.finder", SourceAppIcon: "finder", Tags: []string{"设计", "工作"}},
		{ID: "image", Title: "桌面布局.png", Text: "桌面布局.png", Kind: "图片", Source: "我的手机", Age: "16分钟前", SourceAppName: "Figma", SourceAppID: "com.figma.Desktop", SourceAppIcon: "figma", Tags: []string{"设计"}},
		{ID: "schedule", Title: "下午设计评审：确认三栏布局、字体和控件间距", Text: "下午 14:00 开始设计评审。请准备界面规范与组件清单。", Kind: "文本", Source: "本机", Age: "20分钟前", SourceAppName: "Slack", SourceAppID: "com.tinyspeck.slackmacgap", SourceAppIcon: "slack"},
		{ID: "meeting", Title: "会议室预订", Text: "已预订 3 楼会议室。\n时间：14:00—15:00。\n参会人数：6 人。", Kind: "文本", Source: "本机", Age: "25分钟前", SourceAppName: "微信", SourceAppID: "com.tencent.xinWeChat", SourceAppIcon: "wechat", Favorite: true},
		{ID: "older", Title: "发布检查清单", Text: "确认版本号\n确认安装包\n核对更新说明", Kind: "文本", Source: "本机", Age: "昨天", Tags: []string{"开发"}},
		{ID: "lost", Title: "丢失的文件.zip", Text: "丢失的文件.zip", Kind: "文件", Source: "工作电脑", Age: "1小时前", Lost: true},
	}
	for i := 1; i <= 14; i++ {
		item := QuickEntrySeed{ID: fmt.Sprintf("image-%02d", i), Title: fmt.Sprintf("界面方案-%02d.png", i), Text: fmt.Sprintf("界面方案-%02d.png", i), Kind: "图片", Source: "我的手机", Age: "昨天", Tags: []string{"设计"}}
		switch i % 3 {
		case 1:
			item.SourceAppName, item.SourceAppID, item.SourceAppIcon = "Figma", "com.figma.Desktop", "figma"
		case 2:
			item.SourceAppName, item.SourceAppID, item.SourceAppIcon = "Google Chrome", "com.google.Chrome", "chrome"
		}
		entries = append(entries, item)
	}

	return entries
}

// ContentTag returns the built-in tag for a seed kind.
func ContentTag(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "image":
		return plugin.TagImage
	case "file", "files":
		return plugin.TagFiles
	default:
		return plugin.TagText
	}
}
