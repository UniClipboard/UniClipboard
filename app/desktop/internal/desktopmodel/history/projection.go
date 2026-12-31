package history

import (
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func Row(item localdata.HistoryItem, preview engineapi.HistorySearchPreview) desktopmodel.HistoryRow {
	source := item.DeviceID
	if source == "" {
		source = "local"
	}
	switch item.Origin {
	case "apple_handoff", "external", "migration":
		source = item.Origin
	}
	row := desktopmodel.HistoryRow{
		ID: item.ID, Kind: item.Kind, Source: source,
		LastSeenAt: item.OccurredAt(), LastUsedAt: item.LastUsedAt, TotalBytes: item.TotalBytes,
		Tags: item.Tags, Preview: preview,
	}
	if item.Origin == string(engineapi.OriginKindExternal) {
		row.SourceBackendID = item.PluginID
	}
	return row
}

func ContentChanged(old, next localdata.HistoryItem) bool {
	return old.Kind != next.Kind || old.TotalBytes != next.TotalBytes || !slices.Equal(old.Parts, next.Parts)
}

type Direction uint8

const (
	Reconcile Direction = iota
	Older
	Newer
)

// Viewport contains stable IDs and selection facts from the last layout.
// The owner rechecks them before following the head of a changing list.
type Viewport struct {
	Visible []string
	First   int
	Single  bool
}

// Detail holds a single content read. Later annotation revisions can
// replace preview facts without invalidating the underlying content.
type Detail struct {
	ID, Text                  string
	Revision, PreviewRevision uint64
	Problem, PreviewProblem   Problem
	Lost, Busy, HTML          bool
	Picture                   *Picture
	Folder                    *desktopmodel.Folder
	Link                      *Link

	VerificationCode, QRPreview string
	ColorPreview                *builtinpreview.RGBColor
	JSONPreview                 *builtinpreview.JSONSummary
	VideoPreview                *builtinpreview.VideoPreview
	ArchivePreview              *builtinpreview.ArchivePreview
	TablePreview                *builtinpreview.TablePreview
}

type Link struct {
	SiteName, Title, Description, Canonical string
	Favicon                                 bool
	Thumbnail                               *Picture
}

// DetailFocus describes the latest demand, independent of a particular view.
type DetailFocus struct {
	Items               map[string]localdata.HistoryItem
	Selected, Key       string
	Original, Suspended bool
}

// Prepare supplies a fresh worker decoder and an owner-side commit for its
// resources. An obsolete job never calls commit. Publish reports a changed
// record or removal and whether its visible content changed.
type DetailOutput struct {
	Current   func() DetailFocus
	Post      func(func())
	Prepare   func(id string, annotationsOnly bool) (Decoder, func(Detail))
	Publish   func(id string, changed bool)
	Progress  func(id string, missing, reading bool)
	ImageDone func()
}

const MaxCounts = 32

const StreamPreviewBytes = 32 << 20
