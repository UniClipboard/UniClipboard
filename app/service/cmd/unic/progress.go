package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// humanBytes formats a byte count in binary units (B, KiB, MiB, GiB).
func humanBytes(n int64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	if n < 0 {
		n = 0
	}
	switch {
	case n >= gib:
		return fmt.Sprintf("%.2f GiB", float64(n)/gib)
	case n >= mib:
		return fmt.Sprintf("%.2f MiB", float64(n)/mib)
	case n >= kib:
		return fmt.Sprintf("%.2f KiB", float64(n)/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// progressLine renders an interactive single-line spinner or monotonic byte
// progress bar on stderr. When stderr is not a terminal (or disabled), it is a
// no-op so piped/JSON runs stay clean.
type progressLine struct {
	mu          sync.Mutex
	w           io.Writer
	interactive bool
	label       string
	sent        int64
	total       int64
	frame       int
	active      bool
	lastDraw    time.Time
}

func newProgressLine(interactive bool, label string) *progressLine {
	return &progressLine{
		w:           os.Stderr,
		interactive: interactive,
		label:       label,
	}
}

// Update advances the displayed progress monotonically and redraws if needed.
func (p *progressLine) Update(label string, sent, total int64) {
	if !p.interactive {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if label != "" {
		p.label = label
	}
	if sent > p.sent {
		p.sent = sent
	}
	if total > p.total {
		p.total = total
	}
	if p.total > 0 && p.sent > p.total {
		p.sent = p.total
	}
	now := time.Now()
	if p.active && now.Sub(p.lastDraw) < 80*time.Millisecond {
		return
	}
	p.lastDraw = now
	p.active = true
	p.frame++
	p.drawLocked()
}

func (p *progressLine) drawLocked() {
	spin := style(true, sCmd, spinFrames[p.frame%len(spinFrames)])
	if p.total <= 0 {
		_, _ = fmt.Fprintf(p.w, "\r\x1b[2K%s %s", spin, p.label)
		return
	}
	pct := min(int((p.sent*100)/p.total), 100)
	const width = 20
	filled := (pct * width) / 100
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	_, _ = fmt.Fprintf(p.w, "\r\x1b[2K%s %s [%s] %3d%% (%s / %s)",
		spin, p.label, bar, pct, humanBytes(p.sent), humanBytes(p.total))
}

// Clear erases the interactive progress line from stderr.
func (p *progressLine) Clear() {
	if !p.interactive {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active {
		return
	}
	_, _ = fmt.Fprint(p.w, "\r\x1b[2K")
	p.active = false
}

func newSendProgress(interactive bool) *progressLine {
	return newProgressLine(interactive, "Sending...")
}

// Animate keeps the line moving during blocking calls. Stop waits for the
// renderer before clearing the line so it cannot overwrite the result.
func (p *progressLine) Animate() func() {
	if !p.interactive {
		return func() {}
	}
	p.Update("", 0, 0) // Show the first frame before the first service call.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				p.Update("", 0, 0)
			}
		}
	})
	return sync.OnceFunc(func() {
		close(stop)
		wg.Wait()
		p.Clear()
	})
}
