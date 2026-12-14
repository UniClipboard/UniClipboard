package policy

import (
	"strings"

	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// Store owns the effective settings, host capabilities, default device name,
// and resource policy for one Engine instance. Access is serialized by
// Runtime's publication lock.
type Store struct {
	Settings      Settings
	Host          lifecycle.HostCapabilities
	DefName       string
	Resources     ResourcePolicy
	MigrationMode bool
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

// CapturePolicyLocked returns the union of backend capture policies (or the
// default policy when no sync backends are installed).
func (s *Store) CapturePolicyLocked(backendIDs []ids.Plugin) BackendSyncPolicy {
	if len(backendIDs) == 0 {
		return DefaultBackendPolicy()
	}
	var out BackendSyncPolicy
	for _, id := range backendIDs {
		p := s.BackendPolicyLocked(id)
		out.Text = out.Text || p.Text
		out.Images = out.Images || p.Images
		out.Files = out.Files || p.Files
	}
	return out
}
