// Package receive owns the decision shared by routes of one incoming delivery.
package receive

import "sync/atomic"

// Outcome is the evidence available after a receive or a durable lookup.
// Only History permits a Relay consumption acknowledgement.
type Outcome uint8

const (
	Unconfirmed Outcome = iota
	Discarded
	Temporary
	History
	// Scheduling outcomes. Neither proves installation.
	Yielded
	Rejected
)

func Confirmed(history bool) Outcome {
	if history {
		return History
	}
	return Temporary
}

func (o Outcome) Committed() bool { return o == Temporary || o == History }

// Delivery orders installation, user discard and the optional shared
// discard record. The owner holds its commit lock across every transition.
// Body readers only need the atomic discard check.
type Delivery struct {
	state atomic.Uint32
	paths uint8
}

const (
	pending uint32 = iota
	installed
	discardRequested
	recordingDiscard
	discardRecorded
)

func (d *Delivery) Discarded() bool { return d.state.Load() >= discardRequested }

func (d *Delivery) discard() bool {
	switch d.state.Load() {
	case installed:
		return false
	case pending:
		d.state.Store(discardRequested)
	}
	return true
}

// Seal prevents a late discard. A consumption ACK still requires history proof.
func (d *Delivery) Seal() { d.state.Store(installed) }

// BeginDiscardRecord elects one writer even if both routes cancel together.
func (d *Delivery) BeginDiscardRecord() bool {
	if !d.discard() || d.state.Load() != discardRequested {
		return false
	}
	d.state.Store(recordingDiscard)
	return true
}

func (d *Delivery) EndDiscardRecord() { d.state.Store(discardRecorded) }

// Retain the delivery while a route holds it or its discard is being recorded.
func (d *Delivery) Releasable() bool {
	state := d.state.Load()
	return d.paths == 0 && state != discardRequested && state != recordingDiscard
}

func (d *Delivery) Release(path uint8) { d.paths &^= path }

// Route protects an operation from the start of body I/O. Relay discovers
// a shared delivery only after authenticating and decoding its inner header.
type Route struct {
	delivery atomic.Pointer[Delivery]
}

func NewRoute() *Route {
	r := &Route{}
	r.delivery.Store(&Delivery{})
	return r
}

// Join claims one transport path on a matching, non-discarded delivery.
func (r *Route) Join(shared *Delivery, path uint8) bool {
	if shared.paths&path != 0 {
		return false
	}
	shared.paths |= path
	r.delivery.Store(shared)
	return true
}

// Reject ends only this route. A policy refusal must not cancel a competing
// route that already passed admission.
func (r *Route) Reject() {
	if !r.Discarded() {
		d := &Delivery{}
		d.discard()
		r.delivery.Store(d)
	}
}

func (r *Route) Discarded() bool { return r.delivery.Load().Discarded() }
func (r *Route) Discard() bool   { return r.delivery.Load().discard() }
func (r *Route) Seal()           { r.delivery.Load().Seal() }
