//go:build !unic_client

package builtinpreview

import (
	"context"
	"errors"
	"slices"

	"github.com/uniclipboard/unic/plugin"
)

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
