package desktopui

func (d *viewState) startNearby() {
	l := d.live
	l.Devices.Discovery.Start(l.Context, l.Events.Post, func() { l.Events.Request(deviceFields) })
}

// DismissNearby closes a foreground-only pairing window when the host hides.
func (s *Desktop) DismissNearby() {
	if s.d.deviceTask == "nearby" {
		s.d.setDeviceTask("")
	}
}
