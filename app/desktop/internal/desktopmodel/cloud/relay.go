package cloud

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func ReadyCounts(peers []desktopmodel.Peer) (ready, total int) {
	for _, dev := range peers {
		authorized := false
		for _, b := range dev.Bindings {
			if b.InstanceID == string(engineapi.BackendTailcat) && b.State == "authorized" {
				authorized = true
				if b.RelayRouteReady {
					ready++
					break
				}
			}
		}
		if authorized {
			total++
		}
	}
	return ready, total
}

// The saved URL controls access-key editing. Only the service can tell us
// whether an environment override also suppresses official quota requests.
func UsesOfficialRelay(relay model.Relay) bool {
	return strings.TrimSpace(relay.URL) == ""
}

func ShowsQuota(relay model.Relay) bool {
	return UsesOfficialRelay(relay) && (relay.OfficialMode == nil || *relay.OfficialMode)
}

func HasFallback(relay model.Relay) bool {
	return relay.AccessKeySet || relay.EnvAccessKeySet
}

type KeyIssue uint8

const (
	ValidKey KeyIssue = iota
	MissingKey
	InvalidKey
)
