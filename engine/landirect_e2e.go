//go:build unic_e2e

package engine

// LANDirectCandidatesForE2E exposes only the count of introduced devices to
// the daemon fault fixture.
func (e *Engine) LANDirectCandidatesForE2E() int {
	var count int
	for _, b := range e.pluginRegistry.peerBackends {
		if b.lan != nil {
			count += len(b.lan.candidatePeers())
		}
	}
	return count
}

// LANDirectCorruptPinForE2E leaves an introduced address intact and replaces
// its expected TLS pin with a different, well-formed pin.
func (e *Engine) LANDirectCorruptPinForE2E() bool {
	for _, b := range e.pluginRegistry.peerBackends {
		if b.lan != nil && b.lan.corruptPinForE2E() {
			return true
		}
	}
	return false
}

func (l *lanCoordinator) corruptPinForE2E() bool {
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

// LANDirectHoldFileReceiptForE2E occupies the active inbound file control
// writer after offer admission. The returned action closes that connection
// and releases the slot. A subsequent result query can use a fresh connection.
func (e *Engine) LANDirectHoldFileReceiptForE2E() func() {
	for _, b := range e.pluginRegistry.peerBackends {
		if b.lan != nil {
			if drop := b.lan.holdFileReceiptForE2E(); drop != nil {
				return drop
			}
		}
	}
	return nil
}

func (l *lanCoordinator) holdFileReceiptForE2E() func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, work := range l.active {
		c := key.local
		if c == nil || !work.inbound || c.ctx.Err() != nil {
			continue
		}
		select {
		case c.write <- struct{}{}:
			return func() {
				c.close()
				<-c.write
			}
		default:
		}
	}
	return nil
}
