// Package syncdiag defines finite built-in transport observations. It has no
// Engine, transport implementation, exporter or plugin RPC dependency.
package syncdiag

import "time"

// Observer must return promptly. Record and Wake do no disk/network I/O.
// Epoch zero disables collection; a changed epoch discards prior baselines.
type Observer interface {
	SyncEpoch() uint64
	RecordSync(Record)
	WakeSync()
}

type Record struct {
	Epoch            uint64
	Kind             string
	Phase            string
	Direction        string
	Result           string
	Reason           string
	Expected         bool
	Duration         time.Duration
	WriteSlotWait    time.Duration
	BodyDuration     time.Duration
	AckWait          time.Duration
	ReceiptStage     string
	Path             string
	PathEnd          string
	DirectSamples    int
	DERPSamples      int
	PeerRelaySamples int
	UnknownSamples   int
	From             string
	To               string
	ContentKind      string
	Declared         int64
	Bytes            int64
}

// EndpointAdvertisement is a local-only, address-free tailcat advertisement
// observation. Counts are bounded before they enter a diagnostic archive.
type EndpointAdvertisement struct {
	Side          string
	EndpointCount int
	PeerCount     int
	SentCount     int
	ErrorCount    int
	DeferredCount int
}

func (r EndpointAdvertisement) Valid() bool {
	return (r.Side == "server" || r.Side == "client") &&
		r.EndpointCount >= 0 && r.EndpointCount <= 4096 &&
		r.PeerCount >= 0 && r.PeerCount <= 4096 &&
		r.SentCount >= 0 && r.SentCount <= r.PeerCount &&
		r.ErrorCount >= 0 && r.ErrorCount <= r.PeerCount &&
		r.DeferredCount >= 0 && r.DeferredCount <= r.PeerCount &&
		r.SentCount+r.ErrorCount+r.DeferredCount <= r.PeerCount
}

func LogEndpointAdvertisement(o Observer, r EndpointAdvertisement) {
	if logger, ok := o.(interface{ LogSyncEndpointAdvertisement(EndpointAdvertisement) }); ok {
		defer func() { _ = recover() }()
		logger.LogSyncEndpointAdvertisement(r)
	}
}

// LogConnection delivers a local connection record when the observer supports
// local logs. Its delivery is independent of the metrics epoch.
func LogConnection(o Observer, r Record) {
	if logger, ok := o.(interface{ LogSyncConnection(Record) }); ok {
		defer func() { _ = recover() }()
		logger.LogSyncConnection(r)
	}
}

// LogTransfer delivers a local transfer record when the observer supports
// local logs. Its delivery is independent of the metrics epoch.
func LogTransfer(o Observer, r Record) {
	if logger, ok := o.(interface{ LogSyncTransfer(Record) }); ok {
		defer func() { _ = recover() }()
		logger.LogSyncTransfer(r)
	}
}

func (r Record) ValidTransferLog() bool {
	if r.Duration < 0 || r.WriteSlotWait < 0 || r.BodyDuration < 0 || r.AckWait < 0 || r.Declared < 0 || r.Bytes < 0 {
		return false
	}
	if r.Direction != "incoming" && r.Direction != "outgoing" {
		return false
	}
	if !contentKind(r.ContentKind) || !Path(r.Path) {
		return false
	}
	if r.PathEnd != "" && !Path(r.PathEnd) {
		return false
	}
	if r.DirectSamples < 0 || r.DirectSamples > 86400 ||
		r.DERPSamples < 0 || r.DERPSamples > 86400 ||
		r.PeerRelaySamples < 0 || r.PeerRelaySamples > 86400 ||
		r.UnknownSamples < 0 || r.UnknownSamples > 86400 ||
		r.DirectSamples+r.DERPSamples+r.PeerRelaySamples+r.UnknownSamples > 86400 {
		return false
	}
	switch r.Result {
	case "succeeded", "failed", "cancelled":
	default:
		return false
	}
	if r.Reason != "" && !Reason(r.Reason) {
		return false
	}
	if r.ReceiptStage != "" {
		if r.Direction != "outgoing" {
			return false
		}
		switch r.ReceiptStage {
		case "remote_received", "remote_discarded", "local_written":
		default:
			return false
		}
	}
	return true
}

func (r Record) ValidConnectionLog() bool {
	if r.Duration < 0 || !Reason(r.Reason) || (r.Direction != "incoming" && r.Direction != "outgoing" && r.Direction != "none") {
		return false
	}
	if r.Path != "" && (!Path(r.Path) || (r.Phase != "direct_probe" && r.Phase != "direct_wait" && (r.Phase != "manual_check" || r.Result != "succeeded"))) {
		return false
	}
	switch r.Phase {
	case "network_start", "listener_start", "listener_end", "dial", "identity_handshake", "session_publish", "session_end", "manual_check", "network_changed", "direct_probe", "direct_wait":
	case "probe_ping_send", "probe_pong_send":
		if r.Direction != "outgoing" {
			return false
		}
	case "probe_ping_receive", "probe_pong_receive", "probe_pong_wait":
		if r.Direction != "incoming" {
			return false
		}
	default:
		return false
	}
	switch r.Result {
	case "started", "succeeded", "failed", "cancelled", "pending", "rejected", "superseded", "closed":
		return true
	}
	return false
}

func SizeClass(n int64) string {
	switch {
	case n < 0:
		return "unknown"
	case n == 0:
		return "empty"
	case n <= 64<<10:
		return "le_64k"
	case n <= 1<<20:
		return "le_1m"
	case n <= 16<<20:
		return "le_16m"
	default:
		return "gt_16m"
	}
}
func Path(v string) bool      { return v == "direct" || v == "derp" || v == "peer_relay" || v == "unknown" }
func KnownPath(v string) bool { return Path(v) && v != "unknown" }
func Reason(v string) bool {
	switch v {
	case "timeout", "cancellation", "unavailable", "invalid_address", "unusable_credentials", "identity_mismatch", "protocol_mismatch", "permission_rejection", "remote_close", "io_failure", "local_stop", "suspension", "revocation", "state_replacement", "unknown":
		return true
	}
	return false
}
func Valid(r Record) bool {
	if r.Epoch == 0 || r.Duration < 0 || r.Bytes < 0 || r.Declared < 0 {
		return false
	}
	direction := r.Direction == "incoming" || r.Direction == "outgoing"
	result := r.Result == "succeeded" || r.Result == "failed" || r.Result == "cancelled"
	switch r.Kind {
	case "connection":
		phase := (r.Phase == "network_start" && r.Direction == "none") || (r.Phase == "dial" && r.Direction == "outgoing") || (r.Phase == "identity_handshake" && direction)
		return phase && (result || ((r.Result == "pending" || r.Result == "rejected") && r.Phase == "identity_handshake")) && Reason(r.Reason)
	case "session":
		return Reason(r.Reason) && r.Expected == (r.Reason == "local_stop" || r.Reason == "suspension" || r.Reason == "revocation" || r.Reason == "state_replacement")
	case "exposure", "pending", "upgrade":
		return true
	case "recovery":
		return r.Result == "recovered" || r.Result == "abandoned" || r.Result == "interrupted"
	case "path":
		return direction && Path(r.Path)
	case "transition":
		return KnownPath(r.From) && KnownPath(r.To) && r.From != r.To
	case "transfer_size":
		return direction && contentKind(r.ContentKind)
	case "transfer":
		return direction && result && Path(r.Path)
	}
	return false
}
func contentKind(v string) bool {
	switch v {
	case "text", "image", "files", "mixed", "unknown":
		return true
	}
	return false
}
