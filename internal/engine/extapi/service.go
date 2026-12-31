package extapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/engine/exttoken"
	"github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/internal/profilewatch"
)

// Service serializes listener replacement, status and token commands.
// Embed it by value and set Dir before exposing the host to callers.
type Service struct {
	Dir string
	// ExplicitToken leaves a missing credential absent until an owner command.
	ExplicitToken bool
	mu            sync.Mutex
	ctx           context.Context
	engine        *engine.Engine
	adapter       Adapter
	closed        bool
	active        *generation
	lastError     string
	handler       atomic.Pointer[Handler]
}

// Attach enables configuration once the host has started its Engine.
func (s *Service) Attach(ctx context.Context, e *engine.Engine, adapter Adapter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil {
		s.ctx, s.engine, s.adapter = ctx, e, adapter
	}
}

type generation struct {
	config   preferences.ExternalAPI
	server   *http.Server
	dispatch *dispatcher
	done     chan struct{}
	staging  string
	handler  *Handler
	dir      string
	watcher  *profilewatch.FileWatcher
	watched  chan struct{}

	mu       sync.Mutex
	requests sync.WaitGroup
	closed   bool
	token    string
	revoked  chan struct{}
}

// Configure applies a validated profile setting to the attached Engine.
func (s *Service) Configure(cfg preferences.ExternalAPI) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.closed {
		return nil
	}
	if s.active == nil && !cfg.Enabled {
		s.lastError = ""
		return nil
	}
	if s.active != nil && s.active.config == cfg && s.lastError == "" {
		return nil
	}
	s.stopLocked()
	s.lastError = ""
	if !cfg.Enabled {
		return nil
	}
	err := s.startLocked(cfg)
	if err != nil {
		s.lastError = err.Error()
	}
	return err
}

func (s *Service) startLocked(cfg preferences.ExternalAPI) error {
	address, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil || (address != "127.0.0.1" && address != "::1" && address != "localhost" && address != "0.0.0.0") {
		return errors.New("invalid external API listener")
	}
	allowAnyHost := address == "0.0.0.0"
	if address == "localhost" {
		address = "127.0.0.1"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(address, port))
	if err != nil {
		return errors.New("cannot bind external API listener")
	}
	runtime, err := s.prepareGeneration(cfg)
	if err != nil {
		_ = listener.Close()
		return err
	}
	ctx := s.ctx
	runtime.handler = newHandler(s.engine, s.adapter, runtime.staging, port, cfg.AllowRead, cfg.AllowWrite, runtime.authenticate)
	runtime.handler.SetAllowAnyHost(allowAnyHost)
	runtime.dispatch = &dispatcher{}
	runtime.dispatch.target.Store(runtime)
	runtime.server = &http.Server{
		Handler: runtime.dispatch, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	s.active = runtime
	s.handler.Store(runtime.handler)
	go runtime.watchToken()
	go func() {
		defer close(runtime.done)
		_ = runtime.server.Serve(listener)
	}()
	return nil
}

func (s *Service) prepareGeneration(cfg preferences.ExternalAPI) (*generation, error) {
	dir := s.Dir
	watcher, err := profilewatch.WatchFile(filepath.Join(dir, exttoken.Filename))
	if err != nil {
		return nil, errors.New("cannot watch external API token")
	}
	staging := filepath.Join(dir, "external-api-staging")
	var token string
	if s.ExplicitToken {
		token, err = exttoken.Read(dir)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		token, err = exttoken.Update(dir, false)
	}
	if err != nil {
		_ = watcher.Close()
		return nil, err
	}
	if err := exttoken.CreateStaging(staging); err != nil {
		_ = watcher.Close()
		return nil, errors.New("cannot prepare external API staging")
	}
	return &generation{
		config: cfg, done: make(chan struct{}), staging: staging, dir: dir,
		token: token, revoked: make(chan struct{}), watcher: watcher, watched: make(chan struct{}),
	}, nil
}

// A request context can outlive Server.Close and retain its http.Server.
// Give each server a separate target so a late request cannot enter a new
// generation and a retired server cannot pin the token, queues or cache.
type dispatcher struct {
	target atomic.Pointer[generation]
}

func (d *dispatcher) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	r := d.target.Load()
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.requests.Add(1)
	r.mu.Unlock()
	defer r.requests.Done()
	r.handler.ServeHTTP(w, request)
}

func (r *generation) authenticate(token string) (<-chan struct{}, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, false
	}
	r.reloadTokenLocked()
	return r.revoked, r.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(r.token)) == 1
}

func (r *generation) reloadTokenLocked() {
	token, _ := exttoken.Read(r.dir)
	r.setTokenLocked(token)
}

func (r *generation) setTokenLocked(token string) {
	if token != r.token {
		r.token = token
		close(r.revoked)
		r.revoked = make(chan struct{})
	}
}

func (r *generation) watchToken() {
	defer close(r.watched)
	path := filepath.Join(r.dir, exttoken.Filename)
	reload := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.closed {
			r.reloadTokenLocked()
		}
	}
	for {
		select {
		case event, ok := <-r.watcher.Events:
			if !ok {
				return
			}
			if event.Name == path {
				reload()
			}
		case _, ok := <-r.watcher.Errors:
			if !ok {
				return
			}
			reload()
		}
	}
}

func (s *Service) stopLocked() {
	r := s.active
	if r == nil {
		return
	}
	s.handler.Store(nil)
	s.active = nil
	r.mu.Lock()
	r.closed = true
	close(r.revoked)
	r.mu.Unlock()
	_ = r.watcher.Close()
	<-r.watched
	_ = r.server.Close()
	<-r.done
	r.requests.Wait()
	r.dispatch.target.Store(nil)
	_ = os.RemoveAll(r.staging)
}

// Close retires the last listener before the host closes the Engine.
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.stopLocked()
}

// Status reports whether the external listener is currently active
// and any sanitized bind/startup error from the last apply attempt.
func (s *Service) Status() (listening bool, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active != nil, s.lastError
}

// Token reads the current bearer token without creating one.
// If no token has been generated yet, it returns ("", nil).
func (s *Service) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, err := exttoken.Read(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return token, err
}

// EnsureToken returns the existing bearer token or generates one
// if none exists yet, updating any active listener immediately.
func (s *Service) EnsureToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, err := exttoken.Update(s.Dir, false)
	if err != nil {
		return "", err
	}
	if r := s.active; r != nil {
		r.mu.Lock()
		r.setTokenLocked(token)
		r.mu.Unlock()
	}
	return token, nil
}

// RotateToken rotates through the owner-only socket so active event
// streams are revoked before the command returns.
func (s *Service) RotateToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.active
	if r == nil {
		return exttoken.Update(s.Dir, true)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	token, err := exttoken.Update(s.Dir, true)
	if err != nil {
		return "", err
	}
	r.setTokenLocked(token)
	return token, nil
}

// PublishSystem avoids even a content lease when no listener is active.
func (s *Service) PublishSystem(ctx context.Context, content engineapi.ContentID, origin, writeID string) uint64 {
	h := s.handler.Load()
	if h == nil {
		return 0
	}
	change := Change{Source: "system", Origin: origin, ClientWriteID: writeID}
	if content != "" {
		held, err := h.engine.RetainContent(ctx, content)
		if err == nil {
			change.Parts = held.Content.Parts
			_ = h.engine.ReleaseContent(context.Background(), held.LeaseID)
		}
	}
	return h.Publish(change)
}

// PublishReceived uses the host's existing receipt stream without subscribing again.
func (s *Service) PublishReceived(r engineapi.ReceivedContent) {
	if h := s.handler.Load(); h != nil {
		h.Publish(Change{Source: "received", Ref: string(r.ReceiptID), Origin: "remote", Parts: r.Content.Parts})
	}
}
