package clipboard

import (
	"crypto/sha256"
	"fmt"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/clip"
)

// Binary fingerprints come only from verified history staging, never from
// clipboard metadata or image grouping.
type fingerprint struct {
	binary    bool
	exact     [sha256.Size]byte
	plain     [sha256.Size]byte
	plainSize int
	plainOnly bool
}

func (f fingerprint) matches(other fingerprint) bool {
	if f.binary != other.binary {
		return false
	}
	return f.exact == other.exact || (f.plainSize > 0 && f.plainSize == other.plainSize &&
		f.plainOnly != other.plainOnly && f.plain == other.plain)
}

func textFingerprint(c *content.Object) Receipt {
	var text, html []byte
	for _, p := range c.Parts {
		if p.Desc.Kind != api.PartRepresentation || len(p.Data) == 0 {
			return Receipt{}
		}
		switch p.Desc.MIME {
		case clip.Text:
			if text != nil {
				return Receipt{}
			}
			text = p.Data
		case clip.HTML:
			if html != nil {
				return Receipt{}
			}
			html = p.Data
		default:
			return Receipt{}
		}
	}
	if text == nil && html == nil {
		return Receipt{}
	}
	var key fingerprint
	h := sha256.New()
	if html != nil {
		_, _ = fmt.Fprintf(h, "%s:%d:", clip.HTML, len(html))
		_, _ = h.Write(html)
	}
	if text != nil {
		_, _ = fmt.Fprintf(h, "%s:%d:", clip.Text, len(text))
		_, _ = h.Write(text)
		key.plain = sha256.Sum256(text)
		key.plainSize, key.plainOnly = len(text), html == nil
	}
	h.Sum(key.exact[:0])
	return Receipt{key: key, valid: true}
}
