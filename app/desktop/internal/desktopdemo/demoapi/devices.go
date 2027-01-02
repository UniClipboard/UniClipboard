package demoapi

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (s *Server) registerDevices() {
	s.mux.HandleFunc("GET /v1/status", readOnly(s.deviceStatus))
	s.mux.HandleFunc("POST /v1/devices/refresh", readOnly(s.deviceStatus))
	s.mux.HandleFunc("GET /v1/candidates", readOnly(func() []api.Candidate { return s.candidates }))
	s.mux.HandleFunc("POST /v1/candidates/{id}/ignore", s.ignoreCandidate)
	s.mux.HandleFunc("POST /v1/candidates/{id}/pair", s.pairCandidate)
	s.mux.HandleFunc("GET /v1/pending", readOnly(func() []api.PendingPeer { return s.status.Pending }))
	s.mux.HandleFunc("POST /v1/pending/{id}/approve", s.approve)
	s.mux.HandleFunc("POST /v1/pending/{id}/reject", s.reject)
	s.mux.HandleFunc("GET /v1/sync-backends", readOnly(func() []api.SyncBackendInfo { return s.backends }))
	s.mux.HandleFunc("GET /v1/code", readOnly(func() api.Code { return s.code }))
	s.mux.HandleFunc("POST /v1/code", s.createCode)
	s.mux.HandleFunc("DELETE /v1/code", s.cancelCode)
	s.mux.HandleFunc("POST /v1/pairing-ticket", readOnly(func() map[string]string { return map[string]string{"ticket": "unic-pair:demo-pairing-ticket"} }))
	s.mux.HandleFunc("POST /v1/peers", readOnly(s.simulatedPair))
	s.mux.HandleFunc("POST /v1/join", readOnly(s.simulatedPair))
	s.mux.HandleFunc("POST /v1/peers/{id}/reconnect", func(w http.ResponseWriter, r *http.Request) {
		p := s.peerFromRequest(w, r, false)
		var in struct {
			Revision int64 `json:"revision"`
		}
		if p == nil || !decode(w, r, &in) || !revisionOK(w, p.Revision, in.Revision) {
			return
		}
		p.Revision++
		s.changed("peers", p.ID)
		reply(w, p)
	})
	s.mux.HandleFunc("PATCH /v1/peers/{id}", s.editPeer)
	s.mux.HandleFunc("DELETE /v1/peers/{id}", s.deletePeer(false))
	s.mux.HandleFunc("POST /v1/channels", s.addChannel)
	s.mux.HandleFunc("POST /v1/channels/pair", s.pairChannel)
	s.mux.HandleFunc("PATCH /v1/channels/{id}", s.editChannel)
	s.mux.HandleFunc("DELETE /v1/channels/{id}", s.deletePeer(true))
	s.mux.HandleFunc("PATCH /v1/bindings/{id}", s.editBinding)
	s.mux.HandleFunc("DELETE /v1/bindings/{id}", s.deleteBinding)
}

func (s *Server) deviceStatus() api.Status { return s.status }

func (s *Server) peer(id string) *api.PeerStatus {
	i := slices.IndexFunc(s.status.Peers, func(p api.PeerStatus) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &s.status.Peers[i]
}

func (s *Server) peerFromRequest(w http.ResponseWriter, r *http.Request, channel bool) *api.PeerStatus {
	p := s.peer(r.PathValue("id"))
	if p == nil || (p.Kind == "external") != channel {
		fail(w, http.StatusNotFound, "demo peer not found")
		return nil
	}
	return p
}

func (s *Server) editPeer(w http.ResponseWriter, r *http.Request) {
	p := s.peerFromRequest(w, r, false)
	var update api.PeerRename
	if p == nil || !decode(w, r, &update) || !revisionOK(w, p.Revision, update.Revision) {
		return
	}
	p.Revision++
	p.UserName = strings.TrimSpace(update.Name)
	p.Name = cmp.Or(p.UserName, p.ReportedName)
	s.changed("peers", p.ID)
	reply(w, p)
}

func (s *Server) addChannel(w http.ResponseWriter, r *http.Request) {
	var input api.ChannelAdd
	if decode(w, r, &input) {
		reply(w, s.createChannel(input.BackendID, input.Name))
	}
}

func (s *Server) pairChannel(w http.ResponseWriter, r *http.Request) {
	var input api.ChannelPairRequest
	if decode(w, r, &input) {
		reply(w, s.createChannel(input.BackendID, "Preview channel"))
	}
}

func (s *Server) createChannel(backend, name string) api.PeerStatus {
	s.nextID++
	p := api.PeerStatus{
		ID: fmt.Sprintf("preview-channel-%d", s.nextID), Name: name,
		Kind: "external", BackendID: backend, Enabled: true, Revision: 1,
	}
	s.status.Peers = append(s.status.Peers, p)
	s.changed("peers", p.ID)
	return p
}

func (s *Server) editChannel(w http.ResponseWriter, r *http.Request) {
	p := s.peerFromRequest(w, r, true)
	var update api.ChannelUpdate
	if p == nil || !decode(w, r, &update) || !revisionOK(w, p.Revision, update.Revision) {
		return
	}
	if update.Name != nil {
		p.Name = *update.Name
	}
	if update.Enabled != nil {
		p.Enabled = *update.Enabled
	}
	if update.AutoApply != nil {
		p.AutoApply = *update.AutoApply
	}
	p.Revision++
	s.changed("channel", p.ID)
	s.changed("peers", p.ID)
	reply(w, p)
}

func (s *Server) deletePeer(channel bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.peerFromRequest(w, r, channel)
		if p == nil || (r.URL.Query().Has("revision") && !revisionOK(w, p.Revision, queryInt(r, "revision"))) {
			return
		}
		id := p.ID
		s.status.Peers = slices.DeleteFunc(s.status.Peers, func(peer api.PeerStatus) bool { return peer.ID == id })
		s.changed("peers", id)
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) binding(w http.ResponseWriter, id string) (*api.PeerStatus, int) {
	for i := range s.status.Peers {
		p := &s.status.Peers[i]
		if j := slices.IndexFunc(p.Bindings, func(b engineapi.DeviceBinding) bool { return b.ID == id }); j >= 0 {
			return p, j
		}
	}
	fail(w, http.StatusNotFound, "demo device binding not found")
	return nil, -1
}

func (s *Server) editBinding(w http.ResponseWriter, r *http.Request) {
	p, index := s.binding(w, r.PathValue("id"))
	if p == nil {
		return
	}
	b := &p.Bindings[index]
	var update api.BindingEdit
	if !decode(w, r, &update) || !revisionOK(w, b.Revision, update.Revision) {
		return
	}
	if update.Enabled != nil {
		b.SyncEnabled = *update.Enabled
	}
	if update.Policy != nil {
		b.Policy = *update.Policy
	}
	b.Revision++
	p.Revision++
	s.changed("peers", p.ID)
	reply(w, b)
}

func (s *Server) deleteBinding(w http.ResponseWriter, r *http.Request) {
	p, index := s.binding(w, r.PathValue("id"))
	if p == nil || !revisionOK(w, p.Bindings[index].Revision, queryInt(r, "revision")) {
		return
	}
	p.Bindings = slices.Delete(p.Bindings, index, index+1)
	p.Revision++
	s.changed("peers", p.ID)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) pendingIndex(w http.ResponseWriter, r *http.Request) int {
	index := slices.IndexFunc(s.status.Pending, func(p api.PendingPeer) bool { return p.ID == r.PathValue("id") })
	if index < 0 {
		fail(w, http.StatusNotFound, "demo pairing request not found")
	}
	return index
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	index := s.pendingIndex(w, r)
	if index < 0 {
		return
	}
	pending := s.status.Pending[index]
	var approval api.Approval
	if !decode(w, r, &approval) || !revisionOK(w, pending.Revision, approval.Revision) {
		return
	}
	if approval.Fingerprint != pending.Fingerprint || !slices.Equal(pending.Bindings, approval.Bindings) {
		fail(w, http.StatusConflict, "demo pairing request changed")
		return
	}
	p := s.peer(pending.ID)
	if p == nil {
		s.status.Peers = append(s.status.Peers, api.PeerStatus{
			ID: pending.ID, Name: pending.Name, ReportedName: pending.Name, Fingerprint: pending.Fingerprint,
		})
		p = &s.status.Peers[len(s.status.Peers)-1]
	}
	for _, path := range pending.Paths {
		path.State, path.SyncEnabled, path.Policy = "authorized", true, engine.DefaultBindingSyncPolicy()
		path.Revision++
		if i := slices.IndexFunc(p.Bindings, func(b engineapi.DeviceBinding) bool { return b.ID == path.ID }); i >= 0 {
			p.Bindings[i] = path
		} else {
			p.Bindings = append(p.Bindings, path)
		}
	}
	p.Revision++
	s.removePending(index)
	s.changed("peers", p.ID)
	reply(w, p)
}

func (s *Server) reject(w http.ResponseWriter, r *http.Request) {
	if index := s.pendingIndex(w, r); index >= 0 {
		s.removePending(index)
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) removePending(index int) {
	id := s.status.Pending[index].ID
	s.status.Pending = slices.Delete(s.status.Pending, index, index+1)
	s.changed("pending", id)
}

func (s *Server) candidate(w http.ResponseWriter, id string) *api.Candidate {
	index := slices.IndexFunc(s.candidates, func(c api.Candidate) bool { return c.ID == id })
	if index < 0 {
		fail(w, http.StatusNotFound, "demo candidate not found")
		return nil
	}
	return &s.candidates[index]
}

func (s *Server) ignoreCandidate(w http.ResponseWriter, r *http.Request) {
	c := s.candidate(w, r.PathValue("id"))
	var input struct{ Ignored bool }
	if c == nil || !decode(w, r, &input) {
		return
	}
	c.Ignored = input.Ignored
	s.changed("candidates", c.ID)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) pairCandidate(w http.ResponseWriter, r *http.Request) {
	if c := s.candidate(w, r.PathValue("id")); c != nil {
		c.Requested = true
		c.RequestedUntilMs = time.Now().Add(5 * time.Minute).UnixMilli()
		s.changed("candidates", c.ID)
		reply(w, api.PairResult{ID: c.ID, Name: c.Name, Awaiting: true})
	}
}

func (s *Server) simulatedPair() api.PairResult {
	return api.PairResult{ID: "preview-peer", Name: "Preview device", Awaiting: true}
}

func (s *Server) createCode(w http.ResponseWriter, _ *http.Request) {
	s.code = api.Code{Code: "482-913", ExpiresAtMs: time.Now().Add(5 * time.Minute).UnixMilli()}
	s.changed("code", "")
	reply(w, s.code)
}

func (s *Server) cancelCode(w http.ResponseWriter, _ *http.Request) {
	s.code = api.Code{}
	s.changed("code", "")
	w.WriteHeader(http.StatusOK)
}
