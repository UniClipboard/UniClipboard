package engine

import "github.com/uniclipboard/unic/internal/relayclient"

func ConfigureRelayForTest(opts *Options, configure func(*relayclient.Config)) {
	opts.configureRelayClient = configure
}

func RelayRouteOriginForTest(e *Engine, peerID string) string {
	route, _ := e.deliv.Relay.RelayRoute(peerID)
	return route.RelayOrigin
}
