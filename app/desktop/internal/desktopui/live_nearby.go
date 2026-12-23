package desktopui

func (d *viewState) startNearby() {
	l := d.live
	l.devices.Discovery.Start(l.ctx, l.client, l.post, func() { l.metadata.Request(deviceFields) })
}

// DismissNearby closes a foreground-only pairing window when the host hides.
func (s *Desktop) DismissNearby() {
	if s.d.deviceTask == "nearby" {
		s.d.setDeviceTask("")
	}
}
