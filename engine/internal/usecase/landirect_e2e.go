//go:build unic_e2e

package usecase

// LANDirectCandidatesForE2E exposes only the count of introduced devices to
// the daemon fault fixture.
func (e *Node) LANDirectCandidatesForE2E() int {
	var count int
	for _, b := range e.peerProcs {
		if b.lan != nil {
			count += len(b.lan.bridge.Candidates())
		}
	}
	return count
}

// LANDirectCorruptPinForE2E leaves an introduced address intact and replaces
// its expected TLS pin with a different, well-formed pin.
func (e *Node) LANDirectCorruptPinForE2E() bool {
	for _, b := range e.peerProcs {
		if b.lan != nil && b.lan.bridge.CorruptPinForE2E() {
			return true
		}
	}
	return false
}

// LANDirectHoldFileReceiptForE2E occupies the active inbound file control
// writer after offer admission. The returned action closes that connection
// and releases the slot. A subsequent result query can use a fresh connection.
func (e *Node) LANDirectHoldFileReceiptForE2E() func() {
	for _, b := range e.peerProcs {
		if b.lan != nil {
			if drop := b.lan.bridge.HoldFileReceiptForE2E(); drop != nil {
				return drop
			}
		}
	}
	return nil
}
