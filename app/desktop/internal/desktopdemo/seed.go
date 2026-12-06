package desktopdemo

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/preview"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/plugin"
)

// SeedDocument is the JSON schema emitted by tools/uipreview/seed.mjs.
type SeedDocument struct {
	DeviceName   string                    `json:"deviceName"`
	Selected     string                    `json:"selected"`
	Layout       string                    `json:"layout"`
	Entries      []SeedEntry               `json:"entries"`
	Tags         []SeedTag                 `json:"tags"`
	Devices      []SeedDevice              `json:"devices"`
	SyncChannels []preview.SyncChannel     `json:"syncChannels"`
	Channels     []preview.ExternalChannel `json:"channels"`
	Pending      []preview.PendingDevice   `json:"pending"`
	Candidates   []preview.DeviceCandidate `json:"candidates"`
	QuickEntries []preview.QuickEntry      `json:"quickEntries"`
}

// SeedEntry describes a synthetic clipboard history row in JSON.
type SeedEntry struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Text          string   `json:"text"`
	Source        string   `json:"source"`
	Date          string   `json:"date"`
	Size          string   `json:"size"`
	SourceAppName string   `json:"sourceAppName"`
	SourceAppID   string   `json:"sourceAppId"`
	SourceAppIcon string   `json:"sourceAppIcon"`
	Kind          string   `json:"kind"`
	Tags          []string `json:"tags"`
	Pinned        bool     `json:"pinned"`
}

// SeedTag describes a sidebar or custom tag in JSON.
type SeedTag struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Sidebar bool   `json:"sidebar"`
}

// SeedDevice describes a peer device row in JSON.
type SeedDevice struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	UserName     string                  `json:"userName"`
	ReportedName string                  `json:"reportedName"`
	DeviceID     string                  `json:"deviceId"`
	Icon         string                  `json:"icon"`
	Kind         string                  `json:"kind"`
	OS           string                  `json:"os"`
	Online       bool                    `json:"online"`
	LastSeen     string                  `json:"lastSeen"`
	Fingerprint  string                  `json:"fingerprint"`
	Bindings     []preview.DeviceBinding `json:"bindings"`
}

// LoadDesktopSeed loads a JSON seed file and overlays it onto the default desktop fixture.
func LoadDesktopSeed(path, page, theme string) (preview.Desktop, error) {
	base := fixtures.Desktop(page, theme)
	if path == "" {
		return base, nil
	}
	doc, err := readSeedDocument(path)
	if err != nil {
		return preview.Desktop{}, err
	}
	applyDesktopSeed(&base, doc)
	return base, nil
}

// LoadQuickSeed loads a JSON seed file and overlays it onto the default quick-panel fixture.
func LoadQuickSeed(path, theme, mode string) (preview.Quick, error) {
	base := fixtures.Quick(theme, mode)
	if path == "" {
		return base, nil
	}
	doc, err := readSeedDocument(path)
	if err != nil {
		return preview.Quick{}, err
	}
	if len(doc.QuickEntries) > 0 {
		base.Entries = slices.Clone(doc.QuickEntries)
	}
	return base, nil
}

func readSeedDocument(path string) (SeedDocument, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return SeedDocument{}, fmt.Errorf("read seed %s: %w", path, err)
	}
	var doc SeedDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return SeedDocument{}, fmt.Errorf("parse seed %s: %w", path, err)
	}
	return doc, nil
}

func applyDesktopSeed(d *preview.Desktop, doc SeedDocument) {
	if doc.DeviceName != "" {
		d.DeviceName = doc.DeviceName
	}
	if doc.Layout != "" {
		d.Layout = doc.Layout
	}
	if len(doc.Entries) > 0 {
		entries := make([]preview.Entry, 0, len(doc.Entries))
		for _, item := range doc.Entries {
			kind := parseContentKind(item.Kind)
			tags := slices.Clone(item.Tags)
			kindTag := contentKindTag(kind)
			if !slices.Contains(tags, kindTag) {
				tags = append(tags, kindTag)
			}
			entry := preview.Entry{
				ID:            item.ID,
				Title:         item.Title,
				Text:          item.Text,
				Source:        item.Source,
				Date:          item.Date,
				Size:          item.Size,
				SourceAppName: item.SourceAppName,
				SourceAppID:   item.SourceAppID,
				Kind:          kind,
				Tags:          tags,
				Pinned:        item.Pinned,
			}
			if item.SourceAppIcon != "" {
				entry.SourceAppIcon = fixtures.AppIcon(item.SourceAppIcon)
			}
			entries = append(entries, entry)
		}
		d.Entries = entries
		if doc.Selected != "" {
			d.Selected = doc.Selected
		} else if len(entries) > 0 {
			d.Selected = entries[0].ID
		}
	}
	if len(doc.Tags) > 0 {
		tags := make([]preview.Tag, 0, len(doc.Tags))
		for _, t := range doc.Tags {
			tags = append(tags, preview.Tag{
				ID:      t.ID,
				Name:    t.Name,
				Color:   desktopkit.TagColor(t.Color),
				Sidebar: t.Sidebar,
			})
		}
		d.Tags = tags
	}
	if len(doc.Devices) > 0 {
		devices := make([]preview.Device, 0, len(doc.Devices))
		for _, dev := range doc.Devices {
			devices = append(devices, preview.Device{
				ID:           dev.ID,
				Name:         dev.Name,
				UserName:     dev.UserName,
				ReportedName: dev.ReportedName,
				DeviceID:     dev.DeviceID,
				Icon:         parseDeviceIcon(dev.Icon),
				DeviceInfo:   parseDeviceInfo(dev.Kind, dev.OS),
				Online:       dev.Online,
				LastSeen:     dev.LastSeen,
				Fingerprint:  dev.Fingerprint,
				Bindings:     slices.Clone(dev.Bindings),
			})
		}
		d.Devices = devices
	}
	if len(doc.SyncChannels) > 0 {
		d.SyncChannels = slices.Clone(doc.SyncChannels)
	}
	if len(doc.Channels) > 0 {
		d.Channels = slices.Clone(doc.Channels)
	}
	if len(doc.Pending) > 0 {
		d.Pending = slices.Clone(doc.Pending)
	}
	if len(doc.Candidates) > 0 {
		d.Candidates = slices.Clone(doc.Candidates)
	}
	if len(doc.QuickEntries) > 0 {
		d.Quick.Entries = slices.Clone(doc.QuickEntries)
	}
}

func parseContentKind(raw string) desktopkit.ContentKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "code":
		return desktopkit.KindCode
	case "image":
		return desktopkit.KindImage
	case "file", "files":
		return desktopkit.KindFile
	default:
		return desktopkit.KindText
	}
}

func contentKindTag(kind desktopkit.ContentKind) string {
	switch kind {
	case desktopkit.KindImage:
		return plugin.TagImage
	case desktopkit.KindFile:
		return plugin.TagFiles
	default:
		return plugin.TagText
	}
}

func parseDeviceIcon(raw string) desktopkit.IconName {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "phone":
		return desktopkit.IconPhone
	default:
		return desktopkit.IconDesktop
	}
}

func parseDeviceInfo(kindRaw, osRaw string) *engine.DeviceInfo {
	kind := engine.DeviceKindComputer
	switch strings.ToLower(strings.TrimSpace(kindRaw)) {
	case "phone":
		kind = engine.DeviceKindPhone
	case "unknown":
		kind = engine.DeviceKindUnknown
	}
	devOS := engine.DeviceOSUnknown
	switch strings.ToLower(strings.TrimSpace(osRaw)) {
	case "macos", "darwin":
		devOS = engine.DeviceOSMacOS
	case "windows":
		devOS = engine.DeviceOSWindows
	case "linux":
		devOS = engine.DeviceOSLinux
	case "android":
		devOS = engine.DeviceOSAndroid
	case "ios":
		devOS = engine.DeviceOSiOS
	}
	return &engine.DeviceInfo{Kind: kind, OS: devOS}
}
