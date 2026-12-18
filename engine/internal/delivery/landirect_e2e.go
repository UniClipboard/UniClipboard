//go:build unic_e2e

package delivery

func (s *Service) LANDirectCorruptPinForE2E() bool {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.lanBackend != nil && s.lanBackend.Transport.CorruptPinForE2E()
}

// LANDirectHoldFileReceiptForE2E holds the active approved stream only.
func (s *Service) LANDirectHoldFileReceiptForE2E() func() {
	s.rt.Lock()
	b := s.lanBackend
	s.rt.Unlock()
	if b == nil {
		return nil
	}
	return b.Transport.HoldFileReceiptForE2E()
}
