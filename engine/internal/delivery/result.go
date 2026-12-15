package delivery

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
)

func targetResult(state api.TargetState) Result {
	switch state {
	case api.TargetQueued:
		return Queued
	case api.TargetSent:
		return Sent
	case api.TargetSuperseded:
		return Superseded
	default:
		if operations.Final(state) {
			return Failed
		}
		return Sending
	}
}

// Summary reduces a complete snapshot such as a restored send.
func Summary(statuses []operations.TargetStatus) Result {
	var c Counts
	for _, s := range statuses {
		c[targetResult(s.State)]++
	}
	return c.Result()
}
