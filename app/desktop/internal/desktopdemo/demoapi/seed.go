package demoapi

import (
	"bytes"
	"cmp"
	"html"
	"image/jpeg"
	"image/png"
	"mime"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

type part struct {
	name string
	data []byte
}

type record struct {
	item    api.HistoryItem
	parts   []part
	preview string
	title   string
}

func (s *Server) seed(data fixtures.Data, quickMode string) {
	s.seedTags = data.Tags
	s.imagePNG = data.ImagePNG
	if len(s.imagePNG) == 0 {
		s.imagePNG = fixtures.ImagePNG()
	}
	s.cfg = config.State{CacheScope: "default_directory_only", Revision: "seed", Config: data.Config}
	s.status, s.candidates, s.backends = data.Status, data.Candidates, data.Backends
	switch quickMode {
	case "empty":
		// Keep the service available with zero history items.
	case "history", "disconnected":
		s.seedQuickHistory(data)
	default:
		s.seedHistory(data.Entries)
		s.seedOperations()
	}
	s.traces = data.AuditTraces
	s.seedPlugins()
	s.seedSettings()
}

func (s *Server) seedHistory(entries []fixtures.EntrySeed) {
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

func (s *Server) seedQuickHistory(data fixtures.Data) {
	seen := map[string]bool{}
	for i, row := range data.QuickEntries {
		if row.ID == "" || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		s.history = append(s.history, s.quickRecord(row, i))
	}
}

func (s *Server) quickRecord(row fixtures.QuickEntrySeed, index int) record {
	kind := map[string]string{"代码": "code", "图片": "image", "文件": "file", "文件夹": "directory"}[row.Kind]
	tags := slices.Clone(row.Tags)
	if row.Kind == "链接" && !slices.Contains(tags, plugin.TagLink) {
		tags = append(tags, plugin.TagLink)
	}
	source := "local"
	for _, device := range s.status.Peers {
		if row.Source == device.Name || row.Source == device.ID {
			source = device.ID
			break
		}
	}
	rec := s.seedRecord(fixtures.EntrySeed{
		ID: row.ID, Title: row.Title, Text: row.Text, Kind: kind, Source: source,
		SourceAppName: row.SourceAppName, SourceAppID: row.SourceAppID, SourceAppIcon: row.SourceAppIcon,
		Pinned: row.Favorite, Tags: tags,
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

func (s *Server) seedRecord(entry fixtures.EntrySeed, index int) record {
	at := fixtureDate(s.started, entry.Date, index)
	r := record{
		item: api.HistoryItem{
			ID: entry.ID, Revision: 1, CreatedAt: at, UpdatedAt: at,
			Kind: "text", Origin: "local_system", Tags: slices.Clone(entry.Tags), SyncState: "not_requested",
		},
		preview: cmp.Or(entry.Text, entry.Title), title: entry.Title,
	}
	if entry.Source != "" && entry.Source != "local" && entry.Source != s.status.ID {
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
	if entry.Kind == "code" && !slices.Contains(r.item.Tags, plugin.TagCode) {
		r.item.Tags = append(r.item.Tags, plugin.TagCode)
	}
	if tag := fixtures.ContentTag(entry.Kind); !slices.Contains(r.item.Tags, tag) {
		r.item.Tags = append(r.item.Tags, tag)
	}
	switch strings.ToLower(strings.TrimSpace(entry.Kind)) {
	case "image":
		r.item.Kind = "image"
		r.addPart("representation", "image/png", entry.Title, s.imagePNG)
	case "directory":
		r.item.Kind = "directory"
	case "file", "files":
		r.item.Kind = "files"
		for name := range strings.SplitSeq(r.preview, "\n") {
			name = filepath.Base(strings.TrimSpace(name))
			if name == "." || name == "" {
				continue
			}
			contentType := cmp.Or(mime.TypeByExtension(filepath.Ext(name)), "application/octet-stream")
			data := []byte("Synthetic preview file\n")
			if strings.HasPrefix(contentType, "image/") {
				data = s.imagePNG
				if contentType == "image/jpeg" {
					data = jpegFromPNG(data)
				} else {
					contentType = "image/png"
				}
			}
			r.addPart("file", contentType, name, data)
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

func jpegFromPNG(data []byte) []byte {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}); err != nil {
		return nil
	}
	return out.Bytes()
}
