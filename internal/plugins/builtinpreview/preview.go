// Package builtinpreview implements the built-in Smart Preview enricher plugin
// ("builtin.preview"). It ships enabled by default and can be disabled wholly
// or per sub-preview in host configuration. External plugins share the exact
// same CapEnricher and versioned annotation contracts and may override or add
// preview annotations according to plugins.order.
package builtinpreview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

const (
	// ID is the stable built-in plugin identifier.
	ID = "builtin.preview"

	DefaultTimeoutSec = 8
	MinTimeoutSec     = 2
	MaxTimeoutSec     = 15
	MaxExcludedRules  = 64
)

// Settings configures builtin.preview sub-features. Zero values select defaults
// (all built-in preview providers enabled).
type Settings struct {
	LinkPreview        *bool    `toml:"link_preview,omitempty" json:"link_preview,omitempty"`
	FetchFavicon       *bool    `toml:"fetch_favicon,omitempty" json:"fetch_favicon,omitempty"`
	FetchThumbnail     *bool    `toml:"fetch_thumbnail,omitempty" json:"fetch_thumbnail,omitempty"`
	OTPPreview         *bool    `toml:"otp_preview,omitempty" json:"otp_preview,omitempty"`
	ColorPreview       *bool    `toml:"color_preview,omitempty" json:"color_preview,omitempty"`
	JSONPreview        *bool    `toml:"json_preview,omitempty" json:"json_preview,omitempty"`
	QRPreview          *bool    `toml:"qr_preview,omitempty" json:"qr_preview,omitempty"`
	VideoPreview       *bool    `toml:"video_preview,omitempty" json:"video_preview,omitempty"`
	ArchivePreview     *bool    `toml:"archive_preview,omitempty" json:"archive_preview,omitempty"`
	CSVPreview         *bool    `toml:"csv_preview,omitempty" json:"csv_preview,omitempty"`
	SpreadsheetPreview *bool    `toml:"spreadsheet_preview,omitempty" json:"spreadsheet_preview,omitempty"`
	RequestTimeoutSec  int      `toml:"request_timeout_sec,omitempty" json:"request_timeout_sec,omitempty"`
	ExcludedDomains    []string `toml:"excluded_domains,omitempty" json:"excluded_domains,omitempty"`
}

// Equal reports whether two Settings represent the same effective configuration.
func (s Settings) Equal(o Settings) bool {
	a, b := s.resolve(), o.resolve()
	return a.linkPreview == b.linkPreview &&
		a.fetchFavicon == b.fetchFavicon &&
		a.fetchThumbnail == b.fetchThumbnail &&
		a.otpPreview == b.otpPreview &&
		a.colorPreview == b.colorPreview &&
		a.jsonPreview == b.jsonPreview &&
		a.qrPreview == b.qrPreview &&
		a.videoPreview == b.videoPreview &&
		a.archivePreview == b.archivePreview &&
		a.csvPreview == b.csvPreview &&
		a.spreadsheetPreview == b.spreadsheetPreview &&
		a.requestTimeoutSec == b.requestTimeoutSec &&
		slices.Equal(a.excludedDomains, b.excludedDomains)
}

// Normalized returns a canonical Settings value with all defaults materialized
// and excluded domains deduplicated and sorted, suitable for deep-equality checks.
func (s Settings) Normalized() Settings {
	r := s.resolve()
	lp, fav, thumb := r.linkPreview, r.fetchFavicon, r.fetchThumbnail
	otp, col, js, qr := r.otpPreview, r.colorPreview, r.jsonPreview, r.qrPreview
	vid, arch, csvP, sheet := r.videoPreview, r.archivePreview, r.csvPreview, r.spreadsheetPreview
	var domains []string
	if len(r.excludedDomains) > 0 {
		domains = slices.Clone(r.excludedDomains)
	}
	return Settings{
		LinkPreview:        &lp,
		FetchFavicon:       &fav,
		FetchThumbnail:     &thumb,
		OTPPreview:         &otp,
		ColorPreview:       &col,
		JSONPreview:        &js,
		QRPreview:          &qr,
		VideoPreview:       &vid,
		ArchivePreview:     &arch,
		CSVPreview:         &csvP,
		SpreadsheetPreview: &sheet,
		RequestTimeoutSec:  r.requestTimeoutSec,
		ExcludedDomains:    domains,
	}
}

// Validate checks bounds on user-supplied Smart Preview settings.
func (s Settings) Validate() error {
	if s.RequestTimeoutSec != 0 && (s.RequestTimeoutSec < MinTimeoutSec || s.RequestTimeoutSec > MaxTimeoutSec) {
		return errors.New("request_timeout_sec must be between 2 and 15")
	}
	if len(s.ExcludedDomains) > MaxExcludedRules {
		return errors.New("at most 64 excluded domains are allowed")
	}
	for _, raw := range s.ExcludedDomains {
		d := strings.TrimSpace(raw)
		if d == "" || len(d) > 253 || !utf8.ValidString(d) || strings.ContainsFunc(d, func(r rune) bool {
			return unicode.IsControl(r) || unicode.IsSpace(r)
		}) {
			return errors.New("invalid excluded domain entry")
		}
	}
	return nil
}

type resolvedSettings struct {
	linkPreview        bool
	fetchFavicon       bool
	fetchThumbnail     bool
	otpPreview         bool
	colorPreview       bool
	jsonPreview        bool
	qrPreview          bool
	videoPreview       bool
	archivePreview     bool
	csvPreview         bool
	spreadsheetPreview bool
	requestTimeoutSec  int
	excludedDomains    []string
}

func boolOrDefault(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

func (s Settings) resolve() resolvedSettings {
	timeout := s.RequestTimeoutSec
	if timeout == 0 {
		timeout = DefaultTimeoutSec
	}
	domains := make([]string, 0, len(s.ExcludedDomains))
	for _, d := range s.ExcludedDomains {
		d = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
		if d != "" && !slices.Contains(domains, d) {
			domains = append(domains, d)
		}
	}
	slices.Sort(domains)
	return resolvedSettings{
		linkPreview:        boolOrDefault(s.LinkPreview, true),
		fetchFavicon:       boolOrDefault(s.FetchFavicon, true),
		fetchThumbnail:     boolOrDefault(s.FetchThumbnail, true),
		otpPreview:         boolOrDefault(s.OTPPreview, true),
		colorPreview:       boolOrDefault(s.ColorPreview, true),
		jsonPreview:        boolOrDefault(s.JSONPreview, true),
		qrPreview:          boolOrDefault(s.QRPreview, true),
		videoPreview:       boolOrDefault(s.VideoPreview, true),
		archivePreview:     boolOrDefault(s.ArchivePreview, true),
		csvPreview:         boolOrDefault(s.CSVPreview, true),
		spreadsheetPreview: boolOrDefault(s.SpreadsheetPreview, true),
		requestTimeoutSec:  timeout,
		excludedDomains:    domains,
	}
}

// LinkPreviewEnabled reports whether URL link previewing is enabled.
func (s Settings) LinkPreviewEnabled() bool { return boolOrDefault(s.LinkPreview, true) }

// FetchFaviconEnabled reports whether site favicon fetching is enabled.
func (s Settings) FetchFaviconEnabled() bool { return boolOrDefault(s.FetchFavicon, true) }

// FetchThumbnailEnabled reports whether og:image / twitter:image fetching is enabled.
func (s Settings) FetchThumbnailEnabled() bool { return boolOrDefault(s.FetchThumbnail, true) }

// OTPPreviewEnabled reports whether verification code recognition is enabled.
func (s Settings) OTPPreviewEnabled() bool { return boolOrDefault(s.OTPPreview, true) }

// ColorPreviewEnabled reports whether color swatch preview is enabled.
func (s Settings) ColorPreviewEnabled() bool { return boolOrDefault(s.ColorPreview, true) }

// JSONPreviewEnabled reports whether structured JSON preview is enabled.
func (s Settings) JSONPreviewEnabled() bool { return boolOrDefault(s.JSONPreview, true) }

// QRPreviewEnabled reports whether image QR code decoding is enabled.
func (s Settings) QRPreviewEnabled() bool { return boolOrDefault(s.QRPreview, true) }

// VideoPreviewEnabled reports whether lightweight video container metadata preview is enabled.
func (s Settings) VideoPreviewEnabled() bool { return boolOrDefault(s.VideoPreview, true) }

// ArchivePreviewEnabled reports whether top-level archive inspection is enabled.
func (s Settings) ArchivePreviewEnabled() bool { return boolOrDefault(s.ArchivePreview, true) }

// CSVPreviewEnabled reports whether CSV/TSV table preview is enabled.
func (s Settings) CSVPreviewEnabled() bool { return boolOrDefault(s.CSVPreview, true) }

// SpreadsheetPreviewEnabled reports whether lightweight XLSX spreadsheet preview is enabled.
func (s Settings) SpreadsheetPreviewEnabled() bool { return boolOrDefault(s.SpreadsheetPreview, true) }

type providerOutput struct {
	searchDocs []plugin.EnrichmentSearchDoc
	addTags    []string
	annotation plugin.EnrichmentAnnotation
}

// provider is one built-in preview recognizer.
type provider interface {
	AnnotationType() string
	RequiredTags() []string
	Enabled(s resolvedSettings) bool
	Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, s resolvedSettings, allowLoopback bool) (providerOutput, bool, error)
}

// Plugin is the in-process Smart Preview enricher.
type Plugin struct {
	settings      resolvedSettings
	allowLoopback bool
	providers     []provider
}

// New validates settings and constructs the built-in Smart Preview plugin.
func New(s Settings) (*Plugin, error) {
	return newPlugin(s, false)
}

// NewForTest constructs Smart Preview with optional loopback access for local HTTP tests.
func NewForTest(s Settings, allowLoopback bool) (*Plugin, error) {
	return newPlugin(s, allowLoopback)
}

func newPlugin(s Settings, allowLoopback bool) (*Plugin, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &Plugin{
		settings:      s.resolve(),
		allowLoopback: allowLoopback,
		providers: []provider{
			linkPreviewProvider{},
			verificationCodeProvider{},
			colorPreviewProvider{},
			jsonPreviewProvider{},
			qrPreviewProvider{},
			videoPreviewProvider{},
			archivePreviewProvider{},
			csvPreviewProvider{},
			spreadsheetPreviewProvider{},
		},
	}, nil
}

func (p *Plugin) Spec() plugin.Spec {
	var anns []string
	for _, prov := range p.providers {
		ann := prov.AnnotationType()
		if !slices.Contains(anns, ann) {
			anns = append(anns, ann)
		}
	}
	return plugin.Spec{
		ID:           ID,
		Version:      "1.4.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapEnricher},
		Enricher: &plugin.EnricherSpec{
			Accepts: []string{"text", "image", "files"},
			Triggers: []string{
				plugin.EnrichTriggerOnCommit,
				plugin.EnrichTriggerOnDemand,
				plugin.EnrichTriggerManual,
			},
			Annotations: anns,
			TimeoutMS:   15000,
		},
	}
}

// EnrichmentContentLimit lets the engine skip oversized images before loading them.
func (*Plugin) EnrichmentContentLimit(kind string) int64 {
	if kind == "image" {
		return MaxQRImageBytes
	}
	return 0
}

func (*Plugin) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.preview takes no raw config map")
	}
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }
func (*Plugin) Close(context.Context) error { return nil }

func (p *Plugin) Enrich(ctx context.Context, c plugin.EnrichContext) error {
	item := c.Item()
	tags, hasTags := c.(interface{ HasHistoryTag(string) bool })
	var res plugin.EnrichmentResult
	var lastErr error
	matchedAny := false

	for _, prov := range p.providers {
		if !prov.Enabled(p.settings) {
			continue
		}
		if slices.ContainsFunc(prov.RequiredTags(), func(tag string) bool {
			return !hasTags || !tags.HasHistoryTag(tag)
		}) {
			continue
		}
		out, ok, err := prov.Enrich(ctx, item, c, p.settings, p.allowLoopback)
		if err != nil {
			lastErr = err
			continue
		}
		if !ok {
			continue
		}
		matchedAny = true
		res.SearchDocs = append(res.SearchDocs, out.searchDocs...)
		for _, t := range out.addTags {
			if !slices.Contains(res.AddTags, t) {
				res.AddTags = append(res.AddTags, t)
			}
		}
		if out.annotation.Type != "" && !slices.ContainsFunc(res.Annotations, func(a plugin.EnrichmentAnnotation) bool {
			return a.Type == out.annotation.Type
		}) {
			res.Annotations = append(res.Annotations, out.annotation)
		}
	}

	if matchedAny {
		res.Status = plugin.EnrichStatusOK
		return c.SetResult(res)
	}
	if lastErr != nil {
		return lastErr
	}
	return c.SetResult(plugin.EnrichmentResult{Status: plugin.EnrichStatusSkipped})
}
