package delivery

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine"
	engapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
)

var ErrDropUnavailable = errors.New("drop: device unavailable")

// SubmitDrop uses the same explicit submission and lost-reply reconciliation
// as history sends. Only a fresh snapshot or a retry of its history ID is valid.
// The caller owns observation, never the lifetime of an admitted transfer.
func SubmitDrop(ctx context.Context, client *api.Client, id string, snapshot clip.Snapshot, historyID string) (engine.SubmissionResult, error) {
	if id == "" || id == "local" || id == "all" || snapshot.Empty() != (historyID != "") {
		return engine.SubmissionResult{}, errors.New("drop: invalid selection")
	}
	st, err := client.Status(ctx)
	if err != nil {
		return engine.SubmissionResult{}, err
	}
	for _, peer := range st.Peers {
		if peer.ID != id || id == st.ID || (peer.Kind != "" && peer.Kind != "device") {
			continue
		}
		for _, binding := range peer.Bindings {
			if binding.State != engapi.BindingAuthorized || !binding.SyncEnabled {
				continue
			}
			in := api.SubmitInput{RequestID: wire.NewID(), DeviceIDs: []string{id}, Snapshot: snapshot, HistoryID: historyID, Async: true, SuppressCue: true}
			out, _, err := submit(ctx, ctx, client, in, nil)
			return out, err
		}
	}
	return engine.SubmissionResult{}, ErrDropUnavailable
}
