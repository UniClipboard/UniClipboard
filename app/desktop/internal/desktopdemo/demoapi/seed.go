package demoapi

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"html"
	"mime"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/preview"
	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

const localID = "demo-local"

type part struct {
	name string
	data []byte
}

type record struct {
	item    api.HistoryItem
	parts   []part
	preview string
}

func (s *Server) seed(data preview.Desktop, quickMode string) {
	cfg := config.Default()
	cfg.DeviceName = data.DeviceName
	cfg.Desktop.ColorMode = data.Theme
	cfg.Desktop.Language = "zh-CN"
	cfg.Sync.Relay.Enabled = true
	cfg.Desktop.TagColors, cfg.Desktop.TagSidebar = map[string]string{}, map[string]bool{}
	for _, tag := range data.Tags {
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(tag.ID)))
		if tag.Color != "" {
			cfg.Desktop.TagColors[key] = string(tag.Color)
		}
		cfg.Desktop.TagSidebar[key] = tag.Sidebar
		s.seedTags = append(s.seedTags, tag.ID)
	}
	s.cfg = config.State{CacheScope: "default_directory_only", Revision: "seed", Config: cfg}
	s.status = api.Status{ID: localID, Name: data.DeviceName}
	s.seedDevices(data)
	switch quickMode {
	case "empty":
		// Keep the service available with zero history items.
	case "history", "disconnected":
		s.seedQuickHistory(data)
	default:
		s.seedHistory(data.Entries)
	}
	s.traces = data.AuditTraces
	s.seedPlugins()
	s.seedSettings()
}

func (s *Server) seedHistory(entries []preview.Entry) {
	seen := map[string]bool{}
	for i, entry := range entries {
		if entry.ID == "" || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		s.history = append(s.history, s.seedRecord(entry, i))
	}
	slices.SortStableFunc(s.history, func(a, b record) int { return cmp.Compare(b.item.CreatedAt, a.item.CreatedAt) })
}

func (s *Server) seedQuickHistory(data preview.Desktop) {
	seen := map[string]bool{}
	for i, row := range data.Quick.Entries {
		if row.ID == "" || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		s.history = append(s.history, s.quickRecord(data.Devices, row, i))
	}
}

func (s *Server) quickRecord(devices []preview.Device, row preview.QuickEntry, index int) record {
	kind := map[string]desktopkit.ContentKind{
		"代码": desktopkit.KindCode, "图片": desktopkit.KindImage, "文件": desktopkit.KindFile,
	}[row.Kind]
	tag := map[string]string{"代码": plugin.TagText, "图片": plugin.TagImage, "文件": plugin.TagFiles}[row.Kind]
	tags := append(slices.Clone(row.Tags), cmp.Or(tag, plugin.TagText))
	if row.Kind == "链接" && !slices.Contains(tags, plugin.TagLink) {
		tags = append(tags, plugin.TagLink)
	}
	source := "local"
	for _, device := range devices {
		if row.Source == device.Name || row.Source == device.ID {
			source = device.ID
			break
		}
	}
	rec := s.seedRecord(preview.Entry{
		ID: row.ID, Title: row.Title, Text: row.Text, Kind: kind, Source: source, Pinned: row.Favorite, Tags: tags,
	}, index)
	if row.Kind == "富文本" {
		rec.addPart("representation", "text/html", "", []byte("<p>"+html.EscapeString(rec.preview)+"</p>"))
	}
	for i := range rec.item.Parts {
		rec.item.Parts[i].Available = !row.Lost
	}
	return rec
}

var dateLabel = regexp.MustCompile(`^(今天|昨天|前天|\d+ 天前) (\d{2}):(\d{2})$`)

func fixtureDate(now time.Time, label string, index int) int64 {
	m := dateLabel.FindStringSubmatch(label)
	if m == nil {
		return now.Add(-time.Duration(index) * time.Minute).UnixMilli()
	}
	days := map[string]int{"今天": 0, "昨天": 1, "前天": 2}[m[1]]
	if value, ok := strings.CutSuffix(m[1], " 天前"); ok {
		days, _ = strconv.Atoi(value)
	}
	hour, _ := strconv.Atoi(m[2])
	minute, _ := strconv.Atoi(m[3])
	return time.Date(now.Year(), now.Month(), now.Day()-days, hour, minute, 0, 0, now.Location()).UnixMilli()
}

func (s *Server) seedRecord(entry preview.Entry, index int) record {
	at := fixtureDate(s.started, entry.Date, index)
	r := record{
		item: api.HistoryItem{
			ID: entry.ID, Revision: 1, CreatedAt: at, UpdatedAt: at,
			Kind: "text", Origin: "local_system", Tags: slices.Clone(entry.Tags), SyncState: "not_requested",
		},
		preview: cmp.Or(entry.Text, entry.Title),
	}
	if entry.Source != "" && entry.Source != "local" && entry.Source != localID {
		r.item.Origin, r.item.DeviceID = "remote_device", entry.Source
		if peer := s.peer(entry.Source); peer != nil {
			r.item.DeviceName = peer.Name
		}
	}
	if entry.Pinned && !slices.Contains(r.item.Tags, plugin.TagFavorite) {
		r.item.Tags = append(r.item.Tags, plugin.TagFavorite)
	}
	if entry.SourceAppID != "" {
		r.item.SourceApplication = &sourceapp.Application{
			Platform: "darwin", Identifier: entry.SourceAppID, Name: entry.SourceAppName,
			Attribution: "source_marker", IconPNG: fixtures.AppIconPNG(entry.SourceAppIcon),
		}
	}
	switch entry.Kind {
	case desktopkit.KindImage:
		r.item.Kind = "image"
		r.addPart("representation", "image/png", "", fixtures.ImagePNG())
	case desktopkit.KindFile:
		r.item.Kind = "files"
		for name := range strings.SplitSeq(r.preview, "\n") {
			name = filepath.Base(strings.TrimSpace(name))
			if name == "." || name == "" {
				continue
			}
			r.addPart("file", cmp.Or(mime.TypeByExtension(filepath.Ext(name)), "application/octet-stream"), name, []byte("Synthetic preview file\n"))
		}
	default:
		r.addPart("representation", "text/plain", "", []byte(r.preview))
	}
	return r
}

func (r *record) addPart(kind, contentType, name string, data []byte) {
	size := int64(len(data))
	r.item.TotalBytes += size
	r.item.Parts = append(r.item.Parts, api.HistoryPart{Kind: kind, MIME: contentType, Size: size, Available: true})
	r.parts = append(r.parts, part{name: name, data: data})
}

func (s *Server) seedDevices(data preview.Desktop) {
	for _, d := range data.Devices {
		if d.ID == "local" {
			continue
		}
		p := api.PeerStatus{
			ID: d.ID, Name: d.Name, UserName: d.UserName, ReportedName: cmp.Or(d.ReportedName, d.Name),
			Fingerprint: d.Fingerprint, DeviceInfo: d.DeviceInfo, Connected: d.Online, Revision: 1,
			LastSeen: s.started.Add(-2 * time.Minute).Unix(),
		}
		for _, binding := range d.Bindings {
			p.Bindings = append(p.Bindings, engine.DeviceBinding{
				ID: binding.ID, InstanceID: binding.InstanceID, State: binding.State, SyncEnabled: binding.SyncEnabled, Policy: engine.DefaultBindingSyncPolicy(),
				Connection: engine.Connection(binding.Connection), ConnectionPath: binding.ConnectionPath,
				LatencyMs: binding.LatencyMs, LastError: binding.LastError, Revision: 1,
				LastActiveMs: p.LastSeen * 1000, LastCheckedMs: s.started.UnixMilli(),
			})
		}
		s.status.Peers = append(s.status.Peers, p)
	}
	for _, ch := range data.Channels {
		s.status.Peers = append(s.status.Peers, api.PeerStatus{
			ID: ch.ID, Name: ch.Name, Kind: "external", BackendID: ch.BackendID,
			Enabled: ch.Enabled, AutoApply: ch.AutoApply, RemoteRevocation: ch.RemoteRevocation,
			Revision: 1, LastError: ch.LastError, LastSeen: s.started.Unix(),
		})
	}
	for _, d := range data.Pending {
		p := api.PendingPeer{ID: d.ID, Name: d.Name, ByCode: d.ByCode, Fingerprint: d.Fingerprint, Time: s.started.Unix(), Revision: 1}
		for _, path := range d.Paths {
			p.Paths = append(p.Paths, engine.DeviceBinding{ID: path.ID, InstanceID: path.InstanceID, State: path.State, Revision: 1})
			p.Bindings = append(p.Bindings, api.BindingApproval{ID: path.ID, Revision: 1})
		}
		s.status.Pending = append(s.status.Pending, p)
	}
	for _, c := range data.Candidates {
		s.candidates = append(s.candidates, api.Candidate{ID: c.ID, BackendID: c.BackendID, Name: c.Name, IntroducedBy: []string{c.Introducer}, LastSeen: s.started.Unix()})
	}
	for _, b := range data.SyncChannels {
		s.backends = append(s.backends, api.SyncBackendInfo{
			ID: b.ID, ImplementationID: b.ImplementationID, TransportKind: b.TransportKind,
			State: b.State, Pairing: b.Pairing, ExternalChannels: b.ExternalChannels,
		})
	}
}
