package wire

const (
	MaxClipboardCatchupControl = 128
	ClipboardCatchupQuery      = "clipboard_catchup_query"
	ClipboardCatchupOffer      = "clipboard_catchup_offer"
	ClipboardCatchupRequest    = "clipboard_catchup_request"
)

// ClipboardCatchup is one control frame on an authenticated peer session.
// An empty offer reports that this session has no available candidate.
type ClipboardCatchup struct {
	T        string `json:"t"`
	ID       string `json:"id,omitempty"`
	Sequence uint64 `json:"sequence,omitempty"`
}

func IsClipboardCatchup(t string) bool {
	return t == ClipboardCatchupQuery || t == ClipboardCatchupOffer || t == ClipboardCatchupRequest
}

func (m ClipboardCatchup) Valid() bool {
	if m.T == ClipboardCatchupQuery || (m.T == ClipboardCatchupOffer && m.ID == "") {
		return m.ID == "" && m.Sequence == 0
	}
	return IsClipboardCatchup(m.T) && m.Sequence != 0 && validCatchupCandidateID(m.ID)
}

func validCatchupCandidateID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
