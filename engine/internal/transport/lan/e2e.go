//go:build unic_e2e

package lan

func (l *Transport) CorruptPinForE2E() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.candidates) != 1 {
		return false
	}
	for peer, c := range l.candidates {
		if c.CertFP == "" {
			return false
		}
		first := "A"
		if c.CertFP[0] == 'A' {
			first = "B"
		}
		c.CertFP = first + c.CertFP[1:]
		l.candidates[peer] = c
		return true
	}
	return false
}

func (l *Transport) HoldFileReceiptForE2E() func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	in := l.files.incoming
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
