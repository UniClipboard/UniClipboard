// Package browse renders search results and previews for one opening.
package browse

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

// Preferences limits the editor to reading the snapshot and preparing a sort edit.
// Only the opening can admit that edit to its writer.
type Preferences interface {
	View() *form.Snapshot
	HistorySort(string) form.Edit
}

// View belongs to one opening. Rows, Items, Tags and Sources are borrowed
// projections. Do not edit or retain them across a page or content revision.
type View struct {
	Context  context.Context
	History  history.Session
	Details  history.Previews
	Settings Preferences
	Post     func(func())
	Busy     func() bool

	// The opening owns the cursor and the scroll anchor. A list supplies
	// its viewport for paging. Other surfaces use only the visible IDs.
	Viewport func() history.Viewport
	// OnPage borrows the previous rows until it returns.
	OnPage   func(page desktopmodel.HistoryPage, previous []Entry)
	Original func() bool

	Layout             string
	Language           string
	PreferredLanguages []string
	CopyText           func(string) error
	OpenURL            func(string) error
	Toasts             *desktopkit.ToastStore

	Search   Editor
	Scope    desktopkit.NavState
	Multiple bool

	Selected  string
	Rows      []Entry
	Tags      []Tag
	Sources   []Source
	Items     map[string]localdata.HistoryItem
	Catalogue map[string][]engineapi.HistorySearchCandidate

	Connected, Loaded, Loading, DetailBusy, ForegroundLoading bool
	Revision, ContentRevision, ResultEpoch                    uint64
	Problem, RequestedKey, DisplayedKey, LastResultKind       string
	PreviewHeapDelay                                          time.Duration

	tagIDs     []string
	jsonDetail jsonDetailState
	media      map[string]Media
	retained   *Entry

	LoadingSince, DetailLoadingSince time.Time
	DetailKey                        string
	PreviewHeapDue, lastHistoryPaint time.Time
}

type Entry struct {
	generatedTitle                      bool
	Rich                                *richtext.Document
	Preview                             string
	Highlights                          []engineapi.HistorySearchRange
	Picture                             *Image
	Image                               ui.ImageSource
	SourceAppName, SourceAppID          string
	SourceAppIcon                       ui.ImageSource
	SourceBackendID                     string
	SyncBackends                        []localdata.HistoryBackendSync
	SyncTargets                         []localdata.HistoryTargetSync
	ContentError, PreviewError          string
	ContentLost                         bool
	SyncState                           string
	LastSeenAt                          int64
	LastUsedAt                          int64
	ID, Title, Text, Source, Date, Size string
	Kind                                desktopkit.ContentKind
	Tags                                []string
	Pinned                              bool
	Folder                              *desktopmodel.Folder
	LinkPreview                         *Link
	VerificationCode                    string
	ColorPreview                        *builtinpreview.RGBColor
	JSONPreview                         *builtinpreview.JSONSummary
	QRPreview                           string
	VideoPreview                        *builtinpreview.VideoPreview
	ArchivePreview                      *builtinpreview.ArchivePreview
	TablePreview                        *builtinpreview.TablePreview
	PreviewRevision                     uint64
}

// linkPreviewInfo holds the resolved link_preview.v1 annotation and decoded assets.
type Link struct {
	SiteName    string
	Title       string
	Description string
	Canonical   string
	Favicon     ui.ImageSource
	Thumbnail   *Image
}

// A source label is sufficient for history and the panel. Pairing and
// binding presentation live only in the Devices page.
type Source struct {
	ID, Name, DeviceID string
	Icon               desktopkit.IconName
	DeviceInfo         *engineapi.DeviceInfo
	Online, Connecting bool
	Revision           int64
}

func (d *View) SourceName(id string) string {
	if label := d.OriginLabel(id, ""); label != "" {
		return label
	}

	for _, v := range d.Catalogue["source"] {
		if v.Value == id {
			return v.Label
		}
	}

	if id == "external" {
		return d.Tr("外部来源")
	}
	for _, v := range d.Sources {
		if v.ID == id {
			return v.Name
		}
	}
	return d.Tr("已移除设备")
}

func (d *View) Current() *Entry {
	for i := range d.Rows {
		if d.Rows[i].ID == d.Selected {
			return &d.Rows[i]
		}
	}
	if d.retained != nil && d.retained.ID == d.Selected {
		return d.retained
	}
	return nil
}
