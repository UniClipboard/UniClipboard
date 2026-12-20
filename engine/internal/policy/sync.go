// Package policy computes effective sync permissions, part selection, and
// automatic/hard transfer limits. Trust and reachability are independent of
// the content filters here.
package policy

import (
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/clip"
)

// Rules applies the runtime permission checks to a backend policy.
type Rules api.BackendSyncPolicy

type Flow string

const (
	Send    Flow = Flow(api.SyncDirectionSendOnly)
	Receive Flow = Flow(api.SyncDirectionReceiveOnly)
)

// PartInfo is the immutable metadata Policy inspects to decide eligibility.
type PartInfo struct {
	IsFile bool
	MIME   string
	Size   int64
}

// Limits holds hard transfer limits enforced independently of automatic rules.
type Limits struct {
	MaxTotalBytes            int64
	MaxFileBytes             int64
	CrossNetworkFileMaxBytes int64
}

func (f Flow) Permitted(direction api.SyncDirection) bool {
	return f == Send && direction.AllowsSend() || f == Receive && direction.AllowsReceive()
}

// Restrict can only narrow a backend policy. Explicit sends bypass the
// automatic binding filter, never the global or backend settings.
func (r Rules) Restrict(f Flow, binding api.BindingSyncPolicy) Rules {
	p := binding.Normalized()
	r.Text = r.Text && f.Permitted(p.Text)
	r.Images = r.Images && f.Permitted(p.Images)
	r.Files = r.Files && f.Permitted(p.Files)
	return r
}

// Allows decides whether a single part is permitted by these rules.
// Outgoing representations are validated formats. Incoming headers must
// apply the image switch even to an unrecognized image subtype.
func (r Rules) Allows(f Flow, file bool, mime string) bool {
	switch {
	case file || mime == directory.MIME:
		return r.Files
	case mime == "image/png" || clip.IsOriginalImage(mime) || f == Receive && strings.HasPrefix(mime, "image/"):
		return r.Images
	default:
		return r.Text
	}
}

// HasFiles reports whether any part represents a file or directory payload.
func HasFiles(parts []PartInfo) bool {
	for _, p := range parts {
		if p.IsFile || p.MIME == directory.MIME {
			return true
		}
	}
	return false
}

// ExceedsAutoFileLimit is Policy's sole threshold predicate for automatic file
// sends. Zero disables the automatic file cap.
func (r Rules) ExceedsAutoFileLimit(size int64) bool {
	return r.AutoFileMaxBytes > 0 && size > r.AutoFileMaxBytes
}

// AutoFilesTooLarge reports whether an automatic send exceeds AutoFileMaxBytes
// for any individual file or for a directory manifest's total file bytes.
func (r Rules) AutoFilesTooLarge(parts []PartInfo, isDirectory bool) bool {
	if r.AutoFileMaxBytes <= 0 {
		return false
	}
	var total int64
	for _, p := range parts {
		if p.IsFile {
			total += p.Size
			if r.ExceedsAutoFileLimit(p.Size) {
				return true
			}
		}
	}
	return isDirectory && r.ExceedsAutoFileLimit(total)
}

// CrossNetworkFilesTooLarge reports whether file or directory parts exceed the
// cross-network file budget.
func CrossNetworkFilesTooLarge(parts []PartInfo, maxBytes int64) bool {
	var total int64
	for _, p := range parts {
		if p.IsFile {
			if maxBytes == 0 || p.Size > maxBytes-total {
				return true
			}
			total += p.Size
		} else if p.MIME == directory.MIME && maxBytes == 0 {
			return true
		}
	}
	return false
}

// CrossNetworkFileLimitError returns the stable error for cross-network file limit violations.
func CrossNetworkFileLimitError() *fault.Error {
	return fault.New(api.CodeLimitExceeded, "files exceed the cross-network file limit")
}

// SelectParts returns the ordered indices of permitted parts. A blocked file
// group cannot degrade into a text-only send.
func (r Rules) SelectParts(f Flow, parts []PartInfo, originalAllowed func(string) bool) []int {
	if HasFiles(parts) && !r.Files {
		return nil
	}
	selected := make([]int, 0, len(parts))
	for i, p := range parts {
		if !r.Allows(f, p.IsFile, p.MIME) || (!p.IsFile && clip.IsOriginalImage(p.MIME) && (originalAllowed == nil || !originalAllowed(p.MIME))) {
			continue
		}
		selected = append(selected, i)
	}
	return selected
}

// CheckLimits enforces hard per-transfer and per-file size limits.
func CheckLimits(parts []PartInfo, totalBytes int64, lim Limits) *fault.Error {
	if totalBytes > lim.MaxTotalBytes {
		return fault.New(api.CodeLimitExceeded, "the content is over the configured size limit")
	}
	for _, p := range parts {
		if p.IsFile && p.Size > lim.MaxFileBytes {
			return fault.New(api.CodeLimitExceeded, "a file is over the configured size limit")
		}
	}
	return nil
}

// ValidatePlanned rechecks every planned part against current effective rules
// and hard limits before issuing bytes.
func ValidatePlanned(f Flow, effective Rules, parts []PartInfo, totalBytes int64, lim Limits, checkCrossNetwork bool, deniedMsg string) *fault.Error {
	for _, p := range parts {
		if !effective.Allows(f, p.IsFile, p.MIME) {
			return fault.New(api.CodeSyncDisabled, deniedMsg)
		}
	}
	if err := CheckLimits(parts, totalBytes, lim); err != nil {
		return err
	}
	if checkCrossNetwork && CrossNetworkFilesTooLarge(parts, lim.CrossNetworkFileMaxBytes) {
		return CrossNetworkFileLimitError()
	}
	return nil
}
