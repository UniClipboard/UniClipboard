package observability

import "math"

type perfValue struct {
	cpu    float64
	memory uint64
}

func (v *perfValue) add(other perfValue) {
	v.cpu += other.cpu
	v.memory += other.memory
}

// Columns reference the selected series directly. No recorder-owned slice
// survives the visit and no row has to search the other rows for its values.
type perfColumn struct {
	at           int64
	count        int
	gap, missing bool
	values       map[*perfSeries]perfValue
}

func (c *perfColumn) add(s *perfSeries, v perfValue) {
	if v == (perfValue{}) {
		return
	}
	if c.values == nil {
		c.values = make(map[*perfSeries]perfValue)
	}
	sum := c.values[s]
	sum.add(v)
	c.values[s] = sum
}

type perfChart struct {
	columns []perfColumn
	width   int64
}

func (h *perfHistory) column(at int64, gap bool) *perfColumn {
	c := &h.chart
	short := h.out.Window == "15m" || h.out.Window == "1h"
	if c.width == 0 && !short && len(c.columns) == perfCapacity {
		c.reduce(h.since, h.until)
	}
	var col *perfColumn
	if c.width == 0 {
		c.columns = perfAppend(c.columns, perfColumn{at: at})
		col = &c.columns[len(c.columns)-1]
	} else {
		col = c.bucket(at)
	}
	if gap {
		col.gap = true
	} else {
		col.count++
	}
	return col
}

func (c *perfChart) bucket(at int64) *perfColumn {
	return &c.columns[(at-c.columns[0].at)/c.width]
}

// Switch only once, on the first position beyond the raw chart capacity.
// Statistics continue to consume every original sample.
func (c *perfChart) reduce(since, until int64) {
	raw := c.columns
	c.width = (until-since)/perfCapacity + 1
	c.columns = make([]perfColumn, (until-since)/c.width+1)
	for i := range c.columns {
		c.columns[i].at = since + int64(i)*c.width
	}
	for _, point := range raw {
		b := c.bucket(point.at)
		b.count += point.count
		b.gap = b.gap || point.gap
		b.missing = b.missing || point.missing
		for series, value := range point.values {
			b.add(series, value)
		}
	}
}

func (c *perfChart) render(out *PerfReport) {
	out.Resolution = c.width
	for i, col := range c.columns {
		out.Timestamps[i] = col.at
		if i > 0 {
			out.Timestamps[i] = max(out.Timestamps[i-1], col.at)
		}
		out.Gaps[i] = col.gap || col.count == 0
		out.MemoryGaps[i] = out.Gaps[i] || col.missing
		for series, v := range col.values {
			if c.width != 0 {
				v.cpu = perfRound(v.cpu / float64(col.count))
				v.memory = uint64(math.Round(float64(v.memory) / float64(col.count)))
			}
			series.row.CPU[i] = v.cpu
			if series.row.Memory != nil {
				series.row.Memory[i] = v.memory
			}
		}
	}
}

// Hosts with no reading in the selection keep their live value in observed
// raw positions only. The carried value never changes window statistics.
func (r *PerfSeries) carry(out *PerfReport) {
	for i, gap := range out.Gaps {
		if gap {
			continue
		}
		r.CPU[i] = r.Current.CPUPercent
		if r.Memory != nil && !out.MemoryGaps[i] {
			r.Memory[i] = r.Current.MemoryBytes
		}
	}
}
