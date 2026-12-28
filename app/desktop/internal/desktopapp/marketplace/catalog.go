// Package marketplace owns the catalogue and plugin installation work for one window.
package marketplace

import (
	"context"
	"reflect"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// The owner serializes navigation, installation and service replies. Only
// catalogue reads belong to a visit. Explicit installs can outlive the page.
type Session struct {
	port.SessionState
	ctx    context.Context
	client *api.Client
	post   func(func())
	config *settings.Session

	installs          map[string]context.CancelFunc
	visible, browsing bool
	cancel            context.CancelFunc
}

func New(ctx context.Context, client *api.Client, post func(func()), config *settings.Session) Session {
	return Session{ctx: ctx, client: client, post: post, config: config}
}

func (s *Session) HasData() bool { return s.Loaded || len(s.Catalog.Plugins) != 0 }
func (s *Session) Loading() bool { return !s.LoadingSince.IsZero() }

// A reply from the previous service cannot validate the current catalogue.
// Keep the last visible data until the next visit reconciles it.
func (s *Session) Recover() {
	s.stopRead()
	s.visible, s.browsing = false, false
}

// Visit keeps the first catalogue available to the installed plugin views.
// Revalidate an existing catalogue once on each return to the market.
func (s *Session) Visit(visible, browsing bool, publish func(warning string, err error)) bool {
	if !visible {
		if s.visible {
			s.stopRead()
			s.visible, s.browsing = false, false
		}
		return false
	}
	if s.visible && s.browsing == browsing {
		return false
	}
	s.visible, s.browsing = true, browsing
	if s.cancel != nil || (!browsing && s.HasData()) {
		return false
	}
	return s.read(false, publish)
}

func (s *Session) Refresh(publish func(string, error)) bool {
	if !s.visible || s.Loading() {
		return false
	}
	s.stopRead()
	return s.read(true, publish)
}

func (s *Session) stopRead() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.LoadingSince = time.Time{}
	s.Explicit, s.Refreshing = false, false
}

func (s *Session) read(explicit bool, publish func(string, error)) bool {
	if s.client == nil || s.ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	s.Explicit = explicit
	s.Refreshing = !explicit && s.HasData()
	if !s.Refreshing {
		s.LoadingSince = time.Now()
	}
	if explicit || s.Refreshing {
		go s.remote(ctx, publish)
		return true
	}
	go func() {
		cacheCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		cat, err := s.client.CachedPluginMarketplace(cacheCtx)
		stop()
		s.post(func() {
			if ctx.Err() != nil {
				return
			}
			if err == nil && cat.Version > 0 {
				s.Catalog, s.Loaded = cat, true
				s.LoadingSince = time.Time{}
				if cat.Source != "cache" {
					s.stopRead()
					publish("", nil)
					return
				}
				s.Refreshing = true
				publish("", nil)
			}
			if ctx.Err() == nil {
				go s.remote(ctx, publish)
			}
		})
	}()
	return true
}

func (s *Session) remote(ctx context.Context, publish func(string, error)) {
	remote, stop := context.WithTimeout(ctx, 10*time.Second)
	cat, err := s.client.PluginMarketplace(remote, true)
	stop()
	s.post(func() {
		// A newer visit or explicit refresh may already have its own request.
		if ctx.Err() != nil {
			return
		}
		silent := s.Refreshing
		s.stopRead()
		if silent && (err != nil || cat.Source != "remote") {
			return
		}
		if err != nil {
			publish("", err)
			return
		}
		s.Loaded = true
		if !silent || !reflect.DeepEqual(s.Catalog, cat) {
			s.Catalog = cat
		}
		if silent {
			publish("", nil)
		} else {
			publish(cat.Warning, nil)
		}
	})
}

func (s *Session) Bind() port.Session {
	return port.Session{SessionState: &s.SessionState, SessionActions: s}
}

// Preserve the immutable list observed by the workspace until a fresh read.
func (s *Session) ApplyEnabled(id string, on bool, live *api.PluginInfo) {
	items := s.Installed
	i := slices.IndexFunc(items, func(p api.PluginInfo) bool { return p.ID == id })
	if i < 0 {
		return
	}
	next := slices.Clone(items)
	if live != nil {
		next[i] = *live
	} else {
		next[i].Configured = on
	}
	s.Installed = next
}
