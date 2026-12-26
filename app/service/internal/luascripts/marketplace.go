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
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/mod/semver"

	"github.com/uniclipboard/unic/internal/downloadproxy"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin/settings"
)

const (
	// DefaultMarketplaceURL is the static JSON plugin registry hosted on GitHub.
	// Override with UNIC_PLUGIN_REGISTRY_URL (or "off" for offline/bundled mode).
	defaultV2URL          = "https://raw.githubusercontent.com/UniClipboard/unic-plugins/main/registry-v2.json"
	DefaultMarketplaceURL = "https://raw.githubusercontent.com/UniClipboard/unic-plugins/main/registry.json"

	marketplaceCacheFile = "marketplace-cache.json"
	marketplaceCacheTTL  = 15 * time.Minute
	marketplaceMaxBytes  = 512 << 10
	marketplaceMaxItems  = 256
)

var validMarketplaceCategories = []string{"share", "text", "organize", "sync"}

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
		return []string{mirror.String() + "/registry-v2.json", defaultV2URL, mirror.String() + "/registry.json", DefaultMarketplaceURL}, false
	}
	return []string{defaultV2URL, DefaultMarketplaceURL}, false
}

func marketplaceCachePath(root string) string {
	if root == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(root), marketplaceCacheFile)
}

// CachedMarketplace reads the validated persistent disk cache without making
// any network requests, regardless of cache age. In offline mode it returns
// the bundled official catalog. When no valid cache exists on disk it returns
// ok=false so callers can show a loading state and fetch remotely.
func CachedMarketplace(root, mirrorURL string) (api.PluginMarketplace, bool) {
	if _, offline := marketplaceRegistryURLs(mirrorURL); offline {
		return BundledMarketplace(), true
	}
	cachePath := marketplaceCachePath(root)
	if cachePath == "" {
		return api.PluginMarketplace{Source: "cache"}, false
	}
	rec, err := readMarketplaceCache(cachePath)
	if err != nil {
		return api.PluginMarketplace{Source: "cache"}, false
	}
	out := rec.Catalog
	out.Source = "cache"
	out.Warning = ""
	return out, true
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
	return FetchCatalog(ctx, root, refresh, mirrorURL, "")
}

// FetchCatalog applies the profile route to every remote catalog attempt.
func FetchCatalog(ctx context.Context, root string, refresh bool, mirrorURL, proxy string) api.PluginMarketplace {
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
				out := rec.Catalog
				out.Source = "cache"
				out.Warning = ""
				return out
			}
		}
	}

	var remote api.PluginMarketplace
	transport, closeIdle, err := downloadproxy.Open(proxy)
	if err == nil {
		defer closeIdle()
		for _, regURL := range regURLs {
			remote, err = fetchRemoteMarketplace(ctx, regURL, transport)
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	if err == nil {
		remote.Source = "remote"
		remote.Warning = ""
		if cachePath != "" {
			_ = writeMarketplaceCache(cachePath, marketplaceCacheRecord{FetchedAt: time.Now().UTC(), Catalog: remote})
		}
		return remote
	}

	if cached != nil {
		out := cached.Catalog
		out.Source = "cache"
		out.Warning = "未能连接在线插件市场，当前展示上次缓存目录。"
		return out
	}

	bundled.Warning = "未能连接在线插件市场，当前展示内置官方推荐目录。"
	return bundled
}

func fetchRemoteMarketplace(ctx context.Context, rawURL string, transport http.RoundTripper) (api.PluginMarketplace, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.User != nil {
		return api.PluginMarketplace{}, errors.New("invalid marketplace registry URL")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return api.PluginMarketplace{}, errors.New("marketplace registry URL must use https")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return api.PluginMarketplace{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "unic-desktop/plugin-marketplace")
	client := &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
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

func decodeMinimum(raw json.RawMessage, dst *string) bool {
	return raw == nil || json.Unmarshal(raw, dst) == nil && validVersion(*dst)
}

func parseMarketplaceJSON(raw []byte) (api.PluginMarketplace, error) {
	var wire struct {
		api.PluginMarketplace
		Plugins []struct {
			api.MarketplaceEntry
			MinService json.RawMessage `json:"min_service_version"`
			MinDesktop json.RawMessage `json:"min_desktop_version"`
			IconPNG    json.RawMessage `json:"icon_png"`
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
		p := entry.MarketplaceEntry
		if !decodeMinimum(entry.MinService, &p.MinServiceVersion) || !decodeMinimum(entry.MinDesktop, &p.MinDesktopVersion) {
			return api.PluginMarketplace{}, errors.New("invalid marketplace host requirements")
		}
		p.Incompatible, p.LatestVersion, p.LatestRequirements, p.LatestIncompatible = "", "", nil, ""
		p.HostRequirements = requirements(p.HostRequirements, p.Repository, p.Ref)
		cat.Plugins[i] = p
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
	if (cat.Version != 1 && cat.Version != 2) || len(cat.Plugins) > marketplaceMaxItems {
		return errors.New("unsupported marketplace registry version or size")
	}
	seen := make(map[string]bool, len(cat.Plugins))
	for _, p := range cat.Plugins {
		key := p.ID
		if cat.Version == 2 {
			if !validVersion(p.Version) || !commitPattern.MatchString(p.Ref) || len(p.Platforms) > 64 {
				return errors.New("invalid marketplace release")
			}
			if slices.Contains(p.Platforms, "any") && (len(p.Platforms) != 1 || p.Assets != nil) {
				return errors.New("portable marketplace releases cannot declare native platforms or assets")
			}
			if p.Assets != nil && (len(p.Assets) == 0 || len(p.Assets) > 64) {
				return errors.New("invalid marketplace assets")
			}
			for platform, asset := range p.Assets {
				if !slices.Contains(p.Platforms, platform) || platform == "any" || len(asset.RuntimeLibraries) > 64 || len(asset.MinimumOS) > 64 || (asset.MinimumOS != "" && !versionAtLeast(asset.MinimumOS, asset.MinimumOS)) {
					return errors.New("invalid marketplace asset requirements")
				}
			}
			key += "@" + semver.Canonical("v"+p.Version)
		}
		if !ValidID(p.ID) || seen[key] {
			return errors.New("invalid or duplicate marketplace plugin ID")
		}
		seen[key] = true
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
	raw, err := json.Marshal(rec)
	if err != nil || len(raw) > marketplaceMaxBytes+4096 {
		return errors.New("marketplace cache too large")
	}
	return atomicWrite(filepath.Dir(path), filepath.Base(path), raw)
}

func platformAvailable(p api.MarketplaceEntry, version func() string) bool {
	if slices.Contains(p.Platforms, "any") {
		return true
	}
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if p.Assets == nil {
		return slices.Contains(p.Platforms, platform)
	}
	a, ok := p.Assets[platform]
	return ok && artifactCompatible(a.MinimumOS, a.RuntimeLibraries, version)
}

// SelectMarketplace evaluates the full cached catalog against this generation.
// Keep a blocked row when no release is usable so the user can see why.
func (h HostVersions) SelectMarketplace(ctx context.Context, cat api.PluginMarketplace) api.PluginMarketplace {
	cat.ServiceVersion, cat.DesktopVersion = h.Service, h.Desktop
	if cat.Version == 1 {
		for i, p := range cat.Plugins {
			if err := h.Check(p.HostRequirements); err != nil {
				cat.Plugins[i].Incompatible = err.Error()
			} else if !supportedCapabilities(p.Capabilities, true) {
				cat.Plugins[i].Incompatible = "unsupported capability"
			}
		}
		return cat
	}
	byID := make(map[string]int)
	selected := cat.Plugins[:0]
	latest := make(map[string]api.MarketplaceEntry)
	osVersion := systemVersion(ctx)
	for _, p := range cat.Plugins {
		if err := h.Check(p.HostRequirements); err != nil {
			p.Incompatible = err.Error()
		} else if !supportedCapabilities(p.Capabilities, true) {
			p.Incompatible = "unsupported capability"
		} else if !platformAvailable(p, osVersion) {
			p.Incompatible = "no matching platform asset"
		}
		i, exists := byID[p.ID]
		if !exists {
			byID[p.ID] = len(selected)
			selected = append(selected, p)
			latest[p.ID] = p
			continue
		}
		if semver.Compare("v"+p.Version, "v"+latest[p.ID].Version) > 0 {
			latest[p.ID] = p
		}
		old := selected[i]
		better := semver.Compare("v"+p.Version, "v"+old.Version) > 0
		if (old.Incompatible == "") != (p.Incompatible == "") {
			better = p.Incompatible == ""
		}
		if better {
			selected[i] = p
		}
	}
	for i, p := range selected {
		if top := latest[p.ID]; top.Version != p.Version {
			selected[i].LatestVersion = top.Version
			selected[i].LatestIncompatible = top.Incompatible
			selected[i].LatestRequirements = &top.HostRequirements
		}
	}
	cat.Plugins = selected
	return cat
}
