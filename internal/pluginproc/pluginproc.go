// Package pluginproc runs an out-of-process Go plugin and presents it to the
// engine as an ordinary plugin.Plugin / Processor / Actor. It owns spawning,
// the handshake, deadlines, termination and bounded restarts; the wire
// protocol lives in plugin/rpc.
package pluginproc

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Spec describes the process to run.
type Spec struct {
	Path   string   // absolute path of the executable
	SHA256 string   // hex digest the file must match; required
	Args   []string // extra arguments
	Env    []string // extra KEY=VALUE entries; only minimal OS/temp/TLS/proxy vars are inherited
	Dir    string   // private data directory, also the working directory
	// Expected is the identity the process must present in the handshake.
	Expected plugin.Spec
	// Events a processor subscribes to; empty means all it supports.
	Events []string
}

func fillDefaults(o *api.PluginProcessOptions) {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.ProcessTimeout, 200*time.Millisecond)
	def(&o.SendTimeout, 10*time.Minute)
	def(&o.ActionTimeout, 10*time.Second)
	def(&o.StopTimeout, 5*time.Second)
	def(&o.CancelGrace, time.Second)
	def(&o.StartTimeout, rpc.DefaultHandshakeTimeout)
	def(&o.RestartWindow, 60*time.Second)
	if len(o.Backoff) == 0 {
		o.Backoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	}
	if o.MaxRestarts <= 0 {
		o.MaxRestarts = 3
	}
	if o.MaxActionBytes <= 0 || o.MaxActionBytes > rpc.MaxActionLen {
		o.MaxActionBytes = rpc.MaxActionLen
	}
}

const (
	stNew = iota
	stRunning
	stRestarting
	stUnavailable
	stRevoked
	stClosed
)

type session struct {
	lifetime    context.Context
	cmd         *exec.Cmd
	conn        *rpc.Conn
	exited      chan struct{}
	actions     sync.Map // run_action request ID -> *collector
	enrichments sync.Map // enrich request ID -> *enrichCollector
}

// Proxy is the engine-facing side of one plugin process.
type Proxy struct {
	spec Spec
	opts api.PluginProcessOptions
	host plugin.Host
	cfg  plugin.Config

	gate     chan struct{} // Process/Run one at a time
	gen      atomic.Uint64
	lifetime context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	mu      sync.Mutex
	state   int
	sess    *session
	crashes []time.Time
	want    peerWant // peer_sessions binding and latest state; guarded by mu

	notifyMu   sync.Mutex
	notifyTime []time.Time

	bmu       sync.Mutex // sync-backend state
	receiver  plugin.Receiver
	transfers map[string]*transfer
	sends     map[uint64]*activeSend
	precv     plugin.PeerReceiver
	pauth     plugin.PeerAuthority
	rgrants   map[string]*recvGrant
	recvs     map[uint64]*activeRecv

	applyGate chan struct{} // serializes ApplyState
}

// ErrUnavailable is returned while the process is down or has exhausted its
// restart budget.
var ErrUnavailable = rpc.NewError(rpc.CodeUnavailable)

// New returns a plugin whose concrete type matches the capabilities in
// spec.Expected, so engine capability checks see the right interfaces.
func New(spec Spec, opts api.PluginProcessOptions) plugin.Plugin {
	fillDefaults(&opts)
	p := &Proxy{spec: spec, opts: opts, gate: make(chan struct{}, 1), applyGate: make(chan struct{}, 1)}
	p.lifetime, p.cancel = context.WithCancel(context.Background())
	has := func(c string) bool { return slices.Contains(spec.Expected.Capabilities, c) }
	if has(plugin.CapSyncBackend) && spec.Expected.TransportKind == plugin.TransportPeerSessions && !spec.Expected.ExternalChannels {
		return struct {
			*Proxy
			peerM
		}{p, peerM{p}}
	}
	if has(plugin.CapSyncBackend) {
		if spec.Expected.RemoteRevocation {
			return struct {
				*Proxy
				backM
				leaveM
			}{p, backM{p}, leaveM{p}}
		}
		return struct {
			*Proxy
			backM
		}{p, backM{p}}
	}
	proc, act, obs, enr := has(plugin.CapProcessor), has(plugin.CapAction), has(plugin.CapObserver), has(plugin.CapEnricher)
	pm, am, om, em := procM{p}, actM{p}, obsM{p}, enrichM{p}
	mask := 0
	if proc {
		mask |= 1
	}
	if act {
		mask |= 2
	}
	if obs {
		mask |= 4
	}
	if enr {
		mask |= 8
	}
	switch mask {
	case 1:
		return struct {
			*Proxy
			procM
		}{p, pm}
	case 2:
		return struct {
			*Proxy
			actM
		}{p, am}
	case 3:
		return struct {
			*Proxy
			procM
			actM
		}{p, pm, am}
	case 4:
		return struct {
			*Proxy
			obsM
		}{p, om}
	case 5:
		return struct {
			*Proxy
			procM
			obsM
		}{p, pm, om}
	case 6:
		return struct {
			*Proxy
			actM
			obsM
		}{p, am, om}
	case 7:
		return struct {
			*Proxy
			procM
			actM
			obsM
		}{p, pm, am, om}
	case 8:
		return struct {
			*Proxy
			enrichM
		}{p, em}
	case 9:
		return struct {
			*Proxy
			procM
			enrichM
		}{p, pm, em}
	case 10:
		return struct {
			*Proxy
			actM
			enrichM
		}{p, am, em}
	case 11:
		return struct {
			*Proxy
			procM
			actM
			enrichM
		}{p, pm, am, em}
	case 12:
		return struct {
			*Proxy
			obsM
			enrichM
		}{p, om, em}
	case 13:
		return struct {
			*Proxy
			procM
			obsM
			enrichM
		}{p, pm, om, em}
	case 14:
		return struct {
			*Proxy
			actM
			obsM
			enrichM
		}{p, am, om, em}
	case 15:
		return struct {
			*Proxy
			procM
			actM
			obsM
			enrichM
		}{p, pm, am, om, em}
	}
	return p
}

// The capability methods live in small types so that New can compose exactly
// the interfaces the plugin declared.
type procM struct{ p *Proxy }
type actM struct{ p *Proxy }
type obsM struct{ p *Proxy }

func (m procM) Process(ctx context.Context, c plugin.ProcessContext) error {
	return m.p.process(ctx, c)
}
func (m actM) Run(ctx context.Context, c plugin.ActionContext) error { return m.p.run(ctx, c) }
func (m obsM) OnEvent(ctx context.Context, e plugin.Event) error     { return m.p.onEvent(ctx, e) }

func (p *Proxy) onEvent(ctx context.Context, ev plugin.Event) error {
	s := p.current()
	if s == nil {
		return ErrUnavailable
	}
	if err := p.enter(ctx); err != nil {
		return err
	}
	defer p.leave()
	_, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodOnEvent, Timeout: p.callTimeout(ctx, p.opts.ProcessTimeout),
		Params: rpc.Event{Kind: ev.Kind, ItemID: ev.ItemID, AtMs: rpc.U64(ev.AtMs)}}, nil)
	return err
}

func (p *Proxy) Spec() plugin.Spec { return p.spec.Expected }

// ProcessPID returns the current child process ID when the plugin process is
// running, or 0 otherwise.
func (p *Proxy) ProcessPID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != stRunning || p.sess == nil || p.sess.cmd == nil || p.sess.cmd.Process == nil {
		return 0
	}
	return p.sess.cmd.Process.Pid
}

// ReplacementSource returns the immutable launch description and current
// configuration. Engine uses these to restart the previous executable if a
// live update fails. The description and configuration are read-only.
func (p *Proxy) ReplacementSource() (Spec, api.PluginProcessOptions, plugin.Config) {
	return p.spec, p.opts, p.cfg
}

func wireSpec(s plugin.Spec) rpc.Spec {
	out := rpc.Spec{ManagementSHA256: plugin.ManagementDigest(s.Management), ID: s.ID, Version: s.Version, APIVersion: s.APIVersion, SettingsSHA256: s.SettingsSHA256, Capabilities: slices.Clone(s.Capabilities), ProcessorStage: s.ProcessorStage, TransportKind: s.TransportKind, ExternalChannels: s.ExternalChannels, RemoteRevocation: s.RemoteRevocation}
	for _, a := range s.Actions {
		ra := rpc.ActionSpec{
			ID:          a.ID,
			Title:       a.Title,
			Icon:        a.Icon,
			Accepts:     slices.Clone(a.Accepts),
			Effect:      a.Effect,
			Placements:  slices.Clone(a.Placements),
			PostActions: slices.Clone(a.PostActions),
			TimeoutMS:   a.TimeoutMS,
		}
		if a.Cue != nil {
			ra.Cue = &rpc.ActionCueSpec{
				Origins:  slices.Clone(a.Cue.Origins),
				Priority: a.Cue.Priority,
			}
			if a.Cue.Match != nil {
				ra.Cue.Match = &rpc.ActionCueMatch{
					RequiredTags: slices.Clone(a.Cue.Match.RequiredTags),
					Regex:        a.Cue.Match.Regex,
					MinBytes:     a.Cue.Match.MinBytes,
					MaxBytes:     a.Cue.Match.MaxBytes,
					MIME:         slices.Clone(a.Cue.Match.MIME),
				}
			}
		}
		out.Actions = append(out.Actions, ra)
	}
	if s.Enricher != nil {
		out.Enricher = &rpc.EnricherSpec{
			Accepts:      slices.Clone(s.Enricher.Accepts),
			RequiredTags: slices.Clone(s.Enricher.RequiredTags),
			Triggers:     slices.Clone(s.Enricher.Triggers),
			Annotations:  slices.Clone(s.Enricher.Annotations),
			TimeoutMS:    s.Enricher.TimeoutMS,
		}
	}
	return out
}

// stageExecutable copies the plugin executable into a private directory while
// hashing the very bytes copied, and returns the copy's path. Executing the
// copy, not the original, closes the gap between verifying a file and running
// it: replacing the original afterwards changes nothing. Files next to the
// original are not covered; plugins find their own resources through
// UNIC_PLUGIN_DIR. The Engine validates pluginID before startup. The returned
// cleanup removes the copy.
func stageExecutable(path, want, pluginID string) (string, func(), error) {
	wantB, err := hex.DecodeString(want)
	if err != nil || len(wantB) != sha256.Size {
		return "", nil, errors.New("pluginproc: SHA256 must be 64 hex digits")
	}
	src, err := os.Open(path)
	if err != nil {
		return "", nil, errors.New("pluginproc: cannot open the plugin executable")
	}
	defer func() { _ = src.Close() }()
	dir, err := os.MkdirTemp("", "unic-plugin-")
	if err != nil {
		return "", nil, errors.New("pluginproc: cannot stage the plugin executable")
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	dst := filepath.Join(dir, "unic-plugin-"+pluginID+filepath.Ext(path))
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		cleanup()
		return "", nil, errors.New("pluginproc: cannot stage the plugin executable")
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		cleanup()
		return "", nil, errors.New("pluginproc: cannot read the plugin executable")
	}
	if subtle.ConstantTimeCompare(h.Sum(nil), wantB) != 1 {
		cleanup()
		return "", nil, errors.New("pluginproc: executable digest mismatch")
	}
	return dst, cleanup, nil
}

// spawn starts the process and completes the handshake.
func (p *Proxy) spawn(ctx context.Context) (*session, error) {
	exe, cleanup, err := stageExecutable(p.spec.Path, p.spec.SHA256, p.spec.Expected.ID)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, p.spec.Args...)
	cmd.Dir = p.spec.Dir
	cmd.Env = buildEnv(runtime.GOOS, os.Environ(), p.spec.Env, p.spec.Dir, os.TempDir())
	cmd.Stderr = nil // discarded: plugin diagnostics must never reach host logs
	setProcAttrs(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	// Serialize the actual spawn with revocation, including delayed restarts.
	p.mu.Lock()
	err = cmp.Or(ctx.Err(), p.lifetime.Err())
	if err == nil {
		err = cmd.Start()
	}
	p.mu.Unlock()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		cleanup()
		return nil, errors.New("pluginproc: cannot start the plugin")
	}
	afterStart(cmd)
	s := &session{lifetime: p.lifetime, cmd: cmd, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		afterExit(cmd)
		cleanup()
		close(s.exited)
	}()
	rwc := rpc.NewDuplex(stdout, stdin, stdout, stdin)
	lim, err := rpc.HostHandshake(ctx, rwc, wireSpec(p.spec.Expected), rpc.DefaultLimits, p.opts.StartTimeout)
	if err != nil {
		p.terminate(s)
		return nil, err
	}
	s.conn = rpc.NewConn(rwc, rpc.Options{
		Role: rpc.RoleEngine, Limits: lim, CancelGrace: p.opts.CancelGrace,
		Handler: func(ctx context.Context, c *rpc.Call) (any, error) { return p.handle(s, ctx, c) },
		OnStuck: func() { killTree(cmd) },
	})
	go p.watch(s)
	return s, nil
}

// terminate kills the process tree and waits for it.
func (p *Proxy) terminate(s *session) {
	killTree(s.cmd)
	if s.conn != nil {
		_ = s.conn.Close()
	}
	<-s.exited
}

func (p *Proxy) watch(s *session) {
	<-s.exited
	_ = s.conn.Close()
	p.onExit(s)
}

func (p *Proxy) handshakeCalls(ctx context.Context, s *session, cfg plugin.Config) error {
	events := p.spec.Events
	if events == nil {
		events = []string{}
	}
	if cfg == nil {
		cfg = plugin.Config{}
	}
	_, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodInit, Timeout: p.opts.StartTimeout, Params: rpc.Init{Config: cfg, Events: events}}, nil)
	return err
}

func (p *Proxy) Init(ctx context.Context, host plugin.Host, cfg plugin.Config) error {
	p.host, p.cfg = host, cfg
	s, err := p.spawn(ctx)
	if err != nil {
		return err
	}
	if err := p.handshakeCalls(ctx, s, cfg); err != nil {
		p.terminate(s)
		return err
	}
	p.mu.Lock()
	p.sess, p.state = s, stRunning
	p.mu.Unlock()
	return nil
}

func (p *Proxy) Start(ctx context.Context) error {
	s := p.current()
	if s == nil {
		return ErrUnavailable
	}
	_, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodStart, Timeout: p.opts.StartTimeout, Params: rpc.Empty{}}, nil)
	return err
}

func (p *Proxy) current() *session {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != stRunning {
		return nil
	}
	return p.sess
}

// ProcessLifetime also covers host-side sends on behalf of this instance.
func (p *Proxy) ProcessLifetime() context.Context { return p.lifetime }

// Revoke denies new work and interrupts restart backoff before group cleanup.
// Close still owns the child, its final RPC and pending transfer failures.
func (p *Proxy) Revoke() {
	// A restart may hold mu across Start. Interrupt it before waiting for
	// that lock, then synchronize with any spawn already in progress.
	p.cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != stClosed {
		p.state = stRevoked
	}
}

// call also fences cached sessions (management, pairing and pending sends).
// A final Close is the only request allowed outside the process lifetime.
func (s *session) call(ctx context.Context, opts rpc.CallOptions, out any) (uint64, error) {
	if s.lifetime.Err() != nil {
		return 0, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	id, err := s.conn.Call(ctx, opts, out)
	if err == nil && s.lifetime.Err() != nil {
		s.conn.ReleaseRoot(id)
		return id, ErrUnavailable
	}
	return id, err
}

// Close asks the plugin to stop, then ends the process tree within the stop
// window. It is idempotent and safe on a partly initialized plugin.
func (p *Proxy) Close(ctx context.Context) error {
	p.mu.Lock()
	if p.state == stClosed {
		p.mu.Unlock()
		return nil
	}
	revoked := p.state == stRevoked
	p.cancel()
	p.state = stClosed
	s := p.sess
	p.sess = nil
	p.mu.Unlock()

	var cleanupErr error
	if s != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.opts.StopTimeout)
		defer cancel()
		closeCtx, cancelClose := context.WithTimeout(cctx, p.opts.StopTimeout/2)
		_, cleanupErr = s.conn.Call(closeCtx, rpc.CallOptions{Method: rpc.MethodClose, Timeout: p.opts.StopTimeout / 2, Params: rpc.Empty{}}, nil)
		cancelClose()
		_ = s.conn.Close() // EOF on the plugin's stdin asks it to exit
		select {
		case <-s.exited:
		case <-time.After(max(time.Until(deadlineOf(cctx)), 0)):
			cleanupErr = context.DeadlineExceeded
			killTree(s.cmd)
			<-s.exited
		}
	}
	p.wg.Wait()
	p.failPendingTransfers()
	if revoked {
		return cleanupErr
	}
	return nil
}

func deadlineOf(ctx context.Context) time.Time {
	d, _ := ctx.Deadline()
	return d
}

// onExit handles an unexpected end of the process: plan a bounded restart.
func (p *Proxy) onExit(s *session) {
	p.mu.Lock()
	if p.lifetime.Err() != nil || p.sess != s {
		p.mu.Unlock()
		return
	}
	p.sess = nil
	// Detach the dead session's transfers before scheduling its replacement.
	// Close must wait for these failure reports even during restart backoff.
	p.bmu.Lock()
	transfers := p.transfers
	p.transfers = nil
	p.rgrants = nil
	a := p.pauth
	p.bmu.Unlock()
	p.wg.Add(1)
	p.failLocked()
	p.mu.Unlock()
	defer p.wg.Done()
	for _, transfer := range transfers {
		transfer.fail()
	}
	if pe, ok := a.(plugin.ProcessEndAware); ok {
		pe.ProcessEnded() // its connections died with the process
	}
}

// failLocked records a crash and either schedules a restart or gives up.
func (p *Proxy) failLocked() {
	now := time.Now()
	p.crashes = append(slices.DeleteFunc(p.crashes, func(t time.Time) bool { return now.Sub(t) > p.opts.RestartWindow }), now)
	if len(p.crashes) > p.opts.MaxRestarts {
		p.state = stUnavailable
		return
	}
	p.state = stRestarting
	delay := p.opts.Backoff[min(len(p.crashes)-1, len(p.opts.Backoff)-1)]
	p.wg.Add(1)
	go p.restart(delay)
}

func (p *Proxy) restart(delay time.Duration) {
	defer p.wg.Done()
	select {
	case <-time.After(delay):
	case <-p.lifetime.Done():
		return
	}
	ctx, cancel := context.WithTimeout(p.lifetime, 3*p.opts.StartTimeout)
	defer cancel()
	s, err := p.launch(ctx)
	if p.lifetime.Err() != nil {
		p.mu.Unlock()
		if err == nil {
			p.terminate(s)
		}
		return
	}
	defer p.mu.Unlock()
	if err != nil {
		p.failLocked()
		return
	}
	p.sess, p.state = s, stRunning
}

// Unavailable reports whether the plugin gave up after too many crashes and
// waits for Restart.
func (p *Proxy) Unavailable() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == stUnavailable
}

// Restart brings an unavailable plugin back: a fresh process, handshake, Init
// and Start with the configuration it ran with, and a clean crash history. It
// returns invalid_state in any other state, and stays unavailable when the new
// process does not come up.
func (p *Proxy) Restart(ctx context.Context) error {
	p.mu.Lock()
	if p.state != stUnavailable {
		p.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidState)
	}
	p.state = stRestarting
	p.wg.Add(1)
	p.mu.Unlock()
	defer p.wg.Done()

	s, err := p.launch(ctx)
	if p.lifetime.Err() != nil {
		p.mu.Unlock()
		if err == nil {
			p.terminate(s)
		}
		return rpc.NewError(rpc.CodeInvalidState)
	}
	defer p.mu.Unlock()
	if err != nil {
		p.state = stUnavailable
		return err
	}
	p.crashes = nil
	p.sess, p.state = s, stRunning
	return nil
}

// handle serves requests the plugin makes of the engine.
func (p *Proxy) handle(s *session, ctx context.Context, c *rpc.Call) (any, error) {
	if p.lifetime.Err() != nil {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(p.lifetime, cancel)
	defer stop()
	if res, err, ok := p.handleBackend(ctx, c); ok {
		return res, err
	}
	switch c.Method {
	case rpc.MethodNotify:
		var n rpc.Notify
		if err := rpc.Decode(c.Params, &n); err != nil || c.Parent == 0 || len(n.Message) > 1024 || !utf8.ValidString(n.Message) {
			return nil, rpc.NewError(rpc.CodeInvalidArgument)
		}
		p.notify(n.Message)
		return nil, nil
	case rpc.MethodCloseActionPart:
		return p.closeActionPart(s, ctx, c)
	case rpc.MethodOpenActionPart:
		return p.openActionPart(s, ctx, c)
	case rpc.MethodCloseEnrichPart:
		return p.closeEnrichPart(s, ctx, c)
	case rpc.MethodOpenEnrichPart:
		return p.openEnrichPart(s, ctx, c)
	case rpc.MethodStream:
		return p.openActionStream(s, c)
	}
	return nil, rpc.NewError(rpc.CodeUnsupported)
}

func (p *Proxy) notify(msg string) {
	if p.opts.Notify == nil && p.host == nil {
		return
	}
	p.notifyMu.Lock()
	now := time.Now()
	p.notifyTime = slices.DeleteFunc(p.notifyTime, func(t time.Time) bool { return now.Sub(t) >= time.Second })
	ok := len(p.notifyTime) < 5
	if ok {
		p.notifyTime = append(p.notifyTime, now)
	}
	p.notifyMu.Unlock()
	switch {
	case !ok:
	case p.opts.Notify != nil:
		p.opts.Notify(msg)
	default:
		p.host.Notify(context.Background(), msg)
	}
}

// collector buffers an action's text stream outside the connection so credit
// keeps flowing while the response is still in transit.
type collector struct {
	source        plugin.ActionSource
	ctx           context.Context
	readParts     map[int]bool
	liveParts     int
	partTransfers map[int]*actionPartTransfer
	mu            sync.Mutex
	opened        bool
	id            uint64
	size          uint64
	done          chan struct{}
	buf           bytes.Buffer
	err           error
}

func (p *Proxy) openActionStream(s *session, c *rpc.Call) (any, error) {
	var d rpc.StreamDesc
	if err := rpc.Decode(c.Params, &d); err != nil {
		return nil, rpc.NewError(rpc.CodeInvalidArgument)
	}
	if d.Purpose == rpc.PurposeEnrichAsset {
		return p.openEnrichAssetStream(s, c, d)
	}
	v, ok := s.actions.Load(c.Parent)
	if !ok || d.Purpose != rpc.PurposeActionText {
		return nil, rpc.NewError(rpc.CodePermission)
	}
	col := v.(*collector)
	col.mu.Lock()
	if col.opened {
		col.mu.Unlock()
		return nil, rpc.NewError("conflict")
	}
	col.opened = true
	col.mu.Unlock()
	rs, err := c.Conn.Expect(c.Conn.Context(), c.Parent, d, uint64(p.opts.MaxActionBytes))
	if err != nil {
		return nil, err
	}
	col.mu.Lock()
	col.id, col.size = uint64(d.StreamID), uint64(d.Size)
	col.mu.Unlock()
	go func() {
		_, err := io.Copy(&col.buf, rs)
		col.mu.Lock()
		col.err = err
		col.mu.Unlock()
		close(col.done)
	}()
	return nil, nil
}

func (p *Proxy) callTimeout(ctx context.Context, def time.Duration) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		return min(def, time.Until(dl))
	}
	return def
}

func (p *Proxy) enter(ctx context.Context) error {
	select {
	case p.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Proxy) leave() { <-p.gate }

func wireItem(it plugin.Item, textDesc *rpc.StreamDesc) rpc.Item {
	out := rpc.Item{SourceApplication: it.SourceApplication.Clone(), ID: it.ID, Type: it.Type, Text: textDesc, Formats: slices.Clone(it.Formats),
		Origin: rpc.Origin{Kind: it.Origin.Kind, DeviceID: it.Origin.DeviceID, PluginID: it.Origin.PluginID}, Files: []rpc.File{}}
	if out.Formats == nil {
		out.Formats = []string{}
	}
	for _, f := range it.Files {
		out.Files = append(out.Files, rpc.File{Name: f.Name, Size: rpc.U64(f.Size)})
	}
	return out
}

// sendText announces and streams the item's text as the call's input.
func (p *Proxy) sendText(s *session, id uint64, text string) (*rpc.StreamDesc, error) {
	if text == "" {
		return nil, nil
	}
	ss, d, err := s.conn.NewSend(s.conn.Context(), id, rpc.PurposeProcessText, uint64(len(text)))
	if err != nil {
		return nil, err
	}
	go func() {
		if _, err := io.WriteString(ss, text); err == nil {
			_ = ss.Close()
		}
	}()
	return &d, nil
}

func (p *Proxy) process(ctx context.Context, pc plugin.ProcessContext) error {
	s := p.current()
	if s == nil {
		return ErrUnavailable
	}
	if err := p.enter(ctx); err != nil {
		return err
	}
	defer p.leave()

	item, pol := pc.Item(), pc.Policy()
	gen := p.gen.Add(1)
	var expires rpc.U64
	if pol.ExpireAfter > 0 {
		expires = rpc.U64(time.Now().Add(pol.ExpireAfter).UnixMilli())
	}
	wp := rpc.Policy{Persist: pol.Persist, Sync: pol.Sync, ExpiresAtMs: expires, Tags: slices.Clone(pol.Tags)}
	if wp.Tags == nil {
		wp.Tags = []string{}
	}
	var patch rpc.Patch
	id, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodProcess, Timeout: p.callTimeout(ctx, p.opts.ProcessTimeout),
		Build: func(id uint64) (any, error) {
			d, err := p.sendText(s, id, item.Text)
			if err != nil {
				return nil, err
			}
			return rpc.Process{Event: pc.Event(), Generation: rpc.U64(gen), Item: wireItem(item, d), Policy: wp}, nil
		}}, &patch)
	if err != nil {
		return err
	}
	defer s.conn.ReleaseRoot(id)
	return applyPatch(patch, gen, pc, pol.Tags)
}

func applyPatch(patch rpc.Patch, gen uint64, pc plugin.ProcessContext, current []string) error {
	if uint64(patch.Generation) != gen {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	if err := patch.Validate(); err != nil {
		return err
	}
	if patch.Tags != nil {
		for _, t := range current {
			if !slices.Contains(*patch.Tags, t) {
				if err := pc.RemoveTag(t); err != nil {
					return err
				}
			}
		}
		for _, t := range *patch.Tags {
			if !slices.Contains(current, t) {
				if err := pc.AddTag(t); err != nil {
					return err
				}
			}
		}
	}
	if patch.Persist != nil {
		if err := pc.SetPersist(*patch.Persist); err != nil {
			return err
		}
	}
	if patch.Sync != nil {
		if err := pc.SetSync(*patch.Sync); err != nil {
			return err
		}
	}
	if patch.ExpireAfterMs != nil {
		if err := pc.SetExpire(time.Duration(*patch.ExpireAfterMs) * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (p *Proxy) run(ctx context.Context, ac plugin.ActionContext) error {
	s := p.current()
	if s == nil {
		return ErrUnavailable
	}
	if err := p.enter(ctx); err != nil {
		return err
	}
	defer p.leave()

	item := ac.Item()
	gen := p.gen.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	col := &collector{done: make(chan struct{}), ctx: ctx, readParts: map[int]bool{}, partTransfers: map[int]*actionPartTransfer{}}
	col.source, _ = ac.(plugin.ActionSource)
	timeout := p.opts.ActionTimeout
	effect := plugin.ActionEffectCommitText
	for _, a := range p.spec.Expected.Actions {
		if a.ID == ac.Action() {
			effect = plugin.EffectiveActionEffect(a.Effect)
			if a.TimeoutMS > 0 {
				timeout = time.Duration(a.TimeoutMS) * time.Millisecond
			}
			break
		}
	}
	var res rpc.ActionResult
	id, err := s.conn.Call(ctx, rpc.CallOptions{Method: rpc.MethodRunAction, Timeout: p.callTimeout(ctx, timeout),
		Build: func(id uint64) (any, error) {
			s.actions.Store(id, col)
			d, err := p.sendText(s, id, item.Text)
			if err != nil {
				return nil, err
			}
			in := rpc.ActionRun{ActionID: ac.Action(), Generation: rpc.U64(gen), Item: wireItem(item, d)}
			if col.source != nil {
				for _, part := range col.source.Parts() {
					if part.Size < 0 {
						return nil, rpc.NewError(rpc.CodeInvalidArgument)
					}
					in.Parts = append(in.Parts, rpc.ActionPart{MIME: part.MIME, File: part.File, Name: part.Name, Size: rpc.U64(part.Size)})
				}
			}
			return in, nil
		}}, &res)
	defer s.actions.Delete(id)
	if err != nil {
		return err
	}
	defer s.conn.ReleaseRoot(id)
	col.mu.Lock()
	opened, sid, size := col.opened, col.id, col.size
	col.mu.Unlock()
	if uint64(res.Generation) != gen || plugin.EffectiveActionEffect(res.Effect) != effect {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	switch effect {
	case plugin.ActionEffectOpenURL:
		if opened || res.Text != nil || res.Notice != "" || res.Export != nil || res.URL == "" {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		return ac.OpenURL(res.URL)
	case plugin.ActionEffectNotify:
		if opened || res.Text != nil || res.URL != "" || res.Export != nil || res.Notice == "" {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		return ac.SetNotice(res.Notice)
	case plugin.ActionEffectExportFile:
		if opened || res.Text != nil || res.URL != "" || res.Notice != "" || res.Export == nil {
			return rpc.NewError(rpc.CodeInvalidState)
		}
		return ac.ExportFile(plugin.ExportFileSpec{
			PartIndex:     res.Export.PartIndex,
			SuggestedName: res.Export.SuggestedName,
			MIME:          res.Export.MIME,
		})
	}
	if res.URL != "" || res.Notice != "" || res.Export != nil || res.Text == nil || !opened || uint64(res.Text.StreamID) != sid || uint64(res.Text.Size) != size {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	select {
	case <-col.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	col.mu.Lock()
	defer col.mu.Unlock()
	if col.err != nil || uint64(col.buf.Len()) != size || size == 0 || !utf8.Valid(col.buf.Bytes()) {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	return ac.SetText(col.buf.String())
}

// RuntimeStatus exposes only the local process lifecycle, never process-private state.
func (p *Proxy) RuntimeStatus() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch p.state {
	case stRunning:
		return "running"
	case stRestarting:
		return "restarting"
	case stUnavailable:
		return "unavailable"
	default:
		return "stopped"
	}
}

// ManagementSession binds calls to one child lifetime, even across automatic restarts.
func (p *Proxy) ManagementSession() (plugin.Manager, any) {
	s := p.current()
	if s == nil {
		return nil, nil
	}
	return managementSession{s}, s
}

type managementSession struct{ s *session }

func (m managementSession) Manage(ctx context.Context, in plugin.ManagementRequest) (plugin.ManagementResult, error) {
	var out plugin.ManagementResult
	_, err := m.s.call(ctx, rpc.CallOptions{Method: rpc.MethodManage, Timeout: 5 * time.Second, Params: rpc.ManagementRequest{Method: in.Method, Operation: in.Operation, Run: in.Run, Request: in.Request, Revision: rpc.U64(in.Revision), Step: in.Step, Acknowledge: in.Acknowledge, Input: in.Input}}, &out)
	return out, err
}
