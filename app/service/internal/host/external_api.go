package host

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
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/uniclipboard/unic/app/service/internal/extapi"
	"github.com/uniclipboard/unic/app/service/internal/exttoken"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

type externalRuntime struct {
	config  config.ExternalAPI
	server  *http.Server
	done    chan struct{}
	staging string
	handler *extapi.Handler
	dir     string
	watcher *fsnotify.Watcher
	watched chan struct{}

	mu       sync.Mutex
	requests sync.WaitGroup
	closed   bool
	token    string
	revoked  chan struct{}
}

// ConfigureExternal applies the profile setting to the persistent generation.
func (n *Node) ConfigureExternal(cfg config.ExternalAPI) error {
	if n.serviceInfo().Mode == servicelifecycle.ModeCLITemporary {
		return nil
	}
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	if n.runCtx == nil || n.externalClosed {
		return nil
	}
	if n.externalRuntime == nil && !cfg.Enabled {
		n.externalErr = ""
		return nil
	}
	if n.externalRuntime != nil && n.externalRuntime.config == cfg && n.externalErr == "" {
		return nil
	}
	n.stopExternalLocked()
	n.externalErr = ""
	if !cfg.Enabled {
		return nil
	}
	err := n.startExternalLocked(cfg)
	if err != nil {
		n.externalErr = err.Error()
	}
	return err
}

func (n *Node) startExternalLocked(cfg config.ExternalAPI) error {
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
	runtime, err := prepareExternal(n.dataDir, cfg)
	if err != nil {
		_ = listener.Close()
		return err
	}
	runtime.handler = extapi.New(n, runtime.staging, port, cfg.AllowRead, cfg.AllowWrite, runtime.authenticate)
	runtime.handler.SetAllowAnyHost(allowAnyHost)
	runtime.server = &http.Server{
		Handler: http.HandlerFunc(runtime.serve), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return n.runCtx },
	}
	n.externalRuntime = runtime
	n.external.Store(runtime.handler)
	go runtime.watchToken()
	go func() {
		defer close(runtime.done)
		_ = runtime.server.Serve(listener)
	}()
	return nil
}

func prepareExternal(dir string, cfg config.ExternalAPI) (*externalRuntime, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, errors.New("cannot watch external API token")
	}
	if err := watcher.Add(dir); err != nil {
		closeTokenWatcher(watcher, dir)
		return nil, errors.New("cannot watch external API token")
	}
	staging := filepath.Join(dir, "external-api-staging")
	token, err := exttoken.Update(dir, false)
	if err != nil {
		closeTokenWatcher(watcher, dir)
		return nil, err
	}
	if err := exttoken.CreateStaging(staging); err != nil {
		closeTokenWatcher(watcher, dir)
		return nil, errors.New("cannot prepare external API staging")
	}
	return &externalRuntime{
		config: cfg, done: make(chan struct{}), staging: staging, dir: dir,
		token: token, revoked: make(chan struct{}), watcher: watcher, watched: make(chan struct{}),
	}, nil
}

func closeTokenWatcher(watcher *fsnotify.Watcher, dir string) {
	// The kqueue backend needs to remove directory entries before Close.
	_ = watcher.Remove(dir)
	_ = watcher.Close()
}

func (r *externalRuntime) serve(w http.ResponseWriter, request *http.Request) {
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

func (r *externalRuntime) authenticate(token string) (<-chan struct{}, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, false
	}
	r.reloadTokenLocked()
	return r.revoked, r.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(r.token)) == 1
}

func (r *externalRuntime) reloadTokenLocked() {
	token, _ := exttoken.Read(r.dir)
	r.setTokenLocked(token)
}

func (r *externalRuntime) setTokenLocked(token string) {
	if token != r.token {
		r.token = token
		close(r.revoked)
		r.revoked = make(chan struct{})
	}
}

func (r *externalRuntime) watchToken() {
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

func (n *Node) stopExternalLocked() {
	r := n.externalRuntime
	if r == nil {
		return
	}
	n.external.Store(nil)
	n.externalRuntime = nil
	r.mu.Lock()
	r.closed = true
	close(r.revoked)
	r.mu.Unlock()
	closeTokenWatcher(r.watcher, r.dir)
	<-r.watched
	_ = r.server.Close()
	<-r.done
	r.requests.Wait()
	_ = os.RemoveAll(r.staging)
}

func (n *Node) closeExternal() {
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	n.externalClosed = true
	n.stopExternalLocked()
}

// ExternalAPIStatus reports whether the external listener is currently active
// and any sanitized bind/startup error from the last apply attempt.
func (n *Node) ExternalAPIStatus() (listening bool, errMsg string) {
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	return n.externalRuntime != nil, n.externalErr
}

// ExternalAPIToken reads the current bearer token without creating one.
// If no token has been generated yet, it returns ("", nil).
func (n *Node) ExternalAPIToken() (string, error) {
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	token, err := exttoken.Read(n.dataDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return token, err
}

// EnsureExternalAPIToken returns the existing bearer token or generates one
// if none exists yet, updating any active listener immediately.
func (n *Node) EnsureExternalAPIToken() (string, error) {
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	token, err := exttoken.Update(n.dataDir, false)
	if err != nil {
		return "", err
	}
	if r := n.externalRuntime; r != nil {
		r.mu.Lock()
		r.setTokenLocked(token)
		r.mu.Unlock()
	}
	return token, nil
}

// RotateExternalAPIToken rotates through the owner-only socket so active event
// streams are revoked before the command returns.
func (n *Node) RotateExternalAPIToken() (string, error) {
	n.externalMu.Lock()
	defer n.externalMu.Unlock()
	r := n.externalRuntime
	if r == nil {
		return exttoken.Update(n.dataDir, true)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	token, err := exttoken.Update(n.dataDir, true)
	if err != nil {
		return "", err
	}
	r.setTokenLocked(token)
	return token, nil
}

func (n *Node) ExternalSystemAvailable() bool {
	a := &n.adapter
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready && time.Now().Before(a.until)
}

func (n *Node) ExternalSystemSnapshot(ctx context.Context) (clip.Snapshot, error) {
	return n.clip.Read(ctx)
}

func (n *Node) ExternalWrite(ctx context.Context, input engine.ContentInput, mode string, syncEnabled bool, id engine.RequestID) (engine.SyncDisposition, uint64, error) {
	maxFile := int64(n.cfg.Current().Limits.MaxFileBytes)
	for _, file := range input.Files {
		if maxFile > 0 && file.Size > maxFile {
			return "", 0, adapterError(engine.CodeLimitExceeded)
		}
	}
	h, err := n.e.ImportContent(ctx, input)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = n.e.ReleaseContent(context.Background(), h.LeaseID) }()
	var seq uint64
	if mode == "system" {
		applied, err := n.adapter.command(ctx, api.DesktopCommand{
			Kind: "external-copy", ContentID: h.Content.ID, RequestID: string(id),
		})
		if err != nil {
			return "", 0, err
		}
		seq = applied.Sequence
	}
	out, err := n.e.CommitContent(ctx, engine.CommitRequest{
		RequestID: id, LeaseID: h.LeaseID, LocalOnly: !syncEnabled,
	})
	if mode == "system" && (err != nil || out.Phase != engine.SubmissionCommitted) {
		return engine.SyncFailed, seq, nil
	}
	if err == nil && out.Error != nil {
		err = out.Error
	}
	return out.SyncDisposition, seq, err
}

func (n *Node) publishExternalSystem(ctx context.Context, content engine.ContentID, origin, writeID string) uint64 {
	h := n.external.Load()
	if h == nil {
		return 0
	}
	change := extapi.Change{Source: "system", Origin: origin, ClientWriteID: writeID}
	if content != "" {
		held, err := n.e.RetainContent(ctx, content)
		if err == nil {
			change.Parts = held.Content.Parts
			_ = n.e.ReleaseContent(context.Background(), held.LeaseID)
		}
	}
	return h.Publish(change)
}
