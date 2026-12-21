package main

import "time"

// The isolated Desktop E2E build can shorten this window.
var panelIdleTimeout = time.Minute

// panelIdleLifetime uses the role dispatcher to serialize the timer with
// activation. The callback rechecks the deadline before committing to retirement.
type panelIdleLifetime struct {
	dispatch  func(func())
	canRetire func() bool
	retire    func()
	deadline  time.Time
	timer     *time.Timer
	retiring  bool
	keepAlive bool
}

func (p *panelIdleLifetime) touch() {
	if p.retiring || p.keepAlive {
		return
	}
	p.deadline = time.Now().Add(panelIdleTimeout)
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(panelIdleTimeout, func() { p.dispatch(p.expire) })
}

func (p *panelIdleLifetime) expire() {
	if p.retiring || p.keepAlive || p.deadline.IsZero() || time.Now().Before(p.deadline) || !p.canRetire() {
		return
	}
	p.stop()
	p.retire()
}

func (p *panelIdleLifetime) stop() {
	p.retiring = true
	if p.timer != nil {
		p.timer.Stop()
	}
}

func (p *panelIdleLifetime) setKeepAlive(keepAlive bool) {
	if p.retiring {
		return
	}
	p.keepAlive = keepAlive
	if keepAlive {
		p.deadline = time.Time{}
		if p.timer != nil {
			p.timer.Stop()
			p.timer = nil
		}
		return
	}
	p.touch()
}
