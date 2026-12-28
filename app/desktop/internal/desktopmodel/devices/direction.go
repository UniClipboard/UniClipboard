package devices

import (
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// WithDirection changes one content kind. A preset changes every kind and
// resumes a paused path only when the preset allows traffic.
func WithDirection(enabled bool, policy engineapi.BindingSyncPolicy, kind string, dir engineapi.SyncDirection) (*bool, engineapi.BindingSyncPolicy) {
	policy = policy.Normalized()
	switch kind {
	case "text":
		policy.Text = dir
	case "images":
		policy.Images = dir
	case "files":
		policy.Files = dir
	case "":
		policy = engineapi.BindingSyncPolicy{Text: dir, Images: dir, Files: dir}
		if !enabled && dir != engineapi.SyncDirectionDisabled {
			enabled = true
			return &enabled, policy
		}
	}
	return nil, policy
}
