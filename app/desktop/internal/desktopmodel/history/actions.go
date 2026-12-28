package history

import (
	"context"
	"errors"
	"iter"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/localdata"
)

const ActionTimeout = 5*time.Minute + 30*time.Second

// ActionsFor keeps service order and emits each matching action once even
// when a menu combines multiple placements.
func ActionsFor(actions []localdata.Action, kind string, placements []string) iter.Seq[localdata.Action] {
	return func(yield func(localdata.Action) bool) {
		seen := make(map[string]bool)
		for _, action := range actions {
			if seen[action.Key] || !slices.Contains(action.Accepts, kind) {
				continue
			}
			if !slices.ContainsFunc(placements, func(p string) bool { return slices.Contains(action.Placements, p) }) {
				continue
			}
			seen[action.Key] = true
			if !yield(action) {
				return
			}
		}
	}
}

type ActionKind uint8

const (
	Committed ActionKind = iota
	Opened
	Notice
	Exported
	ExportCancelled
	Cancelled
	Failed
)

// ActionOutcome is scoped to one completion. Only the bounded presentation
// text and the requested one-time host effect survive the service response.
type ActionOutcome struct {
	Kind                                 ActionKind
	Err                                  error
	Notify                               bool
	HistoryID                            string
	Present, Select, Copied, ApplyFailed bool
	Text, URL                            string
	Truncated                            bool
	ExportPath                           string
	ExportImage                          bool
}

func CanReveal(item localdata.HistoryItem, enabled bool) bool {
	switch item.Kind {
	case "files", "directory", "directory_reference":
		return enabled && slices.ContainsFunc(item.Parts, func(part localdata.HistoryPart) bool { return part.Available })
	default:
		return false
	}
}

var (
	ErrImageCopyUnconfirmed = errors.New("image copy unconfirmed")
	ErrCopy                 = errors.New("history copy failed")
	ErrCopyUnsupported      = errors.New("history copy unsupported")
)

// Action is one accepted operation. Only its label, completion and explicit
// cancellation cross the window boundary.
type Action struct {
	Title, PluginID string
	Cancel          context.CancelFunc
	Execute         func(context.Context, string, func(string, string, string) (string, error)) ActionOutcome
	Finish          func(*ActionOutcome, func(string) error, func(string, string) error)
}
