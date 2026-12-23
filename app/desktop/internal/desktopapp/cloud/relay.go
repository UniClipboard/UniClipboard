package cloud

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/relaycrypto"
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
func UsesOfficialRelay(relay config.RelaySync) bool {
	return strings.TrimSpace(relay.URL) == ""
}

func ShowsQuota(relay config.RelaySync) bool {
	return UsesOfficialRelay(relay) && (relay.OfficialMode == nil || *relay.OfficialMode)
}

func HasFallback(relay config.RelaySync) bool {
	return relay.AccessKeySet || relay.EnvAccessKeySet || strings.TrimSpace(relay.AccessKey) != ""
}

func (s *Session) OfficialReady(relay config.RelaySync) bool {
	return ShowsQuota(relay) && relay.Enabled && (HasFallback(relay) || s.ActiveCredential())
}

// Toggle decides whether a direct settings write is sufficient or an
// account operation must succeed first.
func (s *Session) Toggle(relay *config.RelaySync, enabled bool) Operation {
	if enabled && !relay.Enabled && UsesOfficialRelay(*relay) && !s.ActiveCredential() && !HasFallback(*relay) {
		if s.SignedIn() {
			return Provision
		}
		return Login
	}
	relay.Enabled = enabled
	return Idle
}

func (s *Session) ChangeOrigin(relay *config.RelaySync, draft string) error {
	origin := strings.TrimSpace(draft)
	if origin != "" {
		normalized, err := relaycrypto.NormalizeRelayOrigin(origin)
		if err != nil {
			return err
		}
		origin = normalized
	}
	if relay.URL == origin {
		return nil
	}
	s.Failed, s.Err = Idle, nil
	s.clearUsage()
	relay.URL = origin
	relay.AccessKeySet = false
	if origin == "" && !s.SignedIn() && !relay.EnvAccessKeySet {
		relay.Enabled = false
	}
	return nil
}

type KeyIssue uint8

const (
	ValidKey KeyIssue = iota
	MissingKey
	InvalidKey
)

func AccessKey(raw string) (settings.Edit, KeyIssue) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return settings.Edit{}, MissingKey
	}
	if len(key) > 512 || strings.ContainsAny(key, "\r\n\x00") {
		return settings.Edit{}, InvalidKey
	}
	return settings.RelayKey(key), ValidKey
}
