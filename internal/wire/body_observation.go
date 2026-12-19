package wire

import (
	"io"
	"time"
)

// BodyObservation measures successful payload writes only. It is owned by one
// clip send; headers and buffering overhead are excluded.
type BodyObservation struct {
	Bytes       int64
	PartIndex   int
	First, Last time.Time
	OnProgress  func(bytesSent int64, partIndex int)
}

func (o *BodyObservation) Duration() time.Duration {
	if o == nil || o.First.IsZero() {
		return 0
	}
	return o.Last.Sub(o.First)
}

type payloadWriter struct {
	w io.Writer
	o *BodyObservation
}

func (w payloadWriter) Write(p []byte) (int, error) {
	start := time.Now()
	n, err := w.w.Write(p)
	w.o.recordWrite(start, n)
	return n, err
}

func (o *BodyObservation) recordWrite(start time.Time, n int) {
	if o == nil {
		return
	}
	if o.First.IsZero() {
		o.First = start
	}
	o.Last = time.Now()
	o.Bytes += int64(n)
	if n > 0 && o.OnProgress != nil {
		o.OnProgress(o.Bytes, o.PartIndex)
	}
}
