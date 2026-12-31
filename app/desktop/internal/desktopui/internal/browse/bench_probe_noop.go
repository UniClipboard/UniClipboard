//go:build !bench_probe

package browse

import "github.com/egoist/mygo/ui"

func RegisterProbe(*View)           {}
func NotifyProbe(*View)             {}
func observeBenchBitmap(*ui.Bitmap) {}
