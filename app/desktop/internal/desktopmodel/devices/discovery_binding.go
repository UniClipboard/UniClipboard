package devices

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// DiscoveryState is borrowed read-only on the serial owner.
type DiscoveryState struct {
	State desktopmodel.Nearby
}

type Discovery struct {
	*DiscoveryState
	DiscoveryActions
}

type DiscoveryActions interface {
	Stop()
	Close()
	Start(parent context.Context, post func(func()), refresh func())
	Reviewing(id string) bool
	Duplicates() bool
	Select(p engineapi.NearbyPeer)
}
