package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"iter"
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
	case api.OriginKindAppleHandoff, api.OriginKindLocalSystem, api.OriginKindExplicit, api.OriginKindRemoteDevice, api.OriginKindExternal:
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
		key := h.storedKey(ctx, &old, nil)
		if key == nil {
			// A missing or unreadable payload may become available later.
			continue
		}
		if err := h.db.IndexHistoryContent(ctx, old.Seq, key); err != nil {
			return err
		}
	}
}

func (h *Records) storedKey(ctx context.Context, it *store.HistoryItem, files []os.FileInfo) []byte {
	digests := make([]string, len(it.Parts))
	for i, part := range it.Parts {
		if part.Ref != "" && !strings.HasPrefix(part.Ref, "cache:") {
			// Deferred references can never prove snapshot identity. The
			// empty key keeps them out of subsequent upgrade scans.
			return []byte{}
		}
		digest, info := h.storedDigest(ctx, part)
		digests[i] = digest
		if files != nil {
			files[i] = info
		}
	}
	return snapshotKey(it, digests)
}

func (h *Records) openPayload(p store.HistoryPart) (*os.File, error) {
	if id, ok := strings.CutPrefix(p.Ref, "cache:"); ok && h.content.Cache != nil {
		return h.content.Cache.OpenSnapshot(id)
	}
	if p.Ref == "" && p.Blob != "" {
		return os.OpenInRoot(h.Dir, filepath.Join(p.Blob, BlobName(p)))
	}
	return nil, os.ErrNotExist
}

func (h *Records) storedDigest(ctx context.Context, p store.HistoryPart) (string, os.FileInfo) {
	if p.Blob == "" && p.Ref == "" && p.Kind == "rep" && int64(len(p.Inline)) == p.Size {
		return inlineDigest(p.Inline), nil
	}
	f, err := h.openPayload(p)
	if err != nil {
		return "", nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != p.Size {
		return "", nil
	}
	hash := sha256.New()
	if n, err := io.Copy(hash, content.ContextReader{Context: ctx, Reader: f}); err != nil || n != p.Size {
		return "", nil
	}
	if current, err := f.Stat(); err != nil || !samePayload(info, current) {
		return "", nil
	}
	return hex.EncodeToString(hash.Sum(nil)), info
}

func samePayload(verified, current os.FileInfo) bool {
	return os.SameFile(verified, current) && current.Size() == verified.Size() && current.ModTime().Equal(verified.ModTime())
}

func onDisk(part store.HistoryPart) bool { return part.Blob != "" || part.Ref != "" }

func (p *Prepared) recordCheck(seq int64, files []os.FileInfo) {
	if p.checked == nil {
		p.checked = make(map[int64][]os.FileInfo)
	}
	p.checked[seq] = files
}

// Prefer a recognized echo over independent plain-text snapshots.
func (h *Records) candidates(p *Prepared, now int64, inline bool) iter.Seq2[store.HistoryItem, error] {
	return func(yield func(store.HistoryItem, error) bool) {
		if p.richID != "" {
			row, err := h.db.MatchEcho(p.richID, now, inline)
			if (err != nil || row.Seq != 0) && !yield(row, err) {
				return
			}
		}
		beforeTime, beforeSeq := int64(math.MaxInt64), int64(math.MaxInt64)
		for {
			row, err := h.db.MatchHistory(p.Item.ContentKey, now, beforeTime, beforeSeq, inline)
			if err != nil {
				yield(row, err)
				return
			}
			if row.Seq == 0 || !yield(row, nil) {
				return
			}
			beforeTime, beforeSeq = row.LastSeenMs, row.Seq
		}
	}
}

// Check all disk candidates outside the writer lock. The preferred row may
// expire or change during eviction planning, leaving an older row eligible.
func (h *Records) verifyPayloads(ctx context.Context, p *Prepared, now int64) error {
	for old, err := range h.candidates(p, now, true) {
		if err != nil {
			return err
		}
		if _, checked := p.checked[old.Seq]; checked {
			continue
		}
		files := make([]os.FileInfo, len(old.Parts))
		if !bytes.Equal(h.storedKey(ctx, &old, files), old.ContentKey) {
			files = nil
		}
		p.recordCheck(old.Seq, files)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (h *Records) match(p *Prepared, now int64) (store.HistoryItem, error) {
	needInline := slices.ContainsFunc(p.Item.Parts, func(part store.HistoryPart) bool {
		return part.Blob != "" && InlinePart(part)
	})
	for row, err := range h.candidates(p, now, needInline) {
		files, checked := p.checked[row.Seq]
		if err != nil || !checked || files != nil {
			return row, err
		}
	}
	return store.HistoryItem{}, nil
}

// Recheck the exact files that supplied the digest after eviction planning.
// Opening through the cache also revalidates the root and the ledger.
func (h *Records) unchanged(row *store.HistoryItem, files []os.FileInfo) bool {
	for i, part := range row.Parts {
		if !onDisk(part) {
			continue
		}
		if i >= len(files) || files[i] == nil {
			return false
		}
		current, err := h.payloadInfo(part)
		if err != nil || !samePayload(files[i], current) {
			return false
		}
	}
	return true
}

// A blob must remain a regular file. The managed cache additionally checks
// the current root identity and the persistent ledger before opening it.
func (h *Records) payloadInfo(part store.HistoryPart) (os.FileInfo, error) {
	if part.Ref == "" {
		return os.Lstat(filepath.Join(h.Dir, part.Blob, BlobName(part)))
	}
	f, err := h.openPayload(part)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Stat()
}
