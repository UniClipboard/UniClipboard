package cuehelper

import engineapi "github.com/uniclipboard/unic/engine/api"

// ReceiveCueMinBytes is the minimum payload size for non-file inbound transfers
// to display the Receive Progress Cue (matches desktopui's 256 KiB threshold).
const ReceiveCueMinBytes = 256 * 1024

// ShouldShowReceiveCue reports whether an active inbound transfer warrants
// displaying the floating Receive Progress Cue.
func ShouldShowReceiveCue(r *engineapi.ReceiveOperation) bool {
	if r == nil || r.State != engineapi.ReceiveReceiving {
		return false
	}
	if r.FileCount > 0 || r.ContentKind == "file" || r.ContentKind == "directory" || r.ContentKind == "mixed" {
		return true
	}
	return r.Progress.TotalBytes >= ReceiveCueMinBytes
}
