package submission

import (
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

// ProcessedContent adds outbound preparation state only to local submissions.
type ProcessedContent struct {
	*plugins.ProcessedContent
	CrossNetworkFileBlocked bool
	DirectoryPreparationErr *fault.Error
	CatchupCandidate        store.CatchupCandidate
	SendSequence            uint64
	ReconnectCatchup        delivery.CatchupSend
}

func auditOriginEntry(req SubmitRequest) (origin, entryType string) {
	switch {
	case req.action != nil:
		return "action", "action"
	case req.Origin == api.OriginClipboard:
		return "local_system", "observe"
	case req.Origin == originAutomatic:
		return "local_system", "automatic_text"
	default:
		return "explicit", "commit"
	}
}

func auditTriggerForRequest(req SubmitRequest) string {
	switch {
	case req.ReconnectCatchup:
		return audit.TriggerReconnectCatchup
	case req.Restored:
		return "restore"
	case req.History != "":
		return "history_send"
	case req.Origin == api.OriginExplicit:
		return "explicit"
	default:
		return "auto"
	}
}
