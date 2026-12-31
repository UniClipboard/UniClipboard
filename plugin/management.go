package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

// ManagementOperation declares the instance-scoped management profile.
type ManagementOperation struct {
	ID       string `json:"id" toml:"id"`
	Label    string `json:"label" toml:"label"`
	Group    string `json:"group,omitempty" toml:"group"`
	Advanced bool   `json:"advanced,omitempty" toml:"advanced"`
	Channel  bool   `json:"channel,omitempty" toml:"channel"`
}

var managementName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ManagementDigest binds the profile and ordered definitions to the handshake.
func ManagementDigest(ops []ManagementOperation) string {
	if len(ops) == 0 {
		return ""
	}
	b, _ := json.Marshal(ops)
	sum := sha256.Sum256(append([]byte("instance-display-wait-v1:"), b...))
	return hex.EncodeToString(sum[:])
}

func ValidManagement(ops []ManagementOperation) bool {
	if len(ops) > 32 {
		return false
	}
	seen := map[string]bool{"identity": true, "approve": true, "policy": true, "pair": true, "forward": true}
	for _, op := range ops {
		if len(op.Group) > 160 || strings.IndexFunc(op.Group, unicode.IsControl) >= 0 || seen[op.ID] || !managementName.MatchString(op.ID) || strings.TrimSpace(op.Label) == "" || len(op.Label) > 160 || strings.IndexFunc(op.Label, unicode.IsControl) >= 0 {
			return false
		}
		seen[op.ID] = true
	}
	return true
}

// ManagementRequest carries only host-authorized fields to the handler.
type ManagementRequest struct {
	Method      string `json:"method"`
	Operation   string `json:"operation,omitempty"`
	Run         string `json:"run,omitempty"`
	Request     string `json:"request,omitempty"`
	Revision    uint64 `json:"revision,omitempty"`
	Step        string `json:"step,omitempty"`
	Acknowledge bool   `json:"acknowledge,omitempty"`
	Input       string `json:"input,omitempty"`
}

// ManagementResult carries transient display data only on a new display step.
// All display content requires a one-use reveal by the initiating shell.
type ManagementResult struct {
	Digits int  `json:"digits,omitempty"`
	Poll   bool `json:"poll,omitempty"`
	// Channel is consumed by Engine and never forwarded to shells.
	Channel    *ChannelCandidate `json:"channel,omitempty"`
	Available  []string          `json:"available,omitempty"`
	Status     string            `json:"status,omitempty"`
	Effect     string            `json:"effect,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Step       string            `json:"step,omitempty"`
	Text       string            `json:"text,omitempty"`
	QR         string            `json:"qr,omitempty"`
	Progress   int               `json:"progress,omitempty"`
	TTLSeconds int               `json:"ttl_seconds,omitempty"`
}

// ChannelCandidate identifies a provisional provider group within the calling instance.
type ChannelCandidate struct {
	Context []byte `json:"context"`
	Name    string `json:"name"`
}

// Manager is optional. Read must never initiate a mutation.
type Manager interface {
	Manage(context.Context, ManagementRequest) (ManagementResult, error)
}
