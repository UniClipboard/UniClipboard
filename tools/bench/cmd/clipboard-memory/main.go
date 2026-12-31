//go:build unic_e2e && (windows || linux || darwin)

// A dedicated process owns the private clipboard and its native allocations.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/internal/procmetrics"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	runtime.LockOSThread()
	debug.SetGCPercent(15)
	if os.Args[1] == "automatic" {
		if err := automatic(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "isolated clipboard measurement failed")
		os.Exit(1)
	}
}

type receipt struct {
	Width, Height   int
	Peak, Allocated uint64
	Samples         int
	Basis           string
}

type captureFixture struct {
	board         *nativeboard.Board
	width, height int
	digest        [32]byte
	cleanup       func()
}

func run() error {
	fixture, err := prepare()
	if err != nil {
		return err
	}
	defer fixture.cleanup()
	debug.FreeOSMemory()
	result := receipt{Width: fixture.width, Height: fixture.height, Basis: procmetrics.PerformanceMemoryBasis()}
	ready := make(chan struct{})
	done := make(chan struct{})
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			s := procmetrics.ReadPIDPerformanceSnapshot(os.Getpid())
			if s.MemoryStatus != procmetrics.StatusOK || s.MemoryFootprintBytes == 0 {
				if result.Samples == 0 {
					close(ready)
				}
				result.Samples = -1
				return
			}
			result.Peak = max(result.Peak, s.MemoryFootprintBytes)
			result.Samples++
			if result.Samples == 1 {
				close(ready)
			}
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	}()
	<-ready
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	snap, err := fixture.board.Read()
	runtime.ReadMemStats(&after)
	close(done)
	<-joined
	if err != nil || len(snap.Parts) != 1 || snap.Parts[0].Format != clip.PNG || result.Samples < 1 {
		return errors.New("invalid capture")
	}
	data := snap.Parts[0].Data
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != fixture.width || cfg.Height != fixture.height || sha256.Sum256(data) != fixture.digest {
		return errors.New("capture mismatch")
	}
	result.Allocated = after.TotalAlloc - before.TotalAlloc
	f, err := os.Create(os.Args[1])
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(result), f.Close())
}
