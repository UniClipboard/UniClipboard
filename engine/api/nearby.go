package api

// NearbyRequest controls a foreground pairing window. Only open omits Window.
// Handle identifies a live observation and cannot be replaced by its label.
type NearbyRequest struct {
	Action string `json:"action"`
	Window string `json:"window,omitempty"`
	Handle string `json:"handle,omitempty"`
}

// NearbyPeer deliberately excludes addresses, keys and device names.
type NearbyPeer struct {
	Handle   string `json:"handle"`
	Instance string `json:"instance"`
	Label    string `json:"label"`
}

// NearbyState exposes a peer ID only after identity proof. Authorization
// still goes through DecideLAN with the displayed request and revisions.
type NearbyState struct {
	Window      string       `json:"window"`
	Label       string       `json:"label"`
	ExpiresAtMS int64        `json:"expires_at_ms"`
	Status      string       `json:"status"`
	Peers       []NearbyPeer `json:"peers"`
	PeerID      string       `json:"peer_id,omitempty"`
}
