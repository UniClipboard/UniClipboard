package devices

import (
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// WithDirection changes one content kind or all three for a preset.
// Only the path switch can resume a paused binding.
func WithDirection(policy engineapi.BindingSyncPolicy, kind string, dir engineapi.SyncDirection) engineapi.BindingSyncPolicy {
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
	}
	return policy
}
