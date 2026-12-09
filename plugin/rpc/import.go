package rpc

import "github.com/uniclipboard/unic/sourceapp"

// ImportOpen selects a source snapshot. The paths are never returned in a
// response, error, notification, or log.
type ImportOpen struct {
	SourcePath string `json:"source_path"`
	WorkDir    string `json:"work_dir"`
}

type ImportPreview struct {
	SourceID string `json:"source_id"`
	SchemaID string `json:"schema_id"`
	Total    U64    `json:"total"`
}

type ImportNext struct {
	Cursor         string `json:"cursor"`
	IncludeContent bool   `json:"include_content"`
	CopyFiles      bool   `json:"copy_files"`
}

type ImportPart struct {
	Kind   string      `json:"kind"`
	MIME   string      `json:"mime"`
	Name   string      `json:"name,omitempty"`
	Size   U64         `json:"size"`
	Stream *StreamDesc `json:"stream,omitempty"`
}

type ImportRecord struct {
	NextCursor        string                 `json:"next_cursor"`
	Done              bool                   `json:"done"`
	RecordID          string                 `json:"record_id,omitempty"`
	CreatedAtMs       U64                    `json:"created_at_ms,omitempty"`
	UpdatedAtMs       U64                    `json:"updated_at_ms,omitempty"`
	Tags              []string               `json:"tags,omitempty"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	Status            string                 `json:"status,omitempty"`
	Parts             []ImportPart           `json:"parts,omitempty"`
}
