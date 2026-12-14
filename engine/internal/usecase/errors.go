package usecase

import (
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/rendezvous"
)

// codeFailure maps a rendezvous failure to the pairing code error classes.
func codeFailure(err error) (*fault.Error, bool) {
	switch rendezvous.ReasonOf(err) {
	case rendezvous.Incomplete:
		return fault.New(fault.Incomplete, "enter all 6 digits of the code"), true
	case rendezvous.Invalid:
		return fault.New(fault.Invalid, "that is not a unic pairing code"), true
	case rendezvous.Expired:
		return fault.New(fault.Expired, "this code has expired or was already used; ask for a new one"), true
	case rendezvous.RateLimited:
		e := fault.Retryable(fault.New(fault.RateLimited, "too many tries; wait a minute and try again"))
		e.RetryAfterMs = 60_000
		return e, true
	case rendezvous.Unavailable:
		return fault.Retryable(fault.New(fault.Unavailable, "the pairing code service is unavailable; pair with the full address instead")), true
	}
	return nil, false
}
