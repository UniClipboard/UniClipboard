package host

import (
	"testing"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// Exercise the existing service with the request shape used by Desktop Drop.
// All three clipboards and both network links are local test fixtures.
func TestDropExplicitHistoryWithoutClipboardWrite(t *testing.T) {
	a, b, c := newHost(t, false), newHost(t, false), newHost(t, false)
	pair(t, a, b)
	pair(t, a, c)
	a.board.user(text("original"))
	eventually(t, "initial copy", func() bool { return got(b) == "original" && got(c) == "original" })
	aw, cw := a.board.writes(), c.board.writes()
	send := func(in api.SubmitInput) string {
		t.Helper()
		in.DeviceIDs = []string{b.id}
		in.Async = true
		in.SuppressCue = true
		if _, err := a.n.Submit(bg, in); err != nil {
			t.Fatal("submission rejected")
		}
		var history string
		eventually(t, "one completed target", func() bool {
			out, err := a.n.Submission(bg, in.RequestID)
			if err != nil || out.OperationID == "" {
				return false
			}
			op, err := a.n.Operation(bg, string(out.OperationID))
			if err != nil || !op.Done() {
				return false
			}
			if len(op.Targets) != 1 || (op.Targets[0].TargetID != b.id && string(op.Targets[0].PeerID) != b.id) || string(op.RequestID) != in.RequestID {
				t.Fatal("wrong target or request")
			}
			history = string(out.HistoryID)
			return true
		})
		if record, err := a.n.GetHistory(bg, history); err != nil || history == "" || record.ID != history {
			t.Fatal("missing history")
		}
		if got(a) != "original" || got(c) != "original" || a.board.writes() != aw || c.board.writes() != cw {
			t.Fatal("local or unselected clipboard changed")
		}
		return history
	}
	id := send(api.SubmitInput{RequestID: "drop-first", Snapshot: text("sample")})
	eventually(t, "explicit copy", func() bool { return got(b) == "sample" })
	if send(api.SubmitInput{RequestID: "drop-retry", HistoryID: id}) != id {
		t.Fatal("retry created new history")
	}
}
