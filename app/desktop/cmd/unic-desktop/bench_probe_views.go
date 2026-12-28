//go:build bench_probe

package main

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
)

func init() { host.StartBenchProbe(benchCacheSampler) }

func benchCacheSampler(role string) func() any {
	desktopui.ObserveBenchOriginal(func(seq, selSeq uint64, w, h int) { host.WriteOriginalReady(role, seq, selSeq, w, h) })
	if role == "gui" || role == "quick-panel" {
		return sampleCacheOnMain
	}
	return nil
}

type cacheSampleResult struct {
	snap desktopui.BenchCacheSnapshot
	ok   bool
}

var cacheSampleInFlight atomic.Bool

func sampleCacheOnMain() any {
	if !cacheSampleInFlight.CompareAndSwap(false, true) {
		return nil
	}
	resCh := make(chan cacheSampleResult, 1)
	go func() {
		defer cacheSampleInFlight.Store(false)
		mygo.RunOnMain(func() {
			snap, ok := desktopui.ReadBenchCacheSnapshot()
			resCh <- cacheSampleResult{snap: snap, ok: ok}
		})
	}()
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case res := <-resCh:
		if res.ok {
			return res.snap
		}
		return nil
	case <-timer.C:
		return nil
	}
}
