//go:build unic_e2e

package delivery

// LANDirectCandidatesForE2E exposes only the count of introduced devices to
// the daemon fault fixture.
func (s *Service) LANDirectCandidatesForE2E() int {
	var count int
	for _, b := range s.PeerProcs() {
		if b.lan != nil {
			count += len(b.lan.Transport.Candidates())
		}
	}
	return count
}

// LANDirectCorruptPinForE2E leaves an introduced address intact and replaces
// its expected TLS pin with a different, well-formed pin.
func (s *Service) LANDirectCorruptPinForE2E() bool {
	for _, b := range s.PeerProcs() {
		if b.lan != nil && b.lan.Transport.CorruptPinForE2E() {
			return true
		}
	}
	return false
}

// LANDirectHoldFileReceiptForE2E occupies the active inbound file control
// writer after offer admission. The returned action closes that connection
// and releases the slot. A subsequent result query can use a fresh connection.
func (s *Service) LANDirectHoldFileReceiptForE2E() func() {
	for _, b := range s.PeerProcs() {
		if b.lan != nil {
			if drop := b.lan.Transport.HoldFileReceiptForE2E(); drop != nil {
				return drop
			}
		}
	}
	return nil
}
