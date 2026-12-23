// Package cloud owns the Desktop account and relay workflows for one profile.
package cloud

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/internal/cloudauth"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Host delivers completions to the serial owner. Only OpenBrowser runs on
// a worker. Current and Edit share the window's revision-checked writer.
type Host struct {
	Current     func() *config.State
	Edit        func(settings.Edit)
	Post        func(func())
	OpenBrowser func(string) error
}

type Operation uint8

const (
	Idle Operation = iota
	Login
	Provision
	Logout
)

type Session struct {
	// The signed-in session includes credentials. Keep it private even when
	// the display needs a user label or the current transfer limit.
	account    cloudauth.Session
	loadedDir  string
	loadedMod  time.Time
	loadedSize int64
	hasFile    bool
	lastStatAt time.Time

	Operation  Operation
	BusySince  time.Time
	Failed     Operation
	Err        error
	cancel     context.CancelFunc
	generation uint64

	Usage          cloudauth.RelayUsage
	UsageLoading   bool
	UsageFailed    bool
	UsageFetchedAt time.Time
	usageLastTryAt time.Time
	usageCancel    context.CancelFunc

	LoginFn    func(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error)
	FetchUsage func(context.Context, cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error)
	HTTPClient *http.Client
}

func (s *Session) Busy() bool     { return s.Operation != Idle }
func (s *Session) SignedIn() bool { return s.account.EffectiveState() == cloudauth.SessionStateActive }
func (s *Session) ReauthRequired() bool {
	return s.account.EffectiveState() == cloudauth.SessionStateReauthRequired
}
func (s *Session) Label() string          { return s.account.User.DisplayLabel() }
func (s *Session) HasCredential() bool    { return s.account.DeviceCredential != nil }
func (s *Session) ActiveCredential() bool { return s.account.HasActiveCredential(time.Now()) }

func (s *Session) SetAccount(account cloudauth.Session) {
	s.Cancel()
	s.clearUsage()
	s.account = account.Clone()
	s.loadedDir = ""
	s.hasFile = false
}

func profileDir(saved *config.State) string {
	if strings.TrimSpace(saved.Path) == "" {
		return ""
	}
	return filepath.Dir(saved.Path)
}

// Reload observes a profile change or an explicit external file notification.
func (s *Session) Reload(saved *config.State) {
	s.lastStatAt = time.Time{}
	s.load(profileDir(saved))
}

func (s *Session) load(dir string) {
	if s.loadedDir != dir {
		s.SetAccount(cloudauth.Session{})
		s.loadedDir = dir
	} else if time.Since(s.lastStatAt) < 400*time.Millisecond {
		return
	}
	if dir == "" {
		return
	}
	s.lastStatAt = time.Now()
	fi, err := os.Stat(cloudauth.SessionPath(dir))
	if err != nil {
		if s.hasFile || s.account.EffectiveState() != "" {
			s.hasFile = false
			s.account = cloudauth.Session{}
			s.clearUsage()
		}
		return
	}
	if s.hasFile && fi.ModTime().Equal(s.loadedMod) && fi.Size() == s.loadedSize {
		return
	}
	s.hasFile, s.loadedMod, s.loadedSize = true, fi.ModTime(), fi.Size()
	sess, ok, err := cloudauth.LoadSession(dir)
	if err != nil || !ok {
		sess = cloudauth.Session{}
	}
	if !ok || !s.account.SameSignIn(sess) {
		s.clearUsage()
	}
	s.account = sess
}

func (s *Session) manager(dir, deviceName string) *cloudauth.Manager {
	return cloudauth.NewManager(dir, cloudauth.ManagerOptions{
		HTTPClient: s.HTTPClient,
		DeviceName: func() string { return deviceName },
	})
}

// Cancel invalidates queued completions too. A slow browser return must
// neither finish a newer login nor enable a relay after cancellation.
func (s *Session) Cancel() {
	s.generation++
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel, s.Operation, s.BusySince = nil, Idle, time.Time{}
	s.Failed, s.Err = Idle, nil
}

// A worker captures the credential and device identity once. Only the
// owner may resolve a result against the active profile and current relay.
type accountRequest struct {
	op       Operation
	dir      string
	official bool
	manager  *cloudauth.Manager
	account  cloudauth.Session
	login    func(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error)
	options  cloudauth.LoginOptions
}

// Start runs an explicit user action. Provisioning and logout share the
// profile lock with the service through the existing Cloud manager.
func (s *Session) Start(parent context.Context, host Host, op Operation) {
	if s.Busy() || parent.Err() != nil || (op != Login && !s.SignedIn()) {
		return
	}
	var timeout time.Duration
	switch op {
	case Login:
		timeout = 5 * time.Minute
	case Provision:
		timeout = 30 * time.Second
	case Logout:
		timeout = 15 * time.Second
	default:
		return
	}
	saved := host.Current()
	dir := profileDir(saved)
	deviceName := strings.TrimSpace(saved.Config.DeviceName)
	request := accountRequest{
		op: op, dir: dir, official: UsesOfficialRelay(saved.Config.Sync.Relay),
		manager: s.manager(dir, deviceName), account: s.account, login: s.LoginFn,
		options: cloudauth.LoginOptions{DeviceName: deviceName, HTTPClient: s.HTTPClient, OpenBrowser: host.OpenBrowser},
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	s.StopUsage()
	s.generation++
	generation := s.generation
	s.cancel, s.Operation, s.BusySince = cancel, op, time.Now()
	s.Failed, s.Err = Idle, nil
	go func() {
		defer cancel()
		sess, err := request.run(ctx)
		host.Post(func() {
			if parent.Err() == nil && s.generation == generation {
				s.acceptAccount(host, request, sess, err)
			}
		})
	}()
}

func (r *accountRequest) run(ctx context.Context) (cloudauth.Session, error) {
	sess := r.account
	if r.op == Login {
		login := r.login
		if login == nil {
			login = cloudauth.Login
		}
		next, err := login(ctx, r.options)
		if err != nil {
			return cloudauth.Session{}, err
		}
		sess = next
	}
	if ctx.Err() != nil {
		return cloudauth.Session{}, ctx.Err()
	}
	if r.op == Login || r.dir == "" {
		if _, err := r.manager.SetSession(sess); err != nil {
			return cloudauth.Session{}, err
		}
	}
	if r.op == Logout {
		if err := r.manager.Logout(ctx); err != nil {
			return sess, err
		}
		return cloudauth.Session{}, nil
	}
	if !r.official {
		return sess, nil
	}
	_, updated, err := r.manager.EnsureDeviceCredential(ctx)
	return updated, err
}

func (s *Session) acceptAccount(host Host, request accountRequest, sess cloudauth.Session, err error) {
	s.Cancel()
	current := host.Current()
	if profileDir(current) != request.dir {
		return
	}
	if request.op == Login && err == nil || request.op == Logout {
		s.clearUsage()
	}
	if request.dir != "" {
		s.Reload(current)
	} else if sess.EffectiveState() != "" || request.op == Logout {
		s.account = sess
	}
	if err != nil {
		s.Failed, s.Err = request.op, err
		return
	}
	relay := current.Config.Sync.Relay
	if !request.official || !UsesOfficialRelay(relay) {
		return
	}
	if request.op == Logout {
		if !s.SignedIn() && relay.Enabled && !HasFallback(relay) {
			relay.Enabled = false
			host.Edit(settings.Relay(relay))
		}
		return
	}
	if !s.SignedIn() || !s.account.SameSignIn(sess) || !s.ActiveCredential() {
		return
	}
	// The managed origin stays in cloud-session.json. It must never
	// become a custom relay or a manual access key.
	relay.URL, relay.Enabled = "", true
	host.Edit(settings.Relay(relay))
}
