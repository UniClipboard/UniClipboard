//go:build bench_probe

package desktopui

import "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

type BenchCacheSnapshot browse.BenchCacheSnapshot

func ObserveBenchOriginal(notify func(uint64, uint64, int, int)) { browse.ObserveBenchOriginal(notify) }
func ReadBenchCacheSnapshot() (BenchCacheSnapshot, bool) {
	snap, ok := browse.ReadBenchCacheSnapshot()
	return BenchCacheSnapshot(snap), ok
}
