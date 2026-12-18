package mobile

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/uniclipboard/unic/engine/api"
)

// Nearby controls one foreground pairing window. Approval stays in ApproveDevice.
func (m *Engine) Nearby(reqJSON string) (string, error) {
	var req api.NearbyRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return "", wrapErr(errors.New("invalid nearby request"))
	}
	state, err := m.e.Nearby(context.Background(), req)
	if err != nil {
		return "", wrapErr(err)
	}
	if state.Peers == nil {
		state.Peers = []api.NearbyPeer{}
	}
	return marshalJSON(state)
}
