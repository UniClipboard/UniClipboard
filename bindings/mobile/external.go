package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/engine/extapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/preferences"
)

// Only the foreground application starts with a clipboard host. Extensions,
// shortcuts and migration sessions use Start and cannot open a listener.
type mobileExternal struct {
	mu          sync.Mutex
	cfg         *config.ExternalAPI // changes also hold settingsMu for profile writers
	listenError string
	foreground  bool
	started     bool
	host        HostSink
	active      atomic.Pointer[mobileListener]
}

type mobileListener struct {
	service extapi.Service
	engine  *engine.Engine
	host    HostSink
	leases  sync.Map // imported mobile lease -> content ID until release
}

func (m *Engine) saveProfile(value engine.Settings) error {
	return saveSettingsAtomic(m.settingsPath, struct {
		engine.Settings
		External *config.ExternalAPI `json:"external_api,omitempty"`
	}{value, m.external.cfg})
}

// SubscribeHost shares one native proxy between normal events and clipboard
// requests. A plain subscriber cannot start or control the HTTP listener.
func (m *Engine) SubscribeHost(host HostSink) (string, error) {
	if m.extensionMode || host == nil {
		return "", errors.New("invalid clipboard host")
	}
	return m.subscribe(host, host)
}

func (m *Engine) stopExternal(closing bool) {
	x := &m.external
	x.mu.Lock()
	defer x.mu.Unlock()
	x.started = false
	if closing {
		x.host = nil
	}
	m.applyExternal()
}

func (m *Engine) setForeground(active bool) {
	x := &m.external
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.foreground != active {
		x.foreground = active
		m.applyExternal()
	}
}

// Called with external.mu. Retire the entire generation before replacing it.
// A failed bind keeps only the saved preference and sanitized status.
func (m *Engine) applyExternal() {
	x := &m.external
	if a := x.active.Swap(nil); a != nil {
		a.service.Close()
	}
	x.listenError = ""
	if !x.started || x.host == nil || !x.foreground || x.cfg == nil || !x.cfg.Enabled {
		return
	}
	if x.cfg.Validate() != nil {
		x.listenError = "invalid external API listener"
		return
	}
	a := &mobileListener{engine: m.e, host: x.host}
	a.service.Dir = m.dataDir
	a.service.ExplicitToken = true
	a.service.Attach(context.Background(), m.e, a)
	if err := a.service.Configure(preferences.ExternalAPI(*x.cfg)); err != nil {
		_, x.listenError = a.service.Status()
		a.service.Close()
		return
	}
	x.active.Store(a)
}

// ExternalAccess accepts status, explicit token commands or a complete setting.
// Secrets never enter the settings snapshot or event stream.
func (m *Engine) ExternalAccess(command string) (string, error) {
	x := &m.external
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.started || x.host == nil || !x.foreground {
		return "", errors.New("external access unavailable")
	}
	switch command {
	case "show", "rotate":
		s := &extapi.Service{Dir: m.dataDir}
		if a := x.active.Load(); a != nil {
			s = &a.service
		}
		if command == "rotate" {
			return s.RotateToken()
		}
		return s.EnsureToken()
	case "status":
	default:
		var next config.ExternalAPI
		if json.Unmarshal([]byte(command), &next) != nil || next.Validate() != nil {
			return "", errors.New("invalid external access settings")
		}
		next.Listening, next.ListenError = false, ""
		m.settingsMu.Lock()
		old := x.cfg
		x.cfg = &next
		err := m.saveProfile(m.redactedStoredSettingsLocked())
		if err != nil {
			x.cfg = old
		}
		m.settingsMu.Unlock()
		if err != nil {
			return "", errors.New("cannot save external access settings")
		}
		m.applyExternal()
	}
	cfg := config.Default().ExternalAPI
	if x.cfg != nil {
		cfg = *x.cfg
	}
	cfg.Listening, cfg.ListenError = false, x.listenError
	if a := x.active.Load(); a != nil {
		cfg.Listening, cfg.ListenError = a.service.Status()
	}
	return marshalJSON(cfg)
}

func (m *Engine) trackExternal(h api.ContentHandle) {
	if a := m.external.active.Load(); a != nil {
		a.leases.Store(h.LeaseID, h.Content.ID)
	}
}

func (m *Engine) publishObserved(lease api.LeaseID, origin string) {
	if a := m.external.active.Load(); a != nil {
		id, _ := a.leases.Load(lease)
		content, _ := id.(api.ContentID)
		a.service.PublishSystem(context.Background(), content, origin, "")
	}
}

func (m *Engine) publishReceived(ctx context.Context, refs []api.ObjectRef) {
	a := m.external.active.Load()
	if a == nil || len(refs) == 0 {
		return
	}
	rows, _ := m.e.ListReceived(ctx)
	for _, ref := range refs {
		for _, r := range rows {
			if ref.Type == "received" && ref.ID == string(r.ReceiptID) {
				a.service.PublishReceived(r)
				break
			}
		}
	}
}

// HostSink enqueues work on the existing native Engine queue. Never wait
// synchronously for that queue: it can itself be draining the HTTP server.
type HostSink interface {
	EventSink
	DispatchClipboard(request *ClipboardRequest)
	ClipboardAvailable() bool
}
type ClipboardRequest struct {
	ctx         context.Context
	lease, mime string
	payload     []byte
	result      chan clip.Snapshot
}

func (r *ClipboardRequest) Active() bool { return r.ctx.Err() == nil }

func (r *ClipboardRequest) Lease() string { return r.lease }

func (r *ClipboardRequest) Format() string { return r.mime }

func (r *ClipboardRequest) Payload() []byte { return r.payload }

func (r *ClipboardRequest) Complete(version, text, html string, png []byte) {
	snap := clip.Snapshot{CopyID: version}
	if text != "" {
		snap.Parts = append(snap.Parts, clip.Part{Format: clip.Text, Data: []byte(text)})
	}
	if html != "" {
		snap.Parts = append(snap.Parts, clip.Part{Format: clip.HTML, Data: []byte(html)})
	}
	if len(png) > 0 {
		snap.Parts = append(snap.Parts, clip.Part{Format: clip.PNG, Data: append([]byte(nil), png...)})
	}
	select {
	case r.result <- snap:
	default:
	}
}

func (a *mobileListener) ExternalSystemAvailable() bool { return a.host.ClipboardAvailable() }

func (a *mobileListener) dispatch(ctx context.Context, r *ClipboardRequest) (clip.Snapshot, error) {
	r.ctx = ctx
	r.result = make(chan clip.Snapshot, 1)
	a.host.DispatchClipboard(r)
	select {
	case <-ctx.Done():
		return clip.Snapshot{}, ctx.Err()
	case s := <-r.result:
		if s.CopyID == "" {
			return clip.Snapshot{}, &engine.Error{Code: api.CodeUnavailable}
		}
		return s, nil
	}
}

func (a *mobileListener) ExternalSystemSnapshot(ctx context.Context) (clip.Snapshot, error) {
	return a.dispatch(ctx, &ClipboardRequest{})
}

func (a *mobileListener) ExternalSystemCopy(ctx context.Context, content api.ContentID, id api.RequestID) (uint64, error) {
	h, err := a.engine.RetainContent(ctx, content)
	if err != nil {
		return 0, err
	}
	defer func() { _ = a.engine.ReleaseContent(context.Background(), h.LeaseID) }()
	// Both mobile hosts can verify just one text or PNG representation.
	// Reject before dispatch so the baseline, committed content and SSE metadata
	// cannot describe formats that the platform silently discarded.
	if len(h.Content.Parts) != 1 {
		return 0, &engine.Error{Code: api.CodeUnsupported}
	}
	p := h.Content.Parts[0]
	if p.Kind != api.PartRepresentation || (p.MIME != clip.Text && p.MIME != clip.PNG) {
		return 0, &engine.Error{Code: api.CodeUnsupported}
	}
	rd, err := a.engine.ReadContent(ctx, h.LeaseID, p.ID)
	if err != nil {
		return 0, err
	}
	data, err := io.ReadAll(rd)
	_ = rd.Close()
	if err != nil {
		return 0, err
	}
	_, err = a.dispatch(ctx, &ClipboardRequest{lease: string(h.LeaseID), mime: p.MIME, payload: data})
	if err != nil {
		return 0, err
	}
	return a.service.PublishSystem(ctx, content, "external", string(id)), nil
}
