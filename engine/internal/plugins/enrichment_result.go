package plugins

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// AcceptResult checks the actual bytes for both local and process plugins.
// A valid result always has a nonempty status. Leave dst unchanged on error
// and only expose fixed reasons to the SDK, never decoder errors or payloads.
func (p *Enricher) AcceptResult(dst *plugin.EnrichmentResult, r plugin.EnrichmentResult) (code, reason string) {
	if dst.Status != "" {
		return rpc.CodeInvalidArgument, "enricher already produced a result"
	}
	switch r.Status {
	case plugin.EnrichStatusSkipped:
		if len(r.SearchDocs) != 0 || len(r.AddTags) != 0 || len(r.Annotations) != 0 {
			return rpc.CodeInvalidArgument, "skipped enrichment must carry no output"
		}
	case plugin.EnrichStatusOK:
		if code, reason := p.checkOutput(r); code != "" {
			return code, reason
		}
	default:
		return rpc.CodeInvalidArgument, "invalid enrichment status"
	}
	*dst = r
	return "", ""
}

func (p *Enricher) checkOutput(r plugin.EnrichmentResult) (code, reason string) {
	if len(r.SearchDocs) > rpc.MaxEnrichSearchDocs {
		return rpc.CodeLimitExceeded, "too many enrichment search docs"
	}
	total := 0
	for _, doc := range r.SearchDocs {
		if !rpc.ValidEnrichDocKind(doc.Kind) || doc.Text == "" || !utf8.ValidString(doc.Text) {
			return rpc.CodeInvalidArgument, "invalid enrichment search doc"
		}
		if len(doc.Text) > rpc.MaxEnrichSearchDocBytes {
			return rpc.CodeLimitExceeded, "enrichment search doc too large"
		}
		total += len(doc.Text)
		if total > rpc.MaxEnrichSearchTotalBytes {
			return rpc.CodeLimitExceeded, "enrichment search docs total too large"
		}
	}
	if len(r.AddTags) > rpc.MaxTags {
		return rpc.CodeLimitExceeded, "too many enrichment tags"
	}
	if !validTags(r.AddTags) {
		return rpc.CodeInvalidArgument, "invalid enrichment tag"
	}
	return p.checkAnnotations(r.Annotations)
}

func (p *Enricher) checkAnnotations(annotations []plugin.EnrichmentAnnotation) (code, reason string) {
	if len(annotations) > rpc.MaxEnrichAnnotations {
		return rpc.CodeLimitExceeded, "too many enrichment annotations"
	}
	seen := make(map[string]bool)
	remaining := rpc.MaxEnrichTotalAssetBytes
	for _, ann := range annotations {
		if !rpc.ValidAnnotationType(ann.Type) || seen[ann.Type] || !slices.Contains(p.spec.Annotations, ann.Type) {
			return rpc.CodeInvalidArgument, "undeclared or duplicate annotation type"
		}
		seen[ann.Type] = true
		if code, reason := checkAnnotation(ann, &remaining); code != "" {
			return code, reason
		}
	}
	return "", ""
}

// Asset keys are local to the annotation. The byte budget spans the result.
func checkAnnotation(ann plugin.EnrichmentAnnotation, remaining *int) (code, reason string) {
	if len(ann.PayloadJSON) > rpc.MaxEnrichAnnotationPayloadBytes || !json.Valid(ann.PayloadJSON) {
		return rpc.CodeInvalidArgument, "invalid annotation payload"
	}
	if len(ann.Assets) > rpc.MaxEnrichAssetsPerAnnotation {
		return rpc.CodeLimitExceeded, "too many annotation assets"
	}
	sizes := make(map[string]int)
	for _, asset := range ann.Assets {
		if !rpc.ValidEnrichAssetKey(asset.Key) || !rpc.ValidEnrichAssetMIME(asset.MIME) {
			return rpc.CodeInvalidArgument, "invalid annotation asset descriptor"
		}
		if sizes[asset.Key] != 0 {
			return rpc.CodeInvalidArgument, "duplicate annotation asset key"
		}
		n := len(asset.Data)
		if n == 0 || n > rpc.MaxEnrichAssetBytes {
			return rpc.CodeLimitExceeded, "annotation asset size out of bounds"
		}
		*remaining -= n
		if *remaining < 0 {
			return rpc.CodeLimitExceeded, "aggregate annotation assets too large"
		}
		sizes[asset.Key] = n
	}
	if ann.Type == plugin.AnnotationLinkPreviewV1 {
		return checkLinkPreview(ann.PayloadJSON, sizes)
	}
	return "", ""
}

func previewText(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	})
}

// json.Valid above guarantees a single complete value. Check its schema
// without re-encoding the provider's stored JSON.
func checkLinkPreview(raw []byte, sizes map[string]int) (code, reason string) {
	var lp plugin.LinkPreviewV1
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&lp); err != nil {
		return rpc.CodeInvalidArgument, "invalid link_preview.v1 payload"
	}
	if rawURL := lp.CanonicalURL; rawURL != "" {
		if len(rawURL) > 2048 || !previewText(rawURL, 2048) {
			return rpc.CodeInvalidArgument, "invalid link preview canonical_url"
		}
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return rpc.CodeInvalidArgument, "invalid link preview canonical_url scheme"
		}
	}
	if !previewText(lp.SiteName, 128) || !previewText(lp.Title, 256) || !previewText(lp.Description, 512) {
		return rpc.CodeInvalidArgument, "invalid link preview text field"
	}
	if strings.TrimSpace(lp.Title) == "" && strings.TrimSpace(lp.Description) == "" {
		return rpc.CodeInvalidArgument, "link_preview.v1 requires title or description"
	}
	for _, ref := range [...]struct {
		key                string
		limit              int
		missing, oversized string
	}{
		{lp.FaviconAsset, 64 << 10, "missing favicon asset", "favicon asset exceeds limit"},
		{lp.ImageAsset, 256 << 10, "missing image asset", "thumbnail asset exceeds limit"},
	} {
		if ref.key == "" {
			continue
		}
		size := sizes[ref.key]
		if size == 0 {
			return rpc.CodeInvalidArgument, ref.missing
		}
		if size > ref.limit {
			return rpc.CodeLimitExceeded, ref.oversized
		}
	}
	return "", ""
}
