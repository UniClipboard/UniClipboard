package clipboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	readTimeout  = 150 * time.Millisecond
	maxFiles     = 32
	maxFileBytes = 16 << 20
)

// Source borrows the host's existing content for one comparison. Large files
// stream into a hash and are never materialized as a batch.
type Source interface {
	Summary() (kind string, count int, total int64)
	Part(index int) Part
	WriteFile(ctx context.Context, index int, dst io.Writer) bool
	ReadImage(ctx context.Context, index int) []byte
}

type Part struct {
	MIME        string
	Name        string
	Size        int64
	Data        []byte
	SHA256      string
	RegularFile bool
}

func (p Part) fileHeader() string {
	return fmt.Sprintf("%d:%s:%d:", len(p.Name), p.Name, p.Size)
}

type digest [sha256.Size]byte

type fingerprint struct {
	exact     digest
	pixels    digest
	size      int64
	plain     digest
	plainSize int64
	plainOnly bool
}

// Plain text may match the plain representation of a rich copy. Two rich
// copies must match exactly, even when their plain representations agree.
func (f fingerprint) projects(size int64, plainOnly bool) bool {
	return size > 0 && f.plainSize == size && f.plainOnly != plainOnly
}

func (f fingerprint) matches(other fingerprint) bool {
	return (f.size == other.size && f.exact == other.exact) ||
		(f.pixels != (digest{}) && f.pixels == other.pixels) ||
		(f.projects(other.plainSize, other.plainOnly) && f.plain == other.plain)
}

// comparison keeps cheap metadata separate from the bounded payload reads.
type comparison struct {
	kind   string
	source Source
	count  int
	total  int64
	plain  []byte
	files  digest
	keys   []fingerprint
}

func describeText(c comparison) comparison {
	plainCount := 0
	for i := range c.count {
		p := c.source.Part(i)
		if (p.MIME != clip.Text && p.MIME != clip.HTML) || len(p.Data) == 0 {
			return comparison{}
		}
		if p.MIME == clip.Text {
			plainCount++
			c.plain = p.Data
		}
	}
	if plainCount != 1 {
		c.plain = nil
	}
	return c
}

func describeFiles(c comparison) comparison {
	if c.count > maxFiles || c.total > maxFileBytes {
		return comparison{}
	}
	names := make([]string, 0, c.count)
	for i := range c.count {
		p := c.source.Part(i)
		if !p.RegularFile {
			return comparison{}
		}
		names = append(names, p.fileHeader())
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		_, _ = io.WriteString(h, name)
	}
	h.Sum(c.files[:0])
	return c
}

func describe(source Source) comparison {
	kind, count, total := source.Summary()
	c := comparison{kind: kind, source: source, count: count, total: total}
	switch kind {
	case "text":
		return describeText(c)
	case "files":
		return describeFiles(c)
	case "image":
		return c
	default:
		return comparison{}
	}
}

func (c *comparison) matches(ctx context.Context, r Receipt) bool {
	if c.kind != r.kind || c.files != r.files {
		return false
	}
	if c.kind == "text" && r.keys[0].size != c.total && !r.keys[0].projects(int64(len(c.plain)), c.count == 1) {
		return false
	}
	if c.keys == nil {
		c.keys = c.fingerprints(ctx)
	}
	for _, local := range c.keys {
		if slices.ContainsFunc(r.keys, local.matches) {
			return true
		}
	}
	return false
}

func (c *comparison) fingerprints(ctx context.Context) []fingerprint {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	switch c.kind {
	case "text":
		return []fingerprint{c.textFingerprint()}
	case "files":
		if key, ok := c.fileFingerprint(ctx); ok {
			return []fingerprint{key}
		}
	case "image":
		keys := []fingerprint{}
		for i := range c.count {
			if ctx.Err() != nil {
				break
			}
			p := c.source.Part(i)
			if (p.MIME == clip.PNG || clip.IsOriginalImage(p.MIME)) && (len(p.Data) > 0 || p.SHA256 != "") {
				keys = append(keys, c.imageFingerprint(ctx, i, p))
			}
		}
		return keys
	}
	return []fingerprint{}
}

func (c *comparison) textFingerprint() fingerprint {
	h := sha256.New()
	var key fingerprint
	// Both accepted formats have a fixed MIME order. Hash them without
	// allocating a sorted copy of the host's representations.
	for _, mime := range [...]string{clip.HTML, clip.Text} {
		for i := range c.count {
			p := c.source.Part(i)
			if p.MIME == mime {
				_, _ = fmt.Fprintf(h, "%s:%d:", mime, len(p.Data))
				_, _ = h.Write(p.Data)
				key.size += int64(len(p.Data))
			}
		}
	}
	h.Sum(key.exact[:0])
	if c.plain != nil {
		key.plain = sha256.Sum256(c.plain)
		key.plainSize = int64(len(c.plain))
		key.plainOnly = c.count == 1
	}
	return key
}

func (c *comparison) fileFingerprint(ctx context.Context) (fingerprint, bool) {
	files := make([]digest, 0, c.count)
	var total int64
	for i := range c.count {
		p := c.source.Part(i)
		h := sha256.New()
		_, _ = io.WriteString(h, p.fileHeader())
		if !c.source.WriteFile(ctx, i, h) {
			return fingerprint{}, false
		}
		var key digest
		h.Sum(key[:0])
		files = append(files, key)
		total += p.Size
	}
	slices.SortFunc(files, func(a, b digest) int { return bytes.Compare(a[:], b[:]) })
	h := sha256.New()
	for _, file := range files {
		_, _ = h.Write(file[:])
	}
	key := fingerprint{size: total}
	h.Sum(key.exact[:0])
	return key, true
}
