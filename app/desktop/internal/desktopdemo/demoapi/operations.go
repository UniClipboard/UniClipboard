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
	"github.com/uniclipboard/unic/plugin"
)

const uppercaseAction = "demo.text-tools/uppercase"

func (s *Server) registerOperations() {
	s.mux.HandleFunc("GET /v1/capabilities", readOnly(func() engineapi.Capabilities {
		formats := []string{"text/plain", "text/html", "image/png"}
		host := engineapi.HostCapabilities{ReadFormats: formats, WriteFormats: formats, ReadFiles: true, WriteFiles: true, Apply: engineapi.AbilityAvailable}
		return engineapi.Capabilities{Host: host, Effective: host, CoreFormats: formats}
	}))
	s.mux.HandleFunc("GET /v1/operations", s.listOperations)
	s.mux.HandleFunc("GET /v1/received", readOnly(func() []engineapi.ReceivedContent { return []engineapi.ReceivedContent{} }))
	s.mux.HandleFunc("GET /v1/operations/{id}", s.operation)
	s.mux.HandleFunc("POST /v1/operations/{id}/discard", s.discardOperation)
	s.mux.HandleFunc("GET /v1/actions", readOnly(func() []api.Action {
		return []api.Action{{
			Key: uppercaseAction, PluginID: "demo.text-tools", Title: "Uppercase",
			Accepts: []string{"text"}, Placements: []string{plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementQuickPanel},
		}}
	}))
	s.mux.HandleFunc("POST /v1/history/{id}/actions/{key...}", s.withRecord(s.runAction))
	s.mux.HandleFunc("POST /v1/submissions", s.submit)
	s.mux.HandleFunc("GET /v1/submissions/{id}", s.submission)
	s.mux.HandleFunc("DELETE /v1/submissions/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	var in api.SubmitInput
	if !decode(w, r, &in) {
		return
	}
	if previous, ok := s.submissions[engineapi.RequestID(in.RequestID)]; ok {
		reply(w, previous)
		return
	}
	if in.HistoryID != "" {
		s.sendHistory(w, in)
		return
	}
	text := ""
	for _, p := range in.Snapshot.Parts {
		if p.Format == "text/plain" {
			text = string(p.Data)
			break
		}
	}
	if text == "" {
		fail(w, http.StatusBadRequest, "demo submission requires text or a history item")
		return
	}
	row := s.addText(text, "explicit", "")
	result := s.commit(in.RequestID, row.ID)
	reply(w, result)
}

func (s *Server) sendHistory(w http.ResponseWriter, in api.SubmitInput) {
	index := slices.IndexFunc(s.history, func(row record) bool { return row.item.ID == in.HistoryID })
	if index < 0 {
		fail(w, http.StatusNotFound, "demo history item not found")
		return
	}
	result := s.commit(in.RequestID, in.HistoryID)
	if !in.LocalOnly {
		now := time.Now().UnixMilli()
		result.OperationID = engineapi.OperationID(fmt.Sprintf("demo-send-%d", s.nextID))
		result.SyncDisposition = engineapi.SyncQueued
		targets := make([]engine.TargetStatus, 0, len(in.DeviceIDs))
		for _, id := range in.DeviceIDs {
			targets = append(targets, engine.TargetStatus{
				PeerID: engineapi.DeviceID(id), TargetKind: engineapi.TargetDevice, TargetID: id, State: engineapi.TargetSent,
			})
		}
		s.operations = append(s.operations, engine.Operation{
			ID: result.OperationID, RequestID: result.RequestID, Kind: engineapi.OperationSend,
			HistoryID: result.HistoryID, CreatedAtMs: now, UpdatedAtMs: now, Phase: engineapi.PhaseCompleted,
			Targets: targets, Outcome: engineapi.OutcomeSuccess,
		})
		s.submissions[result.RequestID] = result
		s.changed("operations", "")
	}
	reply(w, result)
}

func (s *Server) addText(text, origin, pluginID string) api.HistoryItem {
	s.nextID++
	at := time.Now().UnixMilli()
	row := record{item: api.HistoryItem{
		ID: fmt.Sprintf("demo-item-%d", s.nextID), Kind: "text", Revision: 1, Origin: origin,
		PluginID: pluginID, CreatedAt: at, UpdatedAt: at, SyncState: "not_requested",
	}, preview: text}
	row.addPart("representation", "text/plain", "", []byte(text))
	s.history = slices.Insert(s.history, 0, row)
	s.historyRevision++
	s.changed("history", row.item.ID)
	return row.item
}

func (s *Server) commit(request, historyID string) engine.SubmissionResult {
	s.nextID++
	id := engineapi.RequestID(cmp.Or(request, fmt.Sprintf("demo-request-%d", s.nextID)))
	result := engine.SubmissionResult{
		RequestID: id, HistoryID: engineapi.HistoryID(historyID), Phase: engineapi.SubmissionCommitted, SyncDisposition: engineapi.SyncNotRequested,
	}
	s.submissions[id] = result
	return result
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request, row *record) {
	var input api.ActionInput
	if !decode(w, r, &input) {
		return
	}
	if r.PathValue("key") != uppercaseAction || row.item.Kind != "text" {
		fail(w, http.StatusBadRequest, "demo action unavailable for this item")
		return
	}
	if previous, ok := s.submissions[engineapi.RequestID(input.RequestID)]; ok {
		for _, saved := range s.history {
			if saved.item.ID == string(previous.HistoryID) {
				reply(w, api.ActionOutput{Item: saved.item, Submission: previous, Applied: input.Apply})
				return
			}
		}
		fail(w, http.StatusNotFound, "demo action result no longer exists")
		return
	}
	item := s.addText(strings.ToUpper(row.preview), "action", "demo.text-tools")
	reply(w, api.ActionOutput{Item: item, Submission: s.commit(input.RequestID, item.ID), Applied: input.Apply})
}

func (s *Server) listOperations(w http.ResponseWriter, r *http.Request) {
	out := []engine.Operation{}
	query := r.URL.Query()
	for _, op := range s.operations {
		if query.Get("active") == "true" && op.Done() {
			continue
		}
		if id := query.Get("history_id"); id == "" || id == string(op.HistoryID) {
			out = append(out, op)
		}
	}
	reply(w, out)
}

func (s *Server) operation(w http.ResponseWriter, r *http.Request) {
	for _, op := range s.operations {
		if string(op.ID) == r.PathValue("id") {
			reply(w, op)
			return
		}
	}
	fail(w, http.StatusNotFound, "demo operation not found")
}

func (s *Server) submission(w http.ResponseWriter, r *http.Request) {
	if out, ok := s.submissions[engineapi.RequestID(r.PathValue("id"))]; ok {
		reply(w, out)
		return
	}
	fail(w, http.StatusNotFound, "demo submission not found")
}

func (s *Server) discardOperation(w http.ResponseWriter, r *http.Request) {
	id := engineapi.OperationID(r.PathValue("id"))
	for i, op := range s.operations {
		if op.ID == id {
			s.operations = slices.Delete(s.operations, i, i+1)
			s.changed("operations", string(id))
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	fail(w, http.StatusNotFound, "demo receive operation not found")
}
