package wire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const (
	CapRelayHedge    = "relay_hedge_v1"
	HedgeControlType = "relay_hedge"
	HedgeMaxText     = 4 << 10
	HedgeMaxPNG      = 32 << 10
)

type HedgeControl struct {
	T        string `json:"t"`
	ID       string `json:"id"`
	View     string `json:"view,omitempty"`
	Nonce    string `json:"nonce,omitempty"`
	State    string `json:"state"`
	Consumed int64  `json:"consumed,omitempty"`
}

func HedgeEligible(mime string, size int64) bool {
	return size > 0 && (mime == "text/plain" && size <= HedgeMaxText || mime == "image/png" && size <= HedgeMaxPNG)
}

func (m Clip) HedgeEligible() bool {
	return len(m.Parts) == 1 && m.Parts[0].Kind == "fmt" && HedgeEligible(m.Parts[0].Name, m.Parts[0].Size)
}

// HedgeView binds the body hash and the immutable metadata shared by both routes.
func (m Clip) HedgeView() string {
	// Body framing is negotiated on the peer session. It can differ from
	// the encrypted Relay copy even for the same immutable content.
	m.Framed = false
	m.TraceParent = ""
	m.Hedged = true
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (m HedgeControl) Valid() bool {
	if m.T != HedgeControlType || m.ID == "" || len(m.ID) > 96 {
		return false
	}
	switch m.State {
	case "progress":
		return m.View == "" && m.Nonce == "" && m.Consumed > 0 && m.Consumed <= HedgeMaxPNG
	case "query", "pending", "unknown":
		return hexLength(m.View, 64) && hexLength(m.Nonce, 32) && m.Consumed == 0
	case "committed", "discarded":
		return hexLength(m.View, 64) && (m.Nonce == "" || hexLength(m.Nonce, 32)) && m.Consumed == 0
	default:
		return false
	}
}

func hexLength(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
