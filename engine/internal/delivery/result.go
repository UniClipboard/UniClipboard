package delivery

func targetResult(state TargetState) Result {
	switch state {
	case TargetQueued:
		return Queued
	case TargetSent:
		return Sent
	case TargetSuperseded:
		return Superseded
	default:
		if state.Final() {
			return Failed
		}
		return Sending
	}
}

// Summary reduces a complete snapshot such as a restored send.
func Summary(statuses []TargetStatus) Result {
	var c Counts
	for _, s := range statuses {
		c[targetResult(s.State)]++
	}
	return c.Result()
}
