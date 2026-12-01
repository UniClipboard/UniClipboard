package main

import (
	"context"
	"log"

	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/plugin"
)

type previewFixture struct {
	*builtinpreview.Plugin
}

func (p previewFixture) Spec() plugin.Spec {
	spec := p.Plugin.Spec()
	spec.ID = "e2e.preview"
	spec.Version = "1.0.0"
	spec.Enricher.Accepts = []string{"text"}
	spec.Enricher.RequiredTags = []string{plugin.TagLink}
	spec.Enricher.Annotations = []string{plugin.AnnotationLinkPreviewV1}
	return spec
}

type linkContext struct{ plugin.EnrichContext }

// The fixture declares the tag as required in its process manifest.
func (linkContext) HasHistoryTag(tag string) bool { return tag == plugin.TagLink }

func (p previewFixture) Enrich(ctx context.Context, c plugin.EnrichContext) error {
	return p.Plugin.Enrich(ctx, linkContext{c})
}

func main() {
	// Only the isolated acceptance fixture may fetch the loopback test page.
	off := false
	p, err := builtinpreview.NewForTest(builtinpreview.Settings{FetchFavicon: &off}, true)
	if err != nil {
		log.Fatal(err)
	}
	if err := plugin.Serve(previewFixture{p}); err != nil {
		log.Fatal(err)
	}
}
