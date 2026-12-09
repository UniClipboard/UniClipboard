package plugin

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/sourceapp"
)

// Importer reads one consistent source snapshot. The host owns the target
// history, confirmation, policy, and lifetime of the private work directory.
type Importer interface {
	Plugin
	OpenImport(context.Context, ImportOpen) (ImportPreview, error)
	NextImport(context.Context, ImportNext) (ImportRecord, error)
	CloseImport(context.Context) error
}

// ImportOpen selects a source and gives the importer a private snapshot area.
// Paths are operation inputs and must never appear in errors or diagnostics.
type ImportOpen struct {
	SourcePath string
	WorkDir    string
}

// ImportPreview identifies a source snapshot without exposing source content.
type ImportPreview struct {
	SourceID string
	SchemaID string
	Total    int64
}

// ImportNext resumes reading the snapshot at Cursor. The empty cursor starts
// the scan. With IncludeContent=false, Parts carry metadata only and every
// Reader must be nil. A caller can restart at the empty cursor on one Open.
type ImportNext struct {
	Cursor         string
	IncludeContent bool
	CopyFiles      bool
}

const (
	ImportReady       = "ready"
	ImportUnsupported = "unsupported"
	ImportMissing     = "missing"
	ImportOversized   = "oversized"
	ImportChanged     = "changed"
)

// ImportRecord is one source record, or Done when no records remain. A skipped
// record has no Parts. A nonterminal NextCursor advances the scan.
type ImportRecord struct {
	NextCursor        string
	Done              bool
	RecordID          string
	CreatedAtMs       int64
	UpdatedAtMs       int64
	Tags              []string
	SourceApplication *sourceapp.Application
	Status            string
	Parts             []ImportPart
}

// ImportPart is one target representation or copied file. For content scans,
// Reader yields exactly Size bytes. The host closes it after ImportHistory.
type ImportPart struct {
	Kind   string // rep or file
	MIME   string
	Name   string // file only
	Size   int64
	Reader io.ReadCloser
}
