package observability

import (
	"math"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

type perfTime struct {
	at   time.Time
	boot time.Duration
}

func perfNow() perfTime { return perfTime{time.Now(), perfBootElapsed()} }

func (t perfTime) wall() int64 { return t.at.UnixMilli() + perfWallOffsetMs() }

func (t perfTime) since(start perfTime, boot bool) time.Duration {
	if boot {
		return max(0, t.boot-start.boot)
	}
	return max(0, t.at.Sub(start.at))
}

// Keep both offset ranges. A boot clock failure switches the entire run,
// including points already stored, to Go monotonic time.
type perfOffsets struct {
	low, high int64
	set       bool
}

func (o *perfOffsets) observe(wall int64, elapsed time.Duration) {
	offset := wall - elapsed.Milliseconds()
	if !o.set {
		o.low, o.high, o.set = offset, offset, true
		return
	}
	o.low = min(o.low, offset)
	o.high = max(o.high, offset)
}

type perfClock struct {
	start            time.Time
	lastBoot         time.Duration
	fallback         bool
	bootWall, goWall perfOffsets
}

func (c *perfClock) now() perfTime {
	now := perfNow()
	if now.boot <= 0 || now.boot < c.lastBoot {
		c.fallback = true
	}
	c.lastBoot = now.boot
	return now
}

func (c *perfClock) elapsed(now perfTime) time.Duration {
	return max(0, now.at.Sub(c.start))
}

type perfProjection struct {
	run       string
	generated int64
	boot      bool
	now       perfTime
	goElapsed time.Duration
	padding   int64
}

func (c *perfClock) project(run string, generated int64) perfProjection {
	now := c.now()
	p := perfProjection{
		run: run, generated: generated, now: now, boot: !c.fallback,
		goElapsed: c.elapsed(now), padding: PerfInterval.Milliseconds(),
	}
	offsets, elapsed := c.goWall, p.goElapsed
	if p.boot && c.bootWall.set {
		offsets, elapsed = c.bootWall, now.boot
	}
	if offsets.set {
		offset := generated - elapsed.Milliseconds()
		p.padding += max(offset-offsets.low, offsets.high-offset)
	}
	return p
}

func (p perfProjection) bounds(since, until int64) (int64, int64) {
	return max(0, since-p.padding), min(until, math.MaxInt64-p.padding) + p.padding
}

func (p perfProjection) at(sample audit.PerfSample) int64 {
	if sample.RunID == p.run {
		if p.boot && sample.ElapsedNs > 0 && sample.ElapsedNs <= p.now.boot.Nanoseconds() {
			return p.generated - (p.now.boot - time.Duration(sample.ElapsedNs)).Milliseconds()
		}
		if sample.GoElapsedNs <= p.goElapsed.Nanoseconds() {
			return p.generated - (p.goElapsed - time.Duration(sample.GoElapsedNs)).Milliseconds()
		}
	}
	return sample.AtMs
}
