// Package settings owns one Desktop window's revision-checked preferences.
package settings

import (
	"context"
	"errors"
	"net/http"

	"github.com/BurntSushi/toml"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Session runs on the serial owner. Only Write.Save and Read.Load run on a
// worker. Service revisions are opaque hashes, so compare request identities
// when a refresh or reconnect can supersede an outstanding operation.
type Session struct {
	Editor
	Client    *api.Client
	display   model.Snapshot
	projected bool
	review    uint64
	saved     config.State
	pending   *Write
	version   uint64
	needsRead bool
	stackMode string
}

func New(saved config.State) *Session { return &Session{saved: saved} }

// Current is borrowed read-only. Pending intent can change the displayed
// controls, but only a service result can advance the revision.
func (s *Session) Current() *config.State {
	if s.pending != nil {
		return &s.pending.display
	}
	return &s.saved
}

// Observe accepts a fresh service snapshot from the session's metadata reader.
func (s *Session) Observe(saved config.State) {
	s.replaceSaved(saved)
	s.projected = false
	s.pending = nil
	s.stackMode = ""
	s.needsRead = false
	s.version++
}

// Recover fences replies from the previous service until its replacement
// publishes authoritative metadata.
func (s *Session) Recover() {
	s.projected = false
	s.pending = nil
	s.stackMode = ""
	s.needsRead = true
	s.version++
}

// Read binds an auxiliary refresh (for example after a plugin install) to
// the snapshot it started from. It must never regress a later write.
type Read struct {
	version uint64
	saved   config.State
}

func (s *Session) Read() Read { return Read{version: s.version} }

func (r *Read) Load(ctx context.Context, client *api.Client) {
	if saved, err := client.Config(ctx); err == nil {
		r.saved = saved
	}
}

func (s *Session) Accept(r Read) bool {
	if s.version != r.version || s.pending != nil || r.saved.Revision == "" {
		return false
	}
	s.Observe(r.saved)
	return true
}

// Write is an immutable, single-use request. Keep the relay key out of the
// optimistic projection even while the service is processing a replacement.
type Write struct {
	display  config.State
	relayKey *string
	instance *api.PluginInstanceCreate
}

func conflict() error {
	return &api.Error{Status: http.StatusConflict, Reason: "conflict", Message: "configuration changed"}
}

// Editor creates named edits only. It has no client or mutable state.
type Editor struct{}

func (s *Session) Prepare(intent model.Edit) (model.Write, error) {
	w, err := s.Begin(intent)
	if err != nil {
		return model.Write{}, err
	}
	client := s.Client
	return model.Write{Cancel: func() { s.Cancel(w) }, Save: func(ctx context.Context) func() error {
		result := w.Save(ctx, client)
		return func() error { return s.Finish(result) }
	}}, nil
}

func (s *Session) Begin(intent model.Edit) (*Write, error) {
	edit, ok := intent.(edit)
	if !ok {
		return nil, errors.New("missing configuration edit")
	}
	if s.pending != nil || s.needsRead || edit.matches != nil && !edit.matches(s) {
		return nil, conflict()
	}
	if edit.apply == nil && edit.relayKey == nil && edit.instance == nil {
		return nil, errors.New("missing configuration edit")
	}
	w := &Write{display: s.saved, relayKey: edit.relayKey, instance: edit.instance}
	if edit.apply != nil {
		edit.apply(&w.display.Config)
	}
	s.projected = false
	s.pending = w
	s.version++
	return w, nil
}

// Cancel releases an intent that the bounded job queue could not admit.
func (s *Session) Cancel(w *Write) {
	if s.pending == w {
		s.projected = false
		s.pending = nil
		s.stackMode = ""
	}
}

func (w *Write) encode() ([]byte, error) {
	cfg := w.display.Config
	if w.relayKey != nil {
		cfg.Sync.Relay.AccessKey = *w.relayKey
		if *w.relayKey == "" {
			// An omitted key preserves the secret on the service.
			return config.Set(cfg, "sync.relay.access_key", `""`)
		}
	}
	return toml.Marshal(cfg)
}

type Result struct {
	request   *Write
	saved     config.State
	err       error
	needsRead bool
}

// Save never retries a PUT. Conflicts and lost replies require a service
// read before another edit. The normal metadata reader owns retry on failure.
func (w *Write) Save(ctx context.Context, client *api.Client) Result {
	result := Result{request: w}
	if w.display.Revision == "" {
		result.err, result.needsRead = conflict(), true
		return result
	}
	if w.instance != nil {
		in := *w.instance
		in.Revision = w.display.Revision
		if _, err := client.CreatePluginInstance(ctx, in); err != nil {
			return w.reconcile(ctx, client, err)
		}
		// Creation returns plugin info only. The regular metadata refresh
		// must obtain the new revision before admitting another write.
		result.needsRead = true
		return result
	}
	raw, err := w.encode()
	if err != nil {
		result.err = err
		return result
	}
	state, err := client.SaveConfig(ctx, w.display.Revision, raw)
	if err == nil && state.Revision != "" {
		result.saved = state
		if state.ApplyError != "" {
			result.err = &api.Error{Reason: "config_apply_failed", Message: "saved but not applied"}
		}
		return result
	}
	if err == nil {
		err = errors.New("missing saved configuration revision")
	}
	return w.reconcile(ctx, client, err)
}

func (w *Write) reconcile(ctx context.Context, client *api.Client, err error) Result {
	result := Result{request: w, err: err}
	if reply, ok := errors.AsType[*api.Error](err); ok {
		switch {
		case reply.Status == http.StatusConflict:
			result.err = conflict()
		case reply.Status >= 400 && reply.Status < 500:
			return result
		}
	}
	if latest, readErr := client.Config(ctx); readErr == nil && latest.Revision != "" {
		result.saved = latest
	} else {
		result.needsRead = true
	}
	return result
}

// Finish publishes a saved revision even if applying it failed. A rejection
// only removes this request's pending projection. A late reply cannot replace
// an intervening observation or run success-only work.
func (s *Session) Finish(result Result) error {
	if s.pending == nil || s.pending != result.request {
		return conflict()
	}
	s.projected = false
	s.pending = nil
	s.version++
	s.needsRead = result.needsRead
	if result.err != nil {
		s.stackMode = ""
	}
	if result.saved.Revision != "" {
		s.replaceSaved(result.saved)
	}
	return result.err
}
