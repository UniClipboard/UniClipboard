package settings

import (
	"context"
	"net"
	"strconv"
	"strings"

	api "github.com/uniclipboard/unic/internal/localapi"
)

const ExternalAPIDefaultPort = "17420"

func SplitExternalListen(listen string) (host, port string) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return "127.0.0.1", ExternalAPIDefaultPort
	}
	if h == "" {
		h = "127.0.0.1"
	}
	if p == "" {
		p = ExternalAPIDefaultPort
	}
	return h, p
}

// ExternalPort returns zero for invalid input and flags privileged ports.
func ExternalPort(raw string) (port uint16, privileged bool) {
	trimmed := strings.TrimSpace(raw)
	n, err := strconv.ParseUint(trimmed, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != trimmed {
		return 0, false
	}
	return uint16(n), n < 1024
}

// ExternalSession owns a secret only while the enabled page is visible.
// Queued work and late replies are bound to that visit.
type ExternalSession struct {
	Token        string
	Loaded, Busy bool
	loading      bool
	LANAddress   string
	ctx          context.Context
	cancel       context.CancelFunc
	client       *api.Client
	enqueue      func(func(context.Context) func()) bool
}

func (s *ExternalSession) Show(parent context.Context, client *api.Client, enqueue func(func(context.Context) func()) bool) {
	if s.ctx != nil || parent.Err() != nil || client == nil {
		return
	}
	s.ctx, s.cancel = context.WithCancel(parent)
	s.client, s.enqueue = client, enqueue
	s.request(client.ExternalAPIToken, nil)
}

func (s *ExternalSession) Hide() {
	if s.cancel != nil {
		s.cancel()
	}
	*s = ExternalSession{}
}

// ResolveLAN runs only on an explicit LAN binding. Network enumeration can
// block independently of private service requests.
func (s *ExternalSession) ResolveLAN(lookup func() string, post func(func())) {
	if lookup == nil || s.ctx == nil || s.ctx.Err() != nil || s.LANAddress != "" {
		return
	}
	scope := s.ctx
	go func() {
		address := lookup()
		post(func() {
			if scope.Err() == nil {
				s.LANAddress = address
			}
		})
	}()
}

// ChangeToken runs only on an explicit action. Rotation requires the existing
// credential and the caller must first collect destructive confirmation.
func (s *ExternalSession) ChangeToken(rotate bool, done func(bool)) {
	if s.ctx == nil || s.ctx.Err() != nil || s.Busy || s.loading || rotate != (s.Token != "") {
		return
	}
	if rotate {
		s.request(s.client.RotateExternalAPIToken, done)
	} else {
		s.request(s.client.EnsureExternalAPIToken, done)
	}
}

func (s *ExternalSession) request(action func(context.Context) (api.ExternalAPIToken, error), done func(bool)) {
	scope := s.ctx
	s.Busy, s.loading = done != nil, done == nil
	if !s.enqueue(func(ctx context.Context) func() {
		if scope.Err() != nil {
			return func() {}
		}
		result, err := action(ctx)
		return func() {
			if scope.Err() != nil {
				return
			}
			s.Busy, s.loading, s.Loaded = false, false, true
			if err == nil {
				s.Token = result.Token
			}
			if done != nil {
				done(err == nil)
			}
		}
	}) {
		s.Busy, s.loading = false, false
		if done != nil {
			done(false)
		}
	}
}
