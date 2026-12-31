package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/plugin"
)

type managementState struct {
	sync.Mutex
	subjects map[api.PluginID]*managementSubject
	pairing  map[api.PluginID]bool
}

type managementSubject struct {
	file       string
	generation any
	revision   string
	runs       map[string]*managementRun
}

type managementRun struct {
	channelAllowed bool
	candidate      *plugin.ChannelCandidate
	pluginStep     string
	owner          [32]byte
	snapshot       api.ManagementSnapshot
	requests       map[string]plugin.ManagementRequest
	text, qr       string
	deadline       time.Time
	timer          *time.Timer
	pending        chan struct{}
}

func managementError(code api.Code) error {
	return &Error{Code: code, Message: "plugin management unavailable"}
}

// Reserve the same instance for legacy PairChannel and interactive enrollment,
// including the gap between remote completion and local authorization.
func (m *managementState) reservePairing(id api.PluginID) bool {
	m.Lock()
	defer m.Unlock()
	if m.pairing[id] {
		return false
	}
	if s := m.subjects[id]; s != nil {
		for _, r := range s.runs {
			if r.channelAllowed && (r.snapshot.Status == "running" || r.pending != nil) {
				return false
			}
		}
	}
	if m.pairing == nil {
		m.pairing = make(map[api.PluginID]bool)
	}
	m.pairing[id] = true
	return true
}

func (m *managementState) releasePairing(id api.PluginID) {
	m.Lock()
	defer m.Unlock()
	delete(m.pairing, id)
}

func (e *Engine) managementHandler(id api.PluginID) (plugin.Manager, any, []plugin.ManagementOperation) {
	_, slots := e.plugs.Snapshot()
	slot := slots.Find(id)
	if slot == nil {
		return nil, nil, nil
	}
	ops := slot.Plugin.Spec().Management
	if len(ops) == 0 {
		return nil, nil, nil
	}
	if proc, ok := slot.Plugin.(interface{ ManagementSession() (plugin.Manager, any) }); ok {
		handler, generation := proc.ManagementSession()
		return handler, generation, ops
	}
	handler, _ := slot.Plugin.(plugin.Manager)
	return handler, slot, ops
}

// ManagePlugin operates only on the active, authorized instance generation.
func (e *Engine) ManagePlugin(ctx context.Context, in api.ManagementCommand) (api.ManagementSnapshot, error) {
	return admitVal(ctx, e, lifecycle.AdmitMutation, func() (api.ManagementSnapshot, error) {
		return e.managePlugin(ctx, in)
	})
}

func (e *Engine) managePlugin(ctx context.Context, in api.ManagementCommand) (api.ManagementSnapshot, error) {
	var empty api.ManagementSnapshot
	if in.Profile != "instance-display-wait-v1" {
		return empty, managementError(api.CodeUnsupported)
	}
	if in.Input != "" && (in.Method != "submit" || len(in.Input) > 16) {
		return empty, managementError(api.CodeInvalidArgument)
	}
	if len(in.Authorization) < 32 || len(in.Authorization) > 128 {
		return empty, managementError(api.CodePermissionDenied)
	}
	handler, generation, ops := e.managementHandler(in.Instance)
	if handler == nil {
		return empty, managementError(api.CodeUnsupported)
	}
	m := &e.management
	m.Lock()
	defer m.Unlock()
	if _, current, _ := e.managementHandler(in.Instance); current != generation {
		return empty, managementError(api.CodeConflict)
	}
	subject, loadErr := m.subject(e.dataDir, in.Instance, generation)
	if loadErr != nil {
		return empty, loadErr
	}
	return e.manageSubject(ctx, in, subject, handler, ops)
}

// manageSubject holds the management lock except during calls and cancellation waits.
func (e *Engine) manageSubject(ctx context.Context, in api.ManagementCommand, subject *managementSubject, handler plugin.Manager, ops []plugin.ManagementOperation) (api.ManagementSnapshot, error) {
	var empty api.ManagementSnapshot
	m := &e.management
	generation := subject.generation
	if in.Method == "describe" {
		return e.describeManagement(ctx, in.Instance, subject, handler, ops)
	}
	if in.Method == "read" {
		if r := subject.runs[in.Run]; r != nil && r.owner == sha256.Sum256([]byte(in.Authorization)) && r.snapshot.Subject == in.Subject && r.snapshot.Status != "running" && time.Now().Before(r.deadline) {
			return r.snapshot, nil
		}
	}
	if subject.revision != in.Subject {
		return empty, managementError(api.CodeConflict)
	}
	if in.Method == "start" && m.pairing[in.Instance] && slices.ContainsFunc(ops, func(op plugin.ManagementOperation) bool { return op.ID == in.Operation && op.Channel }) {
		return empty, managementError(api.CodeConflict)
	}
	run, cached, err := m.admit(subject, in, ops)
	if err != nil || cached {
		return cachedManagement(run, err)
	}
	if in.Method == "read" && (run.snapshot.Kind != "wait" && !run.snapshot.Poll || run.pending != nil) {
		return run.snapshot, nil
	}
	if in.Method == "cancel" && run.pending != nil {
		done := run.pending
		m.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			m.Lock()
			return empty, managementError(api.CodeUnavailable)
		}
		m.Lock()
		if _, current, _ := e.managementHandler(in.Instance); current != generation || m.subjects[in.Instance] != subject {
			return empty, managementError(api.CodeConflict)
		}
		run, cached, err = m.admit(subject, in, ops)
		if err != nil || cached {
			return cachedManagement(run, err)
		}
	}
	if in.Method == "reveal" {
		return run.reveal(in.Revision)
	}
	return e.advanceManagement(ctx, in, handler, generation, run)
}

func (m *managementState) subject(root string, id api.PluginID, generation any) (*managementSubject, error) {
	if m.subjects == nil {
		m.subjects = make(map[api.PluginID]*managementSubject)
	}
	old := m.subjects[id]
	if old != nil && old.generation == generation {
		return old, nil
	}
	if old != nil {
		for _, r := range old.runs {
			r.interrupt()
		}
	}
	s := &managementSubject{generation: generation, revision: rand.Text(), runs: make(map[string]*managementRun)}
	if err := s.restore(root, id); err != nil {
		return nil, err
	}
	m.subjects[id] = s
	return s, nil
}

func cachedManagement(r *managementRun, err error) (api.ManagementSnapshot, error) {
	if err != nil {
		return api.ManagementSnapshot{}, err
	}
	return r.snapshot, nil
}

func (m *managementState) admit(s *managementSubject, in api.ManagementCommand, ops []plugin.ManagementOperation) (*managementRun, bool, error) {
	owner := sha256.Sum256([]byte(in.Authorization))
	if in.Method == "read" || in.Method == "reveal" {
		r := s.runs[in.Run]
		if r == nil || r.owner != owner || time.Now().After(r.deadline) {
			return nil, false, managementError(api.CodePermissionDenied)
		}
		return r, r.snapshot.Status != "running" && in.Method == "read", nil
	}
	if len(in.Request) < 1 || len(in.Request) > 128 {
		return nil, false, managementError(api.CodeInvalidArgument)
	}
	for _, r := range s.runs {
		if req, ok := r.requests[in.Request]; ok {
			if time.Now().After(r.deadline) {
				return nil, false, managementError(api.CodeResourceExpired)
			}
			if req != requestIdentity(in.ManagementRequest, owner) || r.owner != owner {
				return nil, false, managementError(api.CodeConflict)
			}
			return r, true, nil
		}
	}
	if in.Method == "start" {
		if !slices.ContainsFunc(ops, func(op plugin.ManagementOperation) bool { return op.ID == in.Operation }) || in.Run != "" {
			return nil, false, managementError(api.CodeUnsupported)
		}
		r, cached, err := m.start(s, owner)
		if err == nil {
			r.channelAllowed = slices.ContainsFunc(ops, func(op plugin.ManagementOperation) bool { return op.ID == in.Operation && op.Channel })
		}
		return r, cached, err
	}
	r := s.runs[in.Run]
	if r == nil || r.owner != owner || time.Now().After(r.deadline) {
		return nil, false, managementError(api.CodePermissionDenied)
	}
	if in.Method == "cancel" {
		return r, r.snapshot.Status != "running", nil
	}
	if r.snapshot.Status != "running" || in.Method != "submit" || !in.Acknowledge || !validSubmission(r.snapshot.ManagementResult, in.Input) || in.Step != r.snapshot.Step || in.Revision != r.snapshot.Revision {
		return nil, false, managementError(api.CodeConflict)
	}
	return r, false, nil
}

// Keep only an owner-bound digest of transient form input for retry checks.
func requestIdentity(req plugin.ManagementRequest, owner [32]byte) plugin.ManagementRequest {
	if req.Input != "" {
		h := sha256.Sum256(append(owner[:], req.Input...))
		req.Input = string(h[:])
	}
	return req
}

func validSubmission(step plugin.ManagementResult, input string) bool {
	if step.Kind == "form" {
		if len(input) != step.Digits || step.Digits < 1 || step.Digits > 16 {
			return false
		}
		for _, v := range input {
			if v < '0' || v > '9' {
				return false
			}
		}
		return true
	}
	return input == "" && (step.Kind == "register" || step.Kind == "confirm" || step.Kind == "display" && !step.Poll)
}

func (m *managementState) start(s *managementSubject, owner [32]byte) (*managementRun, bool, error) {
	active := 0
	for _, subject := range m.subjects {
		for id, r := range subject.runs {
			if r.snapshot.Status == "running" || r.pending != nil {
				if subject == s {
					return nil, false, managementError(api.CodeConflict)
				}
				active++
			} else if time.Now().After(r.deadline) {
				delete(subject.runs, id)
			}
		}
	}
	if len(s.runs) >= 256 {
		var oldest *managementRun
		for _, r := range s.runs {
			if oldest == nil || r.deadline.Before(oldest.deadline) {
				oldest = r
			}
		}
		delete(s.runs, oldest.snapshot.Run)
	}
	if active >= 32 {
		return nil, false, managementError(api.CodeResourceExhausted)
	}
	id := rand.Text()
	r := &managementRun{owner: owner, deadline: time.Now().Add(30 * time.Minute), requests: make(map[string]plugin.ManagementRequest)}
	r.snapshot = api.ManagementSnapshot{Run: id, Subject: s.revision, Revision: 1}
	r.snapshot.Status = "running"
	s.runs[id] = r
	if err := s.save(); err != nil {
		delete(s.runs, id)
		return nil, false, err
	}
	return r, false, nil
}

func (e *Engine) advanceManagement(ctx context.Context, in api.ManagementCommand, handler plugin.Manager, generation any, r *managementRun) (api.ManagementSnapshot, error) {
	var empty api.ManagementSnapshot
	if r.pending != nil || len(r.requests) >= 256 && in.Method == "submit" {
		return empty, managementError(api.CodeConflict)
	}
	if in.Method != "read" {
		r.requests[in.Request] = requestIdentity(in.ManagementRequest, r.owner)
	}
	r.pending = make(chan struct{})
	defer func() { close(r.pending); r.pending = nil }()
	req := plugin.ManagementRequest{Method: in.Method, Run: r.snapshot.Run, Request: in.Request, Revision: r.snapshot.Revision}
	if in.Method == "start" {
		req.Operation = in.Operation
	}
	if in.Method == "submit" {
		req.Step = r.pluginStep
		req.Acknowledge = true
		req.Input = in.Input
	}
	if r.candidate != nil {
		return e.finishRegistration(ctx, in, r, generation)
	}
	e.management.Unlock()
	result, err := callManagement(ctx, handler, req)
	e.management.Lock()
	_, current, _ := e.managementHandler(in.Instance)
	if current != generation || r.snapshot.Status != "running" || time.Now().After(r.deadline) {
		r.interrupt()
		return empty, managementError(api.CodeResourceExpired)
	}
	if err != nil || !validManagementResult(result) || req.Method == "cancel" && result.Status == "running" {
		r.interrupt()
		return r.snapshot, nil
	}
	if result.Channel != nil {
		c := result.Channel
		if !r.channelAllowed || result.Status != "succeeded" || req.Method == "cancel" || len(c.Context) == 0 || len(c.Context) > 256 || c.Name == "" || len(c.Name) > 256 {
			r.interrupt()
		} else {
			r.candidate = &plugin.ChannelCandidate{Context: slices.Clone(c.Context), Name: c.Name}
			result = plugin.ManagementResult{Status: "running", Kind: "confirm", Step: "register", Text: c.Name, TTLSeconds: 120}
		}
	}
	if r.snapshot.Status == "running" {
		if req.Method == "read" && result.Poll && result.Kind == r.snapshot.Kind && result.Step == r.pluginStep {
			return r.snapshot, nil
		}
		r.update(&e.management, result)
		if r.candidate != nil {
			r.snapshot.Kind = "register"
		}
	}
	if r.snapshot.Status != "running" || in.Method != "read" || result.Kind == "display" {
		if err := e.management.subjects[in.Instance].save(); err != nil {
			return empty, err
		}
	}
	return r.snapshot, nil
}

// A provider may propose a group but only a fresh host confirmation can publish it.
func (e *Engine) finishRegistration(ctx context.Context, in api.ManagementCommand, r *managementRun, generation any) (api.ManagementSnapshot, error) {
	c := r.candidate
	result := plugin.ManagementResult{Status: "cancelled", Effect: "remote"}
	if in.Method == "submit" {
		changes := &e.plugs.Registry().Changes
		e.management.Unlock()
		changes.Lock()
		e.management.Lock()
		defer changes.Unlock()
		_, current, _ := e.managementHandler(in.Instance)
		result.Status = "interrupted"
		if current != generation || r.snapshot.Status != "running" {
			r.interrupt()
			return api.ManagementSnapshot{}, managementError(api.CodeConflict)
		}
		if time.Now().Before(r.deadline) && ctx.Err() == nil {
			_, err := e.dev.AddChannel(api.AddChannelRequest{BackendID: in.Instance, RemoteContext: c.Context, ReportedName: c.Name}, e.obs.Generation(), false)
			if err == nil {
				result.Status = "succeeded"
			} else {
				result.Status = "failed"
			}
		}
	}
	r.candidate = nil

	r.update(&e.management, result)
	return r.snapshot, e.management.subjects[in.Instance].save()
}

func callManagement(ctx context.Context, h plugin.Manager, req plugin.ManagementRequest) (plugin.ManagementResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if req.Method == "start" {
		desc, err := h.Manage(ctx, plugin.ManagementRequest{Method: "describe"})
		if err != nil || !slices.Contains(desc.Available, req.Operation) {
			return plugin.ManagementResult{}, managementError(api.CodePermissionDenied)
		}
	}
	return h.Manage(ctx, req)
}

func validManagementResult(v plugin.ManagementResult) bool {
	if len(v.Text)+len(v.QR) > 65536 || len(v.QR) > 2048 || v.Progress < 0 || v.Progress > 100 || v.TTLSeconds < 0 || v.TTLSeconds > 1800 {
		return false
	}
	switch v.Status {
	case "running":
		if v.Kind != "form" && v.Digits != 0 {
			return false
		}
		if v.Kind == "wait" {
			return v.Text == "" && v.QR == "" && !v.Poll
		}
		if v.Step == "" || len(v.Step) > 64 {
			return false
		}
		switch v.Kind {
		case "display":
			return v.Text != "" || v.QR != ""
		case "confirm":
			return !v.Poll && v.Text != "" && len(v.Text) <= 512 && v.QR == ""
		case "form":
			return v.Text != "" && !v.Poll && v.Digits >= 1 && v.Digits <= 16 && v.QR == "" && len(v.Text) <= 512
		}
		return false
	case "failed", "succeeded", "cancelled", "interrupted":
		return slices.Contains([]string{"none", "local", "remote", "unknown"}, v.Effect)
	}
	return false
}

func (r *managementRun) interrupt() {
	r.candidate = nil

	if r.timer != nil {
		r.timer.Stop()
	}
	r.text, r.qr, r.pluginStep = "", "", ""
	if r.snapshot.Status == "running" {
		r.snapshot.ManagementResult = plugin.ManagementResult{Status: "interrupted", Effect: "unknown"}
		r.snapshot.Revision++
		r.snapshot.Expires = 0
		r.deadline = time.Now().Add(24 * time.Hour)
	}
}

func (r *managementRun) update(m *managementState, v plugin.ManagementResult) {
	if r.timer != nil {
		r.timer.Stop()
	}
	r.text, r.qr, r.pluginStep = "", "", ""
	r.snapshot.Revision++
	r.snapshot.ManagementResult = plugin.ManagementResult{Status: v.Status}
	if v.Status != "running" {
		r.snapshot.Effect = v.Effect
		r.snapshot.Expires = 0
		r.deadline = time.Now().Add(24 * time.Hour)
		return
	}
	if v.Kind == "display" || v.Kind == "form" || v.Kind == "confirm" {
		r.pluginStep = v.Step
		r.snapshot.Step = rand.Text()
		r.text, r.qr = v.Text, v.QR
		r.deadline = earlier(r.deadline, time.Now().Add(5*time.Minute))
	}
	if v.TTLSeconds > 0 {
		r.deadline = earlier(r.deadline, time.Now().Add(time.Duration(v.TTLSeconds)*time.Second))
	}
	r.snapshot.Expires = r.deadline.UnixMilli()
	r.snapshot.Kind, r.snapshot.Progress = v.Kind, v.Progress
	r.snapshot.Digits, r.snapshot.Poll = v.Digits, v.Poll

	r.timer = time.AfterFunc(time.Until(r.deadline), func() {
		m.Lock()
		defer m.Unlock()
		if !time.Now().Before(r.deadline) {
			r.interrupt()
		}
	})
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (r *managementRun) reveal(rev uint64) (api.ManagementSnapshot, error) {
	if r.snapshot.Revision != rev || time.Now().After(r.deadline) || r.text == "" && r.qr == "" {
		return api.ManagementSnapshot{}, managementError(api.CodeResourceExpired)
	}
	out := r.snapshot
	out.Text, out.QR = r.text, r.qr
	r.text, r.qr = "", ""
	return out, nil
}

func (e *Engine) describeManagement(ctx context.Context, id api.PluginID, subject *managementSubject, handler plugin.Manager, ops []plugin.ManagementOperation) (api.ManagementSnapshot, error) {
	m := &e.management

	m.Unlock()
	result, err := handler.Manage(ctx, plugin.ManagementRequest{Method: "describe"})
	m.Lock()
	_, current, _ := e.managementHandler(id)
	if err != nil || current != subject.generation {
		return api.ManagementSnapshot{}, managementError(api.CodeUnavailable)
	}
	out := api.ManagementSnapshot{Subject: subject.revision, Definitions: slices.Clone(ops)}
	for _, op := range ops {
		if slices.Contains(result.Available, op.ID) {
			out.Available = append(out.Available, op.ID)
		}
	}
	return out, nil
}
