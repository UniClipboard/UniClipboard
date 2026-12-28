//go:build unic_e2e

package lan

import (
	"context"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type ApprovedE2E struct {
	Send   func(context.Context, rpc.Send, plugin.SendSource) (rpc.SendResult, error)
	Stop   func()
	Closed <-chan struct{}
}

// StartApprovedForE2E keeps both ends of a negotiated session on the same
// authenticated socket. No route selection or secondary dial is available.
func StartApprovedForE2E(ctx context.Context, session approvedSession, receiver clipReceiver) (ApprovedE2E, error) {
	d, err := startApproved(ctx, session, receiver)
	if err != nil {
		return ApprovedE2E{}, err
	}
	return ApprovedE2E{
		Send: func(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
			return d.send(ctx, msg, src, nil)
		},
		Stop: d.stopApproved, Closed: d.mux.CloseChan(),
	}, nil
}
