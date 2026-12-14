package policy

import (
	"strings"

	"github.com/uniclipboard/unic/engine/internal/ids"
)

// Store owns the effective settings, default device name, and resource policy
// for one Engine instance. Access is serialized by Runtime's publication lock.
type Store struct {
	Settings  Settings
	DefName   string
	Resources ResourcePolicy
}

// SelfNameLocked returns the configured device name or the default name.
func (s *Store) SelfNameLocked() string {
	if n := strings.TrimSpace(s.Settings.DeviceName); n != "" {
		return n
	}
	return s.DefName
}

// BackendPolicyLocked returns the effective sync policy for id.
func (s *Store) BackendPolicyLocked(id ids.Plugin) BackendSyncPolicy {
	return s.Settings.BackendPolicy(id)
}
