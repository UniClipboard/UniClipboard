package syncdiag

import "time"

// RelayObserver admits only the current, non-billable metrics generation.
type RelayObserver interface {
	RelayEpoch() uint64
	RecordSync(Record)
}

// Relay carries only the finite node classification. Never retain an origin,
// session, transfer or receipt identifier in an observation.
type Relay struct {
	Observer RelayObserver
	Node     string
}

type RelaySpan struct {
	relay Relay
	epoch uint64
	start time.Time
}

func (r Relay) Start() (s RelaySpan) {
	if r.Observer == nil {
		return s
	}
	defer func() { _ = recover() }()
	if epoch := r.Observer.RelayEpoch(); epoch != 0 {
		s = RelaySpan{relay: r, epoch: epoch, start: time.Now()}
	}
	return s
}

func (s RelaySpan) End(phase, result string, bytes int64) {
	if s.epoch != 0 {
		s.Record(phase, result, bytes, time.Since(s.start))
	}
}

func (s RelaySpan) Record(phase, result string, bytes int64, d time.Duration) {
	if s.epoch == 0 {
		return
	}
	defer func() { _ = recover() }()
	s.relay.Observer.RecordSync(Record{Epoch: s.epoch, Kind: "relay", Node: s.relay.Node, Phase: phase, Result: result, Bytes: bytes, Duration: d})
}

func validRelay(r Record) bool {
	switch r.Node {
	case "global", "cn", "self_hosted", "unknown":
	default:
		return false
	}
	switch r.Result {
	case "succeeded", "failed", "timeout", "cancelled", "auth", "limited", "discarded", "deferred":
	default:
		return false
	}
	switch r.Phase {
	case "directory", "credential", "refresh", "queue", "create", "inline", "direct", "grant", "upload", "commit", "download", "decrypt", "receive", "apply", "store", "mixed", "connect", "disconnect", "heartbeat", "retry", "reconnect", "fallback", "publish":
		return true
	}
	return false
}
