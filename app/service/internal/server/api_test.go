package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	config "github.com/uniclipboard/unic/internal/localconfig"
)

// fake is a Backend that records what the handler asked of it.
type fake struct {
	Backend
	approveID, approveFP string
	approval             Approval
	query                HistoryQuery
	delID                string
	delRev               uint64
	actID, actKey        string
	err                  error
	chanID               string
	chanUpd              ChannelUpdate
}

func (f *fake) Status(context.Context) (Status, error) { return Status{ID: "me"}, f.err }
func (f *fake) Pending(context.Context) ([]PendingPeer, error) {
	return nil, f.err
}
func (f *fake) Approve(_ context.Context, id string, approval Approval) (PeerStatus, error) {
	f.approveID, f.approveFP, f.approval = id, approval.Fingerprint, approval
	return PeerStatus{ID: id, Name: "n"}, f.err
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestListsAreNeverNull(t *testing.T) {
	h := Handler(&fake{}, config.Static(config.Default()))
	var st map[string]any
	rec := do(t, h, "GET", "/v1/status", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st["peers"] == nil || st["pending"] == nil {
		t.Fatalf("clients iterate these: %s", rec.Body)
	}
	if rec := do(t, h, "GET", "/v1/pending", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("pending = %s", rec.Body)
	}
}

func TestApproveCarriesTheFingerprintTheUserSaw(t *testing.T) {
	f := &fake{}
	h := Handler(f, config.Static(config.Default()))
	if rec := do(t, h, "POST", "/v1/pending/abc/approve", `{"fingerprint":"AAAA BBBB CCCC DDDD","revision":3,"bindings":[{"id":"path","revision":2}]}`); rec.Code != 200 {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if f.approveID != "abc" || f.approveFP != "AAAA BBBB CCCC DDDD" {
		t.Fatalf("backend got %q %q", f.approveID, f.approveFP)
	}
	if f.approval.Revision != 3 || len(f.approval.Bindings) != 1 || f.approval.Bindings[0].Revision != 2 {
		t.Fatalf("lost revisions: %+v", f.approval)
	}
	for _, body := range []string{"", "{", `{"fingerprint":"x"}`, `{"fingerprint":"x","revision":1,"bindings":[{"id":"p","revision":1}]} {}`} {
		if rec := do(t, h, "POST", "/v1/pending/abc/approve", body); rec.Code != 400 {
			t.Fatalf("accepted invalid approval %q: %d", body, rec.Code)
		}
	}
}

func TestBackendChoosesTheStatus(t *testing.T) {
	f := &fake{err: &Error{Message: "the fingerprint does not match", Status: 409}}
	h := Handler(f, config.Static(config.Default()))
	rec := do(t, h, "POST", "/v1/pending/abc/approve", `{"fingerprint":"x","revision":3,"bindings":[{"id":"path","revision":2}]}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "does not match") {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	f.err = &Error{Message: "expired", Reason: "expired", Status: 404}
	rec = do(t, h, "POST", "/v1/pending/abc/approve", `{"fingerprint":"x","revision":3,"bindings":[{"id":"path","revision":2}]}`)
	var body errBody
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != 404 || body.Reason != "expired" {
		t.Fatalf("reason lost: %d %+v", rec.Code, body)
	}
}

func (f *fake) ListHistory(_ context.Context, q HistoryQuery) (HistoryPage, error) {
	f.query = q
	return HistoryPage{}, f.err
}
func (f *fake) DeleteHistory(_ context.Context, id string, rev uint64) error {
	f.delID, f.delRev = id, rev
	return f.err
}

func TestHistoryRoutesPassQueryAndNeverReturnNull(t *testing.T) {
	f := &fake{}
	h := Handler(f, config.Static(config.Default()))
	rec := do(t, h, "GET", "/v1/history?limit=5&kind=text&kind=image&tag=a&device=d1&from=10&before=20&cursor=c", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	q := f.query
	if q.Limit != 5 || len(q.Kinds) != 2 || q.Tags[0] != "a" || q.DeviceID != "d1" || q.FromMs != 10 || q.BeforeMs != 20 || q.Cursor != "c" {
		t.Fatalf("query = %+v", q)
	}
	if rec := do(t, h, "GET", "/v1/history?limit=x", ""); rec.Code != 400 {
		t.Fatalf("bad limit = %d", rec.Code)
	}
	if rec := do(t, h, "DELETE", "/v1/history/abc", ""); rec.Code != 400 {
		t.Fatalf("delete without revision = %d", rec.Code)
	}
	if rec := do(t, h, "DELETE", "/v1/history/abc?revision=3", ""); rec.Code != 200 || f.delID != "abc" || f.delRev != 3 {
		t.Fatalf("delete = %d %q %d", rec.Code, f.delID, f.delRev)
	}
}

func (f *fake) Actions(context.Context) ([]Action, error) { return nil, f.err }
func (f *fake) RunAction(_ context.Context, id, key string) (HistoryItem, error) {
	f.actID, f.actKey = id, key
	return HistoryItem{ID: "new"}, f.err
}

func TestActionRoutes(t *testing.T) {
	f := &fake{}
	h := Handler(f, config.Static(config.Default()))
	if rec := do(t, h, "GET", "/v1/actions", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec := do(t, h, "POST", "/v1/history/abc/actions/example.texttools/upper", "")
	if rec.Code != 200 || f.actID != "abc" || f.actKey != "example.texttools/upper" || !strings.Contains(rec.Body.String(), `"id":"new"`) {
		t.Fatalf("%d %s %q %q", rec.Code, rec.Body, f.actID, f.actKey)
	}
}

func (f *fake) Candidates(context.Context) ([]Candidate, error) { return nil, f.err }
func (f *fake) PairCandidate(context.Context, string, string) (PairResult, error) {
	return PairResult{}, f.err
}
func (f *fake) IgnoreCandidate(context.Context, string, bool) error { return f.err }

func (f *fake) UpdateChannel(_ context.Context, id string, u ChannelUpdate) (PeerStatus, error) {
	f.chanID, f.chanUpd = id, u
	return PeerStatus{ID: id, Kind: "external", Revision: u.Revision + 1}, f.err
}
func (f *fake) RemoveChannel(_ context.Context, id string, rev int64) error {
	f.chanID, f.delRev = id, uint64(rev)
	return f.err
}

func TestChannelEndpoints(t *testing.T) {
	f := &fake{}
	h := Handler(f, config.Static(config.Default()))
	if rec := do(t, h, "PATCH", "/v1/channels/c1", `{"auto_apply":false}`); rec.Code != 400 {
		t.Fatalf("revision is required: %d", rec.Code)
	}
	rec := do(t, h, "PATCH", "/v1/channels/c1", `{"revision":3,"auto_apply":false}`)
	if rec.Code != 200 || f.chanID != "c1" || f.chanUpd.Revision != 3 || f.chanUpd.AutoApply == nil || *f.chanUpd.AutoApply {
		t.Fatalf("%d %s %+v", rec.Code, rec.Body, f.chanUpd)
	}
	if rec := do(t, h, "DELETE", "/v1/channels/c1", ""); rec.Code != 400 {
		t.Fatalf("revision is required: %d", rec.Code)
	}
	if rec := do(t, h, "DELETE", "/v1/channels/c1?revision=4", ""); rec.Code != 200 || f.delRev != 4 {
		t.Fatalf("%d %d", rec.Code, f.delRev)
	}
}

func (f *fake) ExportTicket(context.Context) (string, error) { return "secret-ticket", f.err }
func TestTicketRequiresExplicitExport(t *testing.T) {
	h := Handler(&fake{}, config.Static(config.Default()))
	st := do(t, h, "GET", "/v1/status", "")
	if strings.Contains(st.Body.String(), "ticket") || strings.Contains(st.Body.String(), "addr") {
		t.Fatal(st.Body.String())
	}
	rec := do(t, h, "POST", "/v1/pairing-ticket", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "secret-ticket") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

type statusFake struct {
	fake
	status Status
}

func (f *statusFake) Status(context.Context) (Status, error) { return f.status, f.err }

func TestStatusSerializesPeerProjectionFields(t *testing.T) {
	f := &statusFake{
		status: Status{
			ID:   "self-1",
			Name: "Self",
			Peers: []PeerStatus{
				{
					ID:           "dev-1",
					Name:         "Custom Name",
					UserName:     "Custom Name",
					ReportedName: "Reported Host",
					Fingerprint:  "AAAA BBBB CCCC DDDD",
					Connected:    true,
					Revision:     7,
				},
				{
					ID:           "ch-1",
					Name:         "WeType",
					UserName:     "My WeType",
					ReportedName: "WeType",
					Kind:         "external",
					BackendID:    "test.wx",
					Revision:     4,
					LastError:    "remove_failed",
				},
			},
		},
	}
	h := Handler(f, config.Static(config.Default()))
	rec := do(t, h, "GET", "/v1/status", "")
	if rec.Code != 200 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var got Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Peers) != 2 {
		t.Fatalf("peers = %+v", got.Peers)
	}
	dev := got.Peers[0]
	if dev.Fingerprint != "AAAA BBBB CCCC DDDD" || dev.UserName != "Custom Name" || dev.ReportedName != "Reported Host" || dev.Revision != 7 {
		t.Fatalf("device peer = %+v", dev)
	}
	ch := got.Peers[1]
	if ch.UserName != "My WeType" || ch.ReportedName != "WeType" || ch.LastError != "remove_failed" || ch.Revision != 4 {
		t.Fatalf("channel peer = %+v", ch)
	}

	// Ensure PairResult's own Fingerprint field still round-trips cleanly despite embedded PeerStatus.Fingerprint.
	rawPair, err := json.Marshal(PairResult{
		PeerStatus:  PeerStatus{ID: "dev-1", Name: "Peer"},
		Awaiting:    true,
		Fingerprint: "1111 2222 3333 4444",
	})
	if err != nil {
		t.Fatal(err)
	}
	var decodedPair PairResult
	if err := json.Unmarshal(rawPair, &decodedPair); err != nil {
		t.Fatal(err)
	}
	if decodedPair.Fingerprint != "1111 2222 3333 4444" || !decodedPair.Awaiting {
		t.Fatalf("pair result round-trip = %+v (%s)", decodedPair, rawPair)
	}
}

func TestLANApprovalHTTP(t *testing.T) {
	f := &fake{}
	h := Handler(f, config.Static(config.Default()))
	const path = "/v1/pending/abc/approve"
	if rec := do(t, h, "POST", path, `{"revision":3,"lan_action":"restore"}`); rec.Code != 400 {
		t.Fatal("manual restore must not bypass automatic discovery")
	}

	for _, body := range []string{
		`{"revision":3,"lan_request_id":"r","lan_action":"allow","bindings":[{"id":"path","revision":2}]}`,
		`{"revision":3,"lan_request_id":"r","lan_action":"rearm"}`,
		`{"revision":3,"lan_request_id":"r","lan_action":"cancel"}`,
		`{"revision":3,"lan_request_id":"r","lan_action":"reject"}`,
	} {
		if rec := do(t, h, "POST", path, body); rec.Code != 200 || f.approval.LANRequestID != "r" || f.approval.LANAction == "" || f.approval.Revision != 3 {
			t.Fatal("lost LAN decision")
		}
	}
	for _, body := range []string{
		`{"revision":3,"lan_request_id":"r","lan_action":"allow"}`,
		`{"revision":3,"lan_action":"reject"}`,
		`{"revision":3,"lan_action":"rearm"}`,
		`{"revision":3,"lan_action":"restore","lan_request_id":"r"}`,
		`{"revision":3,"lan_action":"restore","bindings":[{"id":"path","revision":2}]}`,
		`{"revision":3,"lan_request_id":"r","lan_action":"unknown"}`,
		`{"revision":3,"lan_request_id":"r","fingerprint":"x","bindings":[{"id":"path","revision":2}]}`,
	} {
		if rec := do(t, h, "POST", path, body); rec.Code != 400 {
			t.Fatal("incomplete LAN decision accepted")
		}
	}
}
