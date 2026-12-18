//go:build !unic_e2e

package lan

import "github.com/uniclipboard/unic/internal/landirect"

// Production always advertises the data endpoint's own certificate.
type offerPin struct{}

func (*offerPin) fingerprint(ep *landirect.Endpoint) string { return ep.Fingerprint() }
