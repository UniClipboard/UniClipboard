package engine

// StopNearbyListenerForTest leaves the admitted socket and grant intact.
// This method exists only on the package test binary.
func (e *Engine) StopNearbyListenerForTest(peer string) func() bool {
	e.rt.Lock()
	p := e.nearby.presence
	e.rt.Unlock()
	binding := e.deliv.Nearby.Snapshot()[peer]
	current := e.deliv.Nearby.Current(peer, binding)
	if p == nil || current == nil {
		return nil
	}
	p.Endpoint.StopAccepting()
	return func() bool { return e.deliv.Nearby.Current(peer, binding) == current }
}
