package history

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

// Detail holds a single content read. Later annotation revisions can
// replace preview facts without invalidating the underlying content.
type Detail struct {
	ID, Text                    string
	Revision, PreviewRevision   uint64
	Problem, PreviewProblem     Problem
	Lost, Busy, HTML            bool
	Picture                     *Picture
	Folder                      *desktopmodel.Folder
	Link                        *Link
	verificationCandidate       builtinpreview.VerificationCodeRange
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

// The service shares its content readers across views and processes. Retry
// only refused preview opens, within the original job and its deadline.
func (v *Detail) openPreviewContent(ctx context.Context, client *api.Client, part int, missing Problem) (api.HistoryContent, bool) {
	for delay := 25 * time.Millisecond; ; delay *= 2 {
		r, err := client.HistoryContent(ctx, v.ID, part)
		if err == nil {
			return r, true
		}
		switch engineapi.Code(api.ReasonOf(err)) {
		case engineapi.CodeNotFound, engineapi.CodeResourceExpired, engineapi.CodeSourceChanged:
			v.Problem, v.Lost = missing, true
			return api.HistoryContent{}, false
		case engineapi.CodeResourceExhausted:
			if delay <= 100*time.Millisecond {
				select {
				case <-time.After(delay):
					continue
				case <-ctx.Done():
				}
			}
			v.Busy = true
		}
		// A failed read cannot establish that the clipboard content is gone.
		if !v.Lost {
			v.Problem = ReadFailed
		}
		return api.HistoryContent{}, false
	}
}

func LoadDetail(ctx context.Context, client *api.Client, it api.HistoryItem, edge int, decoder Decoder) Detail {
	id := it.ID
	v := Detail{ID: id, Revision: it.Revision}
	fileCount := 0
	if it.Kind == "files" {
		for _, p := range it.Parts {
			if p.Kind == "file" {
				fileCount++
			}
		}
	}
	// Single-file MIME/name may only become known after the response opens.
	// Admit those possible image previews conservatively, without gating text.
	if it.Kind == "image" || (it.Kind == "files" && fileCount == 1) {
		if err := imageRequests.acquire(ctx, edge == 0); err != nil {
			v.Problem = ReadFailed
			return v
		}
		defer imageRequests.release()
		if ctx.Err() != nil {
			v.Problem = ReadFailed
			return v
		}
	}
	switch it.Kind {
	case "directory", "directory_reference":
		v.loadFolder(ctx, client, it)
	case "files":
		v.loadFiles(ctx, client, it, fileCount, edge, decoder)
	case "image":
		part := imagePreviewPart(it.Parts)
		if part < 0 {
			v.Problem = NoPreview
			break
		}
		r, ok := v.openPreviewContent(ctx, client, part, ContentUnavailable)
		if !ok {
			break
		}
		v.Picture, v.Problem, v.PreviewProblem = readHistoryImagePreview(ctx, r, edge, false, decoder)
		_ = r.Close()
		v.refreshPreviews(ctx, client, it, edge, decoder)
	default:
		v.loadText(ctx, client, it, edge, decoder)
	}
	return v
}

func (v *Detail) loadFolder(ctx context.Context, client *api.Client, it api.HistoryItem) {

	info := &desktopmodel.Folder{Reference: it.Kind == "directory_reference"}
	v.Folder = info
	for i, p := range it.Parts {
		if it.Kind == "directory" && p.MIME != directory.MIME {
			continue
		}
		if it.Kind == "directory_reference" && p.Kind != "file" {
			continue
		}
		r, ok := v.openPreviewContent(ctx, client, i, DirectoryUnavailable)
		if !ok {
			if v.Busy || ctx.Err() != nil {
				break
			}
			continue
		}
		if it.Kind == "directory_reference" {
			info.Names = append(info.Names, r.Name)
			_ = r.Close()
			continue
		}
		data, err := io.ReadAll(io.LimitReader(r, (512<<10)+1))
		_ = r.Close()
		var manifest directory.Manifest
		if err != nil || len(data) > 512<<10 || json.Unmarshal(data, &manifest) != nil {
			v.Problem = DirectoryUnavailable
			continue
		}
		appendManifest(info, manifest)
	}

	if info.Reference {
		// Look at the live folder once per preview: direct children only.
		if l, err := client.HistoryFolder(ctx, v.ID); err != nil {
			info.ListError = true
		} else {
			for _, e := range l.Entries {
				if e.Directory {
					info.Dirs++
				} else {
					info.Files++
					info.Bytes += e.Size
				}
				info.Rows = append(info.Rows, desktopmodel.FolderRow{Name: e.Name, Dir: e.Directory, Size: e.Size})
			}
			info.Truncated = l.Truncated
		}
	}
	v.Text = strings.Join(info.Names, "\n")
}

func appendManifest(info *desktopmodel.Folder, manifest directory.Manifest) {
	for _, root := range manifest.Roots {
		info.Names = append(info.Names, root.Name)
	}
	const maxRows = 200
	for _, e := range manifest.Entries {
		if e.Path == "" {
			continue // a root itself
		}
		if e.Directory {
			info.Dirs++
		} else {
			info.Files++
			info.Bytes += e.Size
		}
		if len(info.Rows) >= maxRows {
			info.Truncated = true
			continue
		}
		parts := strings.Split(e.Path, "/")
		info.Rows = append(info.Rows, desktopmodel.FolderRow{Depth: len(parts) - 1, Name: parts[len(parts)-1], Dir: e.Directory, Size: e.Size})
	}
}

func (v *Detail) loadFiles(ctx context.Context, client *api.Client, it api.HistoryItem, fileCount, edge int, decoder Decoder) {
	var names []string
	for i, p := range it.Parts {
		if p.Kind != "file" {
			continue
		}
		r, ok := v.openPreviewContent(ctx, client, i, FileUnavailable)
		if !ok {
			if v.Busy || ctx.Err() != nil {
				break
			}
			continue
		}
		names = append(names, r.Name)
		// Preview a single image file without changing its file/copy semantics.
		// Damaged or oversized images retain the ordinary file preview.
		if fileCount == 1 && p.Size <= StreamPreviewBytes {
			v.Picture, _, _ = readHistoryImagePreview(ctx, r, edge, true, decoder)
		}
		_ = r.Close()
	}
	v.Text = strings.Join(names, "\n")
}

func (v *Detail) loadText(ctx context.Context, client *api.Client, it api.HistoryItem, edge int, decoder Decoder) {
	part := slices.IndexFunc(it.Parts, func(p api.HistoryPart) bool { return p.MIME == "text/plain" })
	isHTML := false
	if part < 0 && it.Kind == "text" {
		for i, p := range it.Parts {
			if p.MIME == "text/html" {
				part = i
				isHTML = true
				break
			}
		}
	}
	if part < 0 {
		v.Problem = NoPreview
		return
	}
	r, ok := v.openPreviewContent(ctx, client, part, ContentUnavailable)
	if !ok {
		return
	}
	limit := int64(1 << 20)
	raw, e := io.ReadAll(io.LimitReader(r, limit+1))
	_ = r.Close()
	if e != nil {
		v.Problem = ReadFailed
		return
	}
	if int64(len(raw)) > limit {
		v.Problem = TooLarge
		return
	}
	v.Text = strings.ToValidUTF8(string(raw), "�")
	if isHTML {
		v.HTML = true
		if decoder.HTML != nil {
			v.Text = decoder.HTML(v.Text)
		}
	} else if it.Kind == "text" {
		v.verificationCandidate, _ = builtinpreview.FindVerificationCode(v.Text)
	}
	v.refreshPreviews(ctx, client, it, edge, decoder)
}
