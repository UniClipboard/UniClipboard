// Package testdata embeds synthetic migration assets for test support.
package testdata

import "embed"

// Files contains the frozen v3 fixture and its reference image.
//
//go:embed v3.json pixel.png
var Files embed.FS
