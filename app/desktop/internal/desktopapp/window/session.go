// Package window owns the service connection and serial application work
// for one main window or one quick-panel opening.
package window

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/delivery"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	change "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type Session struct {
	ctx      context.Context
	cancel   context.CancelFunc
	Client   *api.Client
	Settings *settings.Session
	Devices  devices.Session
	History  history.Session
	Delivery *delivery.Session
	Details  history.Details
	Changes  refresh.Inbox
	reader   refresh.Reader
	market   *marketplace.Session
	Observer port.Observer
	Jobs     chan func(context.Context) func()
	Results  chan func()
}

func newSession(parent context.Context, client *api.Client, quick bool) *Session {
	ctx, cancel := context.WithCancel(parent)
	s := &Session{
		ctx: ctx, cancel: cancel, Client: client,
		Settings: &settings.Session{Client: client},
		Jobs:     make(chan func(context.Context) func(), 16),
		Results:  make(chan func(), 32),
	}
	if quick {
		s.reader = refresh.PanelReader()
		s.Details.QuickPanel = true
	}
	s.History = history.New(ctx, client, quick, s.Post)
	s.History.BeforePage = func() history.Barrier { return s.reader.Barrier(s.Client, s.apply) }
	s.Details.Client = client
	s.Delivery = delivery.New(ctx, client, s.Post)
	return s
}

func (s *Session) browser() port.Browser {
	return port.Browser{
		Context: s.ctx, Events: s, Reason: api.ReasonOf,
		Settings: s.Settings, Devices: s.Devices.Bind(s.Client),
		History: &s.History, Details: &s.Details, Delivery: s.Delivery,
	}
}

func NewPanel(ctx context.Context, client *api.Client, saved config.State, originals model.Originals) port.Panel {
	s := newSession(ctx, client, true)
	s.Settings.Observe(saved)
	s.Details.Originals = originals
	return port.Panel{Browser: s.browser(), Queue: panel.New(client)}
}

// Start attaches one serial observer before publishing any worker results.
func (s *Session) Start(o port.Observer) {
	s.Observer = o
	go s.Work()
	go s.Changes.Follow(s.ctx, s.Client, o.Wake)
}

func (s *Session) Close() { s.cancel() }

func (s *Session) Work() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case job := <-s.Jobs:
			if s.ctx.Err() != nil {
				return
			}
			s.Post(job(s.ctx))
		}
	}
}

func (s *Session) Post(apply func()) {
	if s.ctx.Err() != nil {
		return
	}
	select {
	case s.Results <- apply:
		if wake := s.Observer.Wake; wake != nil {
			wake()
		}
	case <-s.ctx.Done():
	}
}

func (s *Session) Enqueue(job func(context.Context) func(), budget time.Duration) bool {
	if s.ctx.Err() != nil {
		return false
	}
	select {
	case s.Jobs <- func(parent context.Context) func() {
		ctx, cancel := context.WithTimeout(parent, budget)
		defer cancel()
		return job(ctx)
	}:
		return true
	default:
		return false
	}
}

// Drain retires a disconnected generation before delivering queued replies.
// Check again after completions so a concurrent change cannot be lost.
func (s *Session) Drain() {
	// A wake can outlive its opening. A completion may itself close the
	// window, so check the lifetime again before each subsequent result.
	if s.ctx.Err() != nil {
		return
	}
	s.Changed(s.Changes.Take())
	for s.ctx.Err() == nil {
		select {
		case apply := <-s.Results:
			apply()
		default:
			s.Changed(s.Changes.Take())
			s.Delivery.Update()
			return
		}
	}
}

func (s *Session) Changed(fields change.Set) {
	if fields == 0 {
		return
	}
	lost := fields&change.Recovery != 0
	if lost {
		s.Delivery.Recover()
		s.History.Recover()
		s.reader.Recover()
		s.Settings.Recover()
		s.Devices.Recover()
		if s.market != nil {
			s.market.Recover()
		}
		if s.Observer.Recover != nil {
			s.Observer.Recover()
		}
		fields |= change.Audit
	} else if fields&change.History != 0 {
		s.History.Changed()
	}
	if fields&change.Operations != 0 {
		s.Delivery.Request()
	}
	if fields&change.Audit != 0 && s.Observer.AuditChanged != nil {
		s.Observer.AuditChanged(lost)
	}
	s.reader.Request(fields)
}

func (s *Session) Request(fields change.Set)    { s.reader.Request(fields) }
func (s *Session) Invalidate(fields change.Set) { s.reader.Invalidate(fields) }
func (s *Session) Deadline() time.Time          { return s.reader.Deadline() }
func (s *Session) Refresh()                     { s.reader.Update(s.ctx, s.Client, s.Post, s.apply) }

func (s *Session) apply(m refresh.Metadata) {
	out := port.Metadata{Fields: m.Fields, Actions: m.Actions, Backends: m.Backends, Tags: m.Tags, Candidates: m.Candidates}
	if m.Fields&change.Config != 0 {
		out.PreviousLanguage = s.Settings.View().Config.Desktop.Language
		s.Settings.Observe(m.Saved)
	}
	if m.Fields&change.Plugins != 0 && s.market != nil {
		s.market.Installed = m.Plugins
	}
	if m.StatusUnavailable {
		s.Devices.ClearConnections()
		out.StatusUnavailable = true
	} else if m.Fields&change.Devices != 0 {
		out.Joined = s.Devices.Accept(m.Status, s.Observer.AddingPath != nil && s.Observer.AddingPath())
	}
	s.Observer.Update(out)
}

// TryPost drops an optional permission refresh if another owner request
// has filled the queue. Ordinary completions use Post and cannot be lost.
func (s *Session) TryPost(apply func()) {
	if s.ctx.Err() != nil {
		return
	}
	select {
	case s.Results <- apply:
		if wake := s.Observer.Wake; wake != nil {
			wake()
		}
	default:
	}
}
