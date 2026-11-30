package main

import (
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
	return spec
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
