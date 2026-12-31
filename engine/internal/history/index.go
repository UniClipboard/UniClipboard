package history

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

var searchImageExtensions = map[string]string{
	clip.PNG: "png", clip.TIFF: "tiff", clip.JPEG: "jpg", clip.WebP: "webp",
	clip.GIF: "gif", clip.HEIC: "heic", clip.HEIF: "heif",
}

func (h *Records) indexBudget(limit int64) int64 {
	return min(h.MaxBytes, limit, 2<<30)
}

func document(text, ext, kind string) store.SearchDocument {
	return store.SearchDocument{Text: text, Folded: strings.ToLower(text), Extension: ext, Kind: kind}
}

// Index derives only names and representations. Never open file parts or
// index an HTML fallback when a plain representation exists.
func (h *Records) Index(it *store.HistoryItem, limit int64) {
	it.SearchBudget = h.indexBudget(limit)
	it.SearchReady = true
	it.SearchDocs = nil
	hasPlain := slices.ContainsFunc(it.Parts, func(p store.HistoryPart) bool {
		return p.Kind != "file" && p.MIME == clip.Text
	})
	for _, p := range it.Parts {
		var text, ext string
		switch {
		case p.Kind == "file":
			text = p.Name
			ext = extension(filepath.Ext(text))
		case p.MIME == clip.Text || (p.MIME == clip.HTML && !hasPlain):
			var ok bool
			text, ok = h.indexText(p)
			if !ok {
				it.SearchReady = false
				continue
			}
		default:
			ext = searchImageExtensions[p.MIME]
			if ext == "" {
				continue
			}
		}
		it.SearchDocs = append(it.SearchDocs, document(text, ext, ""))
	}
}

// Never accept a truncated or oversized representation as complete.
func (h *Records) indexText(p store.HistoryPart) (string, bool) {
	limit := int64(64 << 20)
	if p.MIME == clip.HTML {
		limit = 4 << 20
	}
	if p.Size < 0 || p.Size > limit {
		return "", false
	}
	var text string
	if p.Inline == nil && p.Blob != "" {
		f, err := os.Open(filepath.Join(h.Dir, p.Blob, "data"))
		if err != nil {
			return "", false
		}
		// Build the indexed string directly, including room for the oversize probe.
		var b strings.Builder
		b.Grow(int(p.Size) + 1)
		n, err := io.Copy(&b, io.LimitReader(f, p.Size+1))
		_ = f.Close()
		if err != nil || n != p.Size || !utf8.ValidString(b.String()) {
			return "", false
		}
		text = b.String()
	} else if int64(len(p.Inline)) != p.Size || !utf8.Valid(p.Inline) {
		return "", false
	} else {
		text = string(p.Inline)
	}
	if p.MIME == clip.HTML {
		text, err := htmlSearchText(text)
		return text, err == nil
	}
	return text, true
}

func (h *Records) IndexEnrichment(in *store.SaveEnrichmentInput, docs []plugin.EnrichmentSearchDoc, limit int64) {
	in.SearchBudget = h.indexBudget(limit) / 2
	in.SearchDocs = make([]store.SearchDocument, len(docs))
	for i, d := range docs {
		in.SearchDocs[i] = document(d.Text, "", d.Kind)
	}
}

func htmlSearchText(s string) (string, error) {
	root, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		block := false
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "head", "template":
				return
			case "address", "article", "aside", "blockquote", "br", "dd", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "table", "td", "th", "tr", "ul":
				block = true
			}
		}
		if block {
			b.WriteByte(' ')
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		if block {
			b.WriteByte(' ')
		}
	}
	visit(root)
	return strings.Join(strings.Fields(b.String()), " "), nil
}

func (h *Records) repairIndex() error {
	after := int64(0)
	for {
		items, err := h.db.SearchUnready(after)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		for _, it := range items {
			h.Index(&it, h.MaxBytes)
			if err := h.db.RepairSearch(it.Seq, it.SearchDocs, it.SearchReady, it.SearchBudget); err != nil {
				return err
			}
			after = it.Seq
		}
	}
}
