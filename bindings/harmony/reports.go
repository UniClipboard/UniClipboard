package main

import (
	"crypto/rand"
	"encoding/json"

	"github.com/uniclipboard/unic/bindings/mobile"
)

// host protects the foreground session. journal serializes owner file access
// across sessions, but cancellation must not wait for network I/O.
type reportSession struct {
	id     string
	token  *mobile.CancelToken
	client *mobile.SupportReports
}

func (s *session) cancelReports() {
	if s.reports != nil {
		s.reports.token.Cancel()
		s.reports = nil
	}
}

func (s *session) report(method, body string) (string, error) {
	var req struct {
		ID      string
		Version string
		Build   string
		Action  string
		Index   int
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return "", errInvalidArgument
	}
	if method == "reportAction" {
		s.journal.Lock()
		defer s.journal.Unlock()
	}
	host.Lock()
	if current != s {
		host.Unlock()
		return "", errInvalidArgument
	}
	if method == "reportsOpen" {
		defer host.Unlock()
		s.cancelReports()
		client := mobile.NewSupportReports(s.dataDir, s.dataDir, req.Version, req.Build)
		if client == nil {
			return "", errInvalidArgument
		}
		s.reports = &reportSession{rand.Text(), mobile.NewCancelToken(), client}
		return quoted(s.reports.id), nil
	}
	r := s.reports
	if r == nil || r.id != req.ID {
		host.Unlock()
		return "", errInvalidArgument
	}
	if method == "reportsClose" {
		s.cancelReports()
		host.Unlock()
		return "", nil
	}
	host.Unlock()
	switch req.Action {
	case "history":
		return r.client.History()
	case "prepare":
		return r.client.Prepare(r.token, s.engine)
	case "upload", "check", "retry", "delete":
		return r.client.Update(r.token, req.Action, req.Index)
	default:
		return "", errInvalidArgument
	}
}
