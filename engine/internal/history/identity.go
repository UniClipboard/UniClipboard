package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/store"
)

// Snapshot identity excludes origin and time. MIME order can change on the
// wire. File selection order is significant. A name and size never prove
// identity, so a deferred source without verified bytes cannot match.
func snapshotKey(it *store.HistoryItem, digests []string) []byte {
	switch api.HistoryOriginKind(it.OriginKind) {
	case api.OriginKindLocalSystem, api.OriginKindExplicit, api.OriginKindRemoteDevice, api.OriginKindExternal:
	default:
		return nil
	}
	var reps, files []string
	for i, p := range it.Parts {
		if len(digests[i]) != sha256.Size*2 {
			return nil
		}
		if p.Kind == "file" {
			files = append(files, fmt.Sprintf("F%d:%s:%d:%s:%d:%s", len(p.Name), p.Name, len(p.MIME), p.MIME, p.Size, digests[i]))
		} else {
			reps = append(reps, fmt.Sprintf("R%d:%s:%d:%s", len(p.MIME), p.MIME, p.Size, digests[i]))
		}
	}
	slices.Sort(reps)
	h := sha256.New()
	for _, rep := range reps {
		_, _ = io.WriteString(h, rep)
	}
	for _, file := range files {
		_, _ = io.WriteString(h, file)
	}
	return h.Sum(nil)
}

func inlineDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Index older snapshots only when an incoming item might match. No startup
// scan of the payload directory and no file reads under the writer lock.
func (h *Records) indexOlder(ctx context.Context, incoming *store.HistoryItem) error {
	if !h.hasUnkeyed {
		return nil
	}
	before := int64(math.MaxInt64)
	for {
		old, err := h.db.UnkeyedHistory(ctx, incoming.Kind, incoming.TotalBytes, before, incoming.CreatedMs)
		if err != nil || old.Seq == 0 {
			return err
		}
		before = old.Seq
		key := h.storedKey(ctx, &old)
		if key == nil {
			// A missing or unreadable payload may become available later.
			continue
		}
		if err := h.db.IndexHistoryContent(ctx, old.Seq, key); err != nil {
			return err
		}
	}
}

func (h *Records) storedKey(ctx context.Context, it *store.HistoryItem) []byte {
	digests := make([]string, len(it.Parts))
	for i, part := range it.Parts {
		if part.Ref != "" && !strings.HasPrefix(part.Ref, "cache:") {
			// Deferred references can never prove snapshot identity. The
			// empty key keeps them out of subsequent upgrade scans.
			return []byte{}
		}
		digests[i] = h.storedDigest(ctx, part)
	}
	return snapshotKey(it, digests)
}

func (h *Records) storedDigest(ctx context.Context, p store.HistoryPart) string {
	var f *os.File
	var err error
	switch {
	case strings.HasPrefix(p.Ref, "cache:") && h.content.Cache != nil:
		f, err = h.content.Cache.OpenSnapshot(strings.TrimPrefix(p.Ref, "cache:"))
	case p.Ref != "":
		return ""
	case p.Blob != "":
		f, err = os.OpenInRoot(h.Dir, filepath.Join(p.Blob, BlobName(p)))
	case p.Kind == "rep" && int64(len(p.Inline)) == p.Size:
		return inlineDigest(p.Inline)
	default:
		return ""
	}
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != p.Size {
		return ""
	}
	hash := sha256.New()
	if n, err := io.Copy(hash, content.ContextReader{Context: ctx, Reader: f}); err != nil || n != p.Size {
		return ""
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// A host can edit a cache file without changing its size. Verify existing
// disk payloads outside the writer lock. Reject mismatches for this commit
// only, since the user may restore a temporarily unavailable file.
func (h *Records) verifyPayloads(ctx context.Context, p *Prepared) error {
	if !slices.ContainsFunc(p.Item.Parts, func(part store.HistoryPart) bool {
		return part.Blob != "" || part.Ref != ""
	}) {
		return nil
	}
	beforeTime, beforeSeq := int64(math.MaxInt64), int64(math.MaxInt64)
	for {
		old, err := h.db.MatchHistory(p.Item.ContentKey, p.Item.CreatedMs, beforeTime, beforeSeq, true)
		if err != nil || old.Seq == 0 {
			return err
		}
		if !bytes.Equal(h.storedKey(ctx, &old), p.Item.ContentKey) {
			p.rejected = append(p.rejected, old.Seq)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		beforeTime, beforeSeq = old.LastSeenMs, old.Seq
	}
}

// An upgrade can leave multiple independent records for the same bytes.
// A missing recent payload must not hide the next usable record.
func (h *Records) match(p *Prepared, now int64) (store.HistoryItem, error) {
	needInline := slices.ContainsFunc(p.Item.Parts, func(part store.HistoryPart) bool {
		return part.Blob != "" && InlinePart(part)
	})
	beforeTime, beforeSeq := int64(math.MaxInt64), int64(math.MaxInt64)
	for {
		row, err := h.db.MatchHistory(p.Item.ContentKey, now, beforeTime, beforeSeq, needInline)
		if err != nil || row.Seq == 0 || !slices.Contains(p.rejected, row.Seq) && h.available(row.Parts) {
			return row, err
		}
		beforeTime, beforeSeq = row.LastSeenMs, row.Seq
	}
}

// Missing storage cannot supply a new receipt or a subsequent restore.
func (h *Records) available(parts []store.HistoryPart) bool {
	for _, part := range parts {
		if part.Blob != "" {
			info, err := os.Lstat(filepath.Join(h.Dir, part.Blob, BlobName(part)))
			if err != nil || !info.Mode().IsRegular() || info.Size() != part.Size {
				return false
			}
		}
		if id, ok := strings.CutPrefix(part.Ref, "cache:"); ok && (h.content.Cache == nil || !h.content.Cache.Available(id)) {
			return false
		}
	}
	return true
}
