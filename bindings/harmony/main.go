// Package main exports the private, process-local HarmonyOS host entry point.
// The host owns profile lifetime. Engine owns device and content policy.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/bindings/mobile"
)

func main() {}

// lifecycle serializes profile replacement. host protects admission and the
// pending invitation only. Never hold host while calling Engine or a picker.
type session struct {
	engine     *mobile.Engine
	cacheDir   string
	dataDir    string
	reports    *reportSession
	journal    sync.Mutex
	calls      sync.WaitGroup
	invitation string
	creating   *mobile.CancelToken
}

var (
	lifecycle sync.Mutex
	host      sync.Mutex
	current   *session
	changed   atomic.Bool
	overflow  atomic.Bool
)

type events struct{}

func (events) OnEvent(string)          { changed.Store(true) }
func (events) OnResyncRequired(string) { overflow.Store(true); changed.Store(true) }

//export UnicRequest
func UnicRequest(method, body *C.char) *C.char {
	result, err := call(C.GoString(method), C.GoString(body))
	if err != nil {
		// Never propagate a system message, path, payload or ticket.
		var failure struct {
			Code string `json:"code"`
		}
		if json.Unmarshal([]byte(err.Error()), &failure) != nil || failure.Code == "" {
			failure.Code = "internal"
		}
		return C.CString(`{"error":` + quoted(failure.Code) + "}")
	}
	if result == "" {
		result = "null"
	}
	return C.CString(`{"value":` + result + "}")
}

func quoted(v string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var errInvalidArgument = errors.New(`{"code":"invalid_argument"}`)

func open(config string) (string, error) {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	host.Lock()
	existing := current
	host.Unlock()
	if existing != nil {
		return existing.engine.GetState()
	}
	var paths struct {
		CacheDir string `json:"cache_dir"`
		DataDir  string `json:"data_dir"`
	}
	if json.Unmarshal([]byte(config), &paths) != nil {
		return "", errInvalidArgument
	}
	m, err := mobile.NewEngine(config)
	if err != nil {
		return "", err
	}
	err = m.Start(nil)
	if err != nil {
		_ = m.Close(nil)
		return "", err
	}
	overflow.Store(false)
	snapshot, err := m.Subscribe(events{})
	if err != nil {
		_ = m.Close(nil)
		return "", err
	}
	host.Lock()
	current = &session{engine: m, cacheDir: paths.CacheDir, dataDir: paths.DataDir}
	host.Unlock()
	return snapshot, nil
}

func closeProfile() error {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	host.Lock()
	s := current
	current = nil
	if s != nil {
		s.cancelReports()
		s.cancelInvitation()
	}
	host.Unlock()
	if s == nil {
		return nil
	}
	s.calls.Wait()
	return s.engine.Close(nil)
}

// Called under host. A cancellation also fences work that the native worker
// pool has accepted but has not started yet.
func (s *session) cancelInvitation() {
	s.invitation = ""
	if s.creating != nil {
		s.creating.Cancel()
	}
}

func (s *session) reserve() (string, error) {
	host.Lock()
	defer host.Unlock()
	if current != s || s.invitation != "" || s.creating != nil {
		return "", errors.New(`{"code":"in_use"}`)
	}
	s.invitation = rand.Text()
	return quoted(s.invitation), nil
}

func (s *session) create(id string, qr bool) (string, error) {
	host.Lock()
	if id == "" || s.invitation != id || s.creating != nil {
		host.Unlock()
		return "", errors.New(`{"code":"cancelled"}`)
	}
	token := mobile.NewCancelToken()
	s.creating = token
	host.Unlock()
	var value string
	var err error
	if qr {
		value, err = s.engine.ExportPairingTicket(token)
	} else {
		value, err = s.engine.CreatePairingCode(token)
	}
	host.Lock()
	if s.invitation == id {
		s.creating = nil
		s.invitation = ""
		host.Unlock()
		return value, err
	}
	host.Unlock()
	// A server response can race cancellation after Engine has installed
	// the offer. Withdraw it before admitting a replacement.
	if err == nil {
		err = s.engine.CancelPairingCode()
	}
	host.Lock()
	s.creating = nil
	host.Unlock()
	if err != nil {
		return "", err
	}
	return "", errors.New(`{"code":"cancelled"}`)
}

func call(method, body string) (string, error) {
	switch method {
	case "open":
		return open(body)
	case "close":
		return "", closeProfile()
	}
	host.Lock()
	s := current
	if s == nil {
		host.Unlock()
		return "", errors.New(`{"code":"not_running"}`)
	}
	s.calls.Add(1)
	if method == "suspend" {
		s.cancelReports()
	}
	if method == "suspend" || method == "cancelCode" {
		s.cancelInvitation()
	}
	host.Unlock()
	if method == "saveFile" {
		return "", exportFile(s, body)
	}
	defer s.calls.Done()
	m := s.engine
	switch method {
	case "suspend":
		return "", m.SetRuntimeState("suspended")
	case "resume":
		return "", m.SetRuntimeState("active")
	case "network":
		return "", m.NotifyNetworkChanged()
	case "state":
		// Secondary views must not consume the main page's invalidation.
		return m.GetState()
	case "caps":
		return "", m.UpdateHostCapabilities(body)
	case "rename":
		return m.RenameDevice(body)
	case "poll":
		dirty := changed.Swap(false)
		if overflow.Swap(false) {
			snapshot, err := m.Subscribe(events{})
			if err != nil {
				overflow.Store(true)
			}
			return snapshot, err
		}
		if !dirty {
			return "", nil
		}
		snapshot, err := m.GetState()
		if err != nil {
			changed.Store(true)
		}
		return snapshot, err
	case "history":
		return m.ListHistory(body)
	case "fileCache":
		return m.GetFileCacheState()
	case "clearPreviews":
		return "", m.ClearHistoryPreviews()
	case "historyTags":
		return m.ListHistoryTags()
	case "search":
		return m.SearchHistory(nil, body)
	case "preview":
		return m.ReadHistoryTextPreview(body, 280)
	case "text":
		return m.ReadHistoryFullText(body, 16<<20)
	case "image":
		return m.ExportHistoryImagePreview(body)
	case "tags":
		return m.UpdateHistoryItem(body)
	case "folder":
		return m.ListHistoryFolder(body, 200)
	case "reportsOpen", "reportsClose", "reportAction":
		return s.report(method, body)
	case "diagnostics":
		return m.ExportDiagnosticArchive(body)
	case "stageShare":
		return m.StageHistoryExport(body, false)
	case "files":
		return m.HistoryFileMetadata(body)
	case "send":
		return m.ResendHistoryItem(nil, body)
	case "capture":
		return mobile.DecideImageCapture(body)
	case "commit":
		return commit(m, body)
	case "copy":
		return prepareCopy(m, body)
	case "finishCopy":
		return "", finishCopy(m, body)
	case "delete", "unpair":
		return "", remove(m, method, body)
	case "settings":
		return m.UpdateSettings(body)
	case "reserveInvitation":
		return s.reserve()
	case "createCode", "ticket":
		return s.create(body, method == "ticket")
	case "code":
		return m.GetPairingCode()
	case "cancelCode":
		return "", m.CancelPairingCode()
	case "joinCode", "joinTicket":
		var id string
		var err error
		if method == "joinCode" {
			id, err = m.JoinByCode(nil, body)
		} else {
			id, err = m.JoinByTicket(nil, body)
		}
		return quoted(id), err
	case "approve":
		return m.ApproveDevice(body)
	case "sync":
		return m.SetBindingSync(body)
	case "nearby":
		return m.Nearby(body)
	}
	return "", errInvalidArgument
}

func remove(m *mobile.Engine, method, body string) error {
	var req struct {
		ID       string `json:"id"`
		Revision string `json:"revision"`
		Expected int64  `json:"expected_revision"`
	}
	if json.Unmarshal([]byte(body), &req) != nil || req.ID == "" {
		return errInvalidArgument
	}
	if method == "delete" {
		return m.DeleteHistoryItem(req.ID, req.Revision)
	}
	return m.UnpairDevice(req.ID, req.Expected)
}
