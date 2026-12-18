//go:build unic_e2e

package lan

import (
	"sync/atomic"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Keep fault state out of production and scoped to one Engine.
type offerPin struct{ corrupt atomic.Bool }

func (p *offerPin) fingerprint(ep *landirect.Endpoint) string {
	pin := ep.Fingerprint()
	if !p.corrupt.Swap(false) {
		return pin
	}
	if pin[0] == 'A' {
		return "B" + pin[1:]
	}
	return "A" + pin[1:]
}

func (t *Transport) CorruptPinForE2E() bool { return t.pin.corrupt.CompareAndSwap(false, true) }

func (t *Transport) HoldFileReceiptForE2E() func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	in := t.files.incoming
	if in == nil || in.local == nil || in.local.ctx.Err() != nil {
		return nil
	}
	c := in.local
	select {
	case c.write <- struct{}{}:
		return func() { c.close(); <-c.write }
	default:
		return nil
	}
}
