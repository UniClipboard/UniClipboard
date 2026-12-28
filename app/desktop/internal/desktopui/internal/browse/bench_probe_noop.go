//go:build !bench_probe

package browse

func RegisterProbe(*View) {}
func NotifyProbe(*View)   {}
