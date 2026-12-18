//go:build bench_probe && unic_helper

package main

// Helper emits runtime counters but owns no window caches.
func benchCacheSampler(string) func() any { return nil }
