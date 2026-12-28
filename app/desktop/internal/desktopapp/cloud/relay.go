package cloud

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

func (s *Session) OfficialReady(relay model.Relay) bool {
	return port.ShowsQuota(relay) && relay.Enabled && (port.HasFallback(relay) || s.ActiveCredential())
}

// Toggle decides whether a direct settings write is sufficient or an
// account operation must succeed first.
func (s *Session) Toggle(relay *model.Relay, enabled bool) port.Operation {
	if enabled && !relay.Enabled && port.UsesOfficialRelay(*relay) && !s.ActiveCredential() && !port.HasFallback(*relay) {
		if s.SignedIn() {
			return port.Provision
		}
		return port.Login
	}
	relay.Enabled = enabled
	return port.Idle
}

func (s *Session) ChangeOrigin(relay *model.Relay, draft string) error {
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
	s.Failed, s.Err = port.Idle, nil
	s.clearUsage()
	relay.URL = origin
	relay.AccessKeySet = false
	if origin == "" && !s.SignedIn() && !relay.EnvAccessKeySet {
		relay.Enabled = false
	}
	return nil
}

func (s *Session) AccessKey(raw string) (model.Edit, port.KeyIssue) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return nil, port.MissingKey
	}
	if len(key) > 512 || strings.ContainsAny(key, "\r\n\x00") {
		return nil, port.InvalidKey
	}
	return settings.Editor{}.RelayKey(key), port.ValidKey
}
