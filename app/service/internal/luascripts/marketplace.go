package luascripts

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin/settings"
)

const (
	// DefaultMarketplaceURL is the static JSON plugin registry hosted on GitHub.
	// Override with UNIC_PLUGIN_REGISTRY_URL (or "off" for offline/bundled mode).
	DefaultMarketplaceURL = "https://raw.githubusercontent.com/UniClipboard/unic-plugins/main/registry.json"

	marketplaceCacheFile = "marketplace-cache.json"
	marketplaceCacheTTL  = 15 * time.Minute
	marketplaceMaxBytes  = 512 << 10
	marketplaceMaxItems  = 256
	marketplaceFetchTime = 4 * time.Second
)

var validMarketplaceCategories = []string{"share", "text", "organize", "sync", "import"}

//go:embed marketplace_i18n.json
var bundledMarketplaceTranslations []byte

var bundledMarketplaceI18N = func() map[string]map[string]api.MarketplaceText {
	var translations map[string]map[string]api.MarketplaceText
	if err := json.Unmarshal(bundledMarketplaceTranslations, &translations); err != nil {
		panic(err)
	}
	return translations
}()

type marketplaceCacheRecord struct {
	FetchedAt time.Time             `json:"fetched_at"`
	Catalog   api.PluginMarketplace `json:"catalog"`
}

// BundledMarketplace returns the built-in official catalog used when remote
// registry fetching is disabled or unreachable without a warm local cache.
func BundledMarketplace() api.PluginMarketplace {
	cat := api.PluginMarketplace{
		Version: 1,
		Source:  "bundled",
		Plugins: []api.MarketplaceEntry{
			{
				ID:            "unic.wenshushu",
				Name:          "文叔叔临时分享",
				Icon:          "link",
				Author:        "Unic 官方",
				Official:      true,
				Category:      "share",
				Version:       "0.1.1",
				Summary:       "将选中的文本、图片或文件一键生成约 24 小时有效的临时下载链接。",
				Description:   "无需登录账号、无需任何配置。在剪贴板历史中选中文本、图片或文件并触发动作，插件会将所选内容上传至文叔叔，并将公开下载链接作为新历史条目返回。",
				Highlights:    []string{"免配置开箱即用", "支持文本 / 图片 / 文件（不含目录）", "约 24 小时自动过期"},
				HowTo:         []string{"在剪贴板历史中选中一条文本、图片或文件", "在右键菜单或工具栏打开「动作」并点击「通过文叔叔临时分享」", "上传完成后返回公开下载链接，原条目保持不变"},
				Privacy:       "仅在你主动点击分享动作时上传所选条目；安装或启用不会自动上传剪贴板内容。",
				ZeroConfig:    true,
				Repository:    "https://github.com/UniClipboard/unic-plugin-wenshushu",
				Ref:           "8e0c92fcb0a033cc0a934ef6ec193b391ad104e1",
				BuildFallback: true,
				Capabilities:  []string{"action"},
			},
			{
				ID:            "unic.wormhole",
				Name:          "Wormhole 临时分享",
				Icon:          "lock",
				Author:        "Unic 官方",
				Official:      true,
				Category:      "share",
				Version:       "0.1.0",
				Summary:       "将选中的文本、图片或文件生成端到端加密的临时下载链接。",
				Description:   "无需账号或配置。在剪贴板历史中选中条目并触发分享动作。上传完成后，链接会保存为一条新的历史记录。",
				Highlights:    []string{"端到端加密", "支持文本、图片和多个文件", "约 24 小时自动过期"},
				HowTo:         []string{"在剪贴板历史中选中一条文本、图片或文件", "打开「动作」并点击「通过 Wormhole 临时分享」", "将下载链接发送给接收方"},
				Privacy:       "仅在主动触发动作时上传加密内容。解密密钥在链接片段中，任何持有完整链接的人都可以下载并解密。",
				ZeroConfig:    true,
				Repository:    "https://github.com/UniClipboard/unic-plugin-wormhole",
				Ref:           "6b4fd2e7efae996539e1f00522003b312088b58d",
				BuildFallback: true,
				Capabilities:  []string{"action"},
			},
			{
				ID:            "unic.importer",
				Name:          "Maccy History Importer",
				Icon:          "folder",
				Author:        "UniClipboard Official",
				Official:      true,
				Category:      "import",
				Platforms:     []string{"darwin"},
				Version:       "0.1.0",
				Summary:       "Import supported Maccy SwiftData clipboard history into local UniClipboard history.",
				Description:   "Select a Maccy Storage.sqlite file, review the metadata preview, then import records into local history. Unknown source schemas are rejected before import.",
				Highlights:    []string{"Runs only when you start an import", "Preserves source times and pinned favorites", "Can copy currently readable file references"},
				HowTo:         []string{"Install the importer", "Open Settings > Storage & Backup > Import history and select a Maccy Storage.sqlite file", "Review the preview and retention choice, then confirm the import"},
				Privacy:       "Reads the selected local Maccy store only after you start an import. Imported records do not enter the system clipboard or sync.",
				ZeroConfig:    true,
				Repository:    "https://github.com/UniClipboard/unic-plugin-importer",
				Ref:           "7302a1fb4c8fa1542ed01cf12ff91e2ee015a8c5",
				BuildFallback: true,
				Capabilities:  []string{"history_importer"},
			},
		},
	}
	for i := range cat.Plugins {
		cat.Plugins[i].I18N = bundledMarketplaceI18N[cat.Plugins[i].ID]
	}
	return cat
}

func marketplaceRegistryURLs(mirrorURL string) ([]string, bool) {
	if raw, ok := os.LookupEnv("UNIC_PLUGIN_REGISTRY_URL"); ok {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.EqualFold(trimmed, "off") || strings.EqualFold(trimmed, "none") {
			return nil, true
		}
		return []string{trimmed}, false
	}
	if mirror, err := resolveMirrorURL(mirrorURL); err == nil && mirror != nil {
		return []string{mirror.String() + "/registry.json", DefaultMarketplaceURL}, false
	}
	return []string{DefaultMarketplaceURL}, false
}

func marketplaceCachePath(root string) string {
	if root == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(root), marketplaceCacheFile)
}

// FetchMarketplace loads the online plugin registry with disk cache and bundled
// fallback. Network or validation failures never fail the UI; they fall back to
// cache or bundled official plugins and attach a human-readable warning.
func FetchMarketplace(ctx context.Context, root string, refresh bool) api.PluginMarketplace {
	return FetchMarketplaceWithMirror(ctx, root, refresh, "")
}

// FetchMarketplaceWithMirror loads the online plugin registry, preferring an
// optional configured mirror (or UNIC_PLUGIN_MIRROR_URL) before falling back
// to GitHub, disk cache, and finally the bundled official catalog.
func FetchMarketplaceWithMirror(ctx context.Context, root string, refresh bool, mirrorURL string) api.PluginMarketplace {
	bundled := BundledMarketplace()
	regURLs, offline := marketplaceRegistryURLs(mirrorURL)
	if offline {
		return bundled
	}

	cachePath := marketplaceCachePath(root)
	var cached *marketplaceCacheRecord
	if cachePath != "" {
		if rec, err := readMarketplaceCache(cachePath); err == nil {
			cached = &rec
			if !refresh && time.Since(rec.FetchedAt) < marketplaceCacheTTL {
				out := withBundledOfficial(rec.Catalog, bundled)
				out.Source = "cache"
				out.Warning = ""
				return out
			}
		}
	}

	var remote api.PluginMarketplace
	var err error
	for _, regURL := range regURLs {
		remote, err = fetchRemoteMarketplace(ctx, regURL)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err == nil {
		remote.Source = "remote"
		remote.Warning = ""
		if cachePath != "" {
			_ = writeMarketplaceCache(cachePath, marketplaceCacheRecord{FetchedAt: time.Now().UTC(), Catalog: remote})
		}
		return withBundledOfficial(remote, bundled)
	}

	if cached != nil {
		out := withBundledOfficial(cached.Catalog, bundled)
		out.Source = "cache"
		out.Warning = "未能连接在线插件市场，当前展示上次缓存目录。"
		return out
	}

	bundled.Warning = "未能连接在线插件市场，当前展示内置官方推荐目录。"
	return bundled
}

// withBundledOfficial keeps the built-in official catalog as a minimum.
// A remote or cached entry with the same ID takes precedence.
func withBundledOfficial(cat, bundled api.PluginMarketplace) api.PluginMarketplace {
	seen := make(map[string]bool, len(cat.Plugins))
	for _, entry := range cat.Plugins {
		seen[entry.ID] = true
	}
	for _, entry := range bundled.Plugins {
		if !entry.Official || seen[entry.ID] || len(cat.Plugins) >= marketplaceMaxItems {
			continue
		}
		cat.Plugins = append(cat.Plugins, entry)
		seen[entry.ID] = true
	}
	return cat
}

func fetchRemoteMarketplace(ctx context.Context, rawURL string) (api.PluginMarketplace, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.User != nil {
		return api.PluginMarketplace{}, errors.New("invalid marketplace registry URL")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return api.PluginMarketplace{}, errors.New("marketplace registry URL must use https")
	}
	reqCtx, cancel := context.WithTimeout(ctx, marketplaceFetchTime)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return api.PluginMarketplace{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "unic-desktop/plugin-marketplace")
	client := &http.Client{
		Timeout: marketplaceFetchTime,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 || next.URL.User != nil {
				return errors.New("unexpected marketplace redirect")
			}
			if next.URL.Scheme != "https" && (next.URL.Scheme != "http" || !isLoopbackHost(next.URL.Hostname())) {
				return errors.New("marketplace redirect must use https")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return api.PluginMarketplace{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return api.PluginMarketplace{}, errors.New("marketplace registry unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, marketplaceMaxBytes+1))
	if err != nil || len(body) > marketplaceMaxBytes {
		return api.PluginMarketplace{}, errors.New("marketplace registry exceeds size limit")
	}
	return parseMarketplaceJSON(body)
}

func parseMarketplaceJSON(raw []byte) (api.PluginMarketplace, error) {
	var wire struct {
		api.PluginMarketplace
		Plugins []struct {
			api.MarketplaceEntry
			IconPNG json.RawMessage `json:"icon_png"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return api.PluginMarketplace{}, errors.New("invalid marketplace registry JSON")
	}
	if len(wire.Plugins) > marketplaceMaxItems {
		return api.PluginMarketplace{}, errors.New("unsupported marketplace registry version or size")
	}
	cat := wire.PluginMarketplace
	if wire.Plugins != nil {
		cat.Plugins = make([]api.MarketplaceEntry, len(wire.Plugins))
	}
	for i, entry := range wire.Plugins {
		cat.Plugins[i] = entry.MarketplaceEntry
	}
	if err := validateMarketplace(cat); err != nil {
		return api.PluginMarketplace{}, err
	}
	for i, entry := range wire.Plugins {
		var encoded string
		if json.Unmarshal(entry.IconPNG, &encoded) == nil && len(encoded) <= base64.StdEncoding.EncodedLen(maxIconPNGBytes) {
			if data, err := base64.StdEncoding.DecodeString(encoded); err == nil && validIconPNG(data) {
				cat.Plugins[i].IconPNG = data
			}
		}
	}
	return cat, nil
}

func validateMarketplace(cat api.PluginMarketplace) error {
	if cat.Version != 1 || len(cat.Plugins) > marketplaceMaxItems {
		return errors.New("unsupported marketplace registry version or size")
	}
	seen := make(map[string]bool, len(cat.Plugins))
	for _, p := range cat.Plugins {
		if !ValidID(p.ID) || seen[p.ID] {
			return errors.New("invalid or duplicate marketplace plugin ID")
		}
		seen[p.ID] = true
		if !validText(p.Name, 1, 80) || !validText(p.Author, 1, 80) || !validText(p.Version, 1, 64) || !validText(p.Summary, 1, 240) {
			return errors.New("invalid marketplace plugin metadata")
		}
		if !validIcon(p.Icon) {
			return errors.New("invalid marketplace plugin icon")
		}
		if p.Description != "" && !validText(p.Description, 1, 2000) {
			return errors.New("invalid marketplace plugin description")
		}
		if p.Privacy != "" && !validText(p.Privacy, 1, 500) {
			return errors.New("invalid marketplace plugin privacy note")
		}
		if !slices.Contains(validMarketplaceCategories, p.Category) {
			return errors.New("invalid marketplace plugin category")
		}
		if len(p.Platforms) > 3 {
			return errors.New("invalid marketplace plugin platforms")
		}
		platforms := make(map[string]bool, len(p.Platforms))
		for _, platform := range p.Platforms {
			if !slices.Contains([]string{"darwin", "windows", "linux"}, platform) || platforms[platform] {
				return errors.New("invalid marketplace plugin platforms")
			}
			platforms[platform] = true
		}
		if _, err := openGitHub(p.Repository); err != nil {
			return errors.New("invalid marketplace plugin repository")
		}
		if p.Path != "" && !localPath(p.Path) {
			return errors.New("invalid marketplace plugin path")
		}
		if len(p.Highlights) > 8 || len(p.HowTo) > 8 {
			return errors.New("too many marketplace plugin details")
		}
		for _, h := range p.Highlights {
			if !validText(h, 1, 120) {
				return errors.New("invalid marketplace plugin highlight")
			}
		}
		for _, step := range p.HowTo {
			if !validText(step, 1, 240) {
				return errors.New("invalid marketplace plugin step")
			}
		}
		if len(p.I18N) > settings.MaxLanguages {
			return errors.New("too many marketplace languages")
		}
		languages := make(map[string]bool, len(p.I18N))
		for language, text := range p.I18N {
			key := strings.ToLower(language)
			if !settings.ValidLanguage(language) || languages[key] {
				return errors.New("invalid or duplicate marketplace language")
			}
			languages[key] = true
			if !validMarketplaceText(text, p) {
				return errors.New("invalid marketplace translation")
			}
		}
	}
	return nil
}

func validMarketplaceText(text api.MarketplaceText, base api.MarketplaceEntry) bool {
	for _, field := range []struct {
		value string
		limit int
	}{
		{text.Name, 80}, {text.Author, 80}, {text.Summary, 240},
		{text.Description, 2000}, {text.Privacy, 500},
	} {
		if field.value != "" && !validText(field.value, 1, field.limit) {
			return false
		}
	}
	if len(text.Highlights) > 0 && len(text.Highlights) != len(base.Highlights) ||
		len(text.HowTo) > 0 && len(text.HowTo) != len(base.HowTo) {
		return false
	}
	for _, highlight := range text.Highlights {
		if !validText(highlight, 1, 120) {
			return false
		}
	}
	for _, step := range text.HowTo {
		if !validText(step, 1, 240) {
			return false
		}
	}
	return true
}

func validText(s string, minLen, maxLen int) bool {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < minLen || len(trimmed) > maxLen {
		return false
	}
	return !strings.ContainsFunc(trimmed, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n'
	})
}

func readMarketplaceCache(path string) (marketplaceCacheRecord, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > marketplaceMaxBytes+4096 {
		return marketplaceCacheRecord{}, errors.New("marketplace cache unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return marketplaceCacheRecord{}, err
	}
	var wire struct {
		FetchedAt time.Time       `json:"fetched_at"`
		Catalog   json.RawMessage `json:"catalog"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return marketplaceCacheRecord{}, err
	}
	catalog, err := parseMarketplaceJSON(wire.Catalog)
	if err != nil {
		return marketplaceCacheRecord{}, err
	}
	return marketplaceCacheRecord{FetchedAt: wire.FetchedAt, Catalog: catalog}, nil
}

func writeMarketplaceCache(path string, rec marketplaceCacheRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil || len(raw) > marketplaceMaxBytes+4096 {
		return errors.New("marketplace cache too large")
	}
	return atomicWrite(filepath.Dir(path), filepath.Base(path), raw)
}
