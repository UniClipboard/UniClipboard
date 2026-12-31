// Package plugins owns instance settings and management in a desktop session.
package plugins

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

// Session belongs to a serial owner. Describe calls follow detail selection,
// independently of presentation remounts. Only mutating operations serialize.
type Session struct {
	port.SessionState
	Client                     *api.Client
	instance, version, service string
	generation                 uint64
	definitions                []plugin.ManagementOperation
	read                       context.CancelFunc
	formRead                   context.CancelFunc
	readingForm                *port.Form
	available                  *port.Availability
	refreshAvailability        bool
	active                     *managementRun
	previous                   <-chan struct{}
}

func (s *Session) Availability() *port.Availability { return s.available }
func (s *Session) Managing() bool                   { return s.active != nil }

func (s *Session) Active() bool       { return s.instance != "" }
func (s *Session) Generation() uint64 { return s.generation }

// An event stream can reconnect to the same service. Fence old workers
// immediately, while retaining an already loaded draft for that instance.
func (s *Session) Recover(f *port.Form) {
	s.generation++
	s.stopFormRead()
	if f != nil {
		f.Invalidate()
	}
	s.resetManagement()
}

func (s *Session) resetManagement() {
	s.Cancel()
	if s.read != nil {
		s.read()
		s.read = nil
	}
	s.available = nil
	s.refreshAvailability = false
}

// Select invalidates a draft on service or instance replacement. Passing
// an empty item retires a detail without reading any other plugin.
func (s *Session) Select(ctx context.Context, post func(func()), service string, item api.PluginInfo) bool {
	client := s.Client
	changed := s.instance != item.ID || s.service != service || s.version != item.Version
	retire := changed && s.instance != ""
	if changed || !item.HasSettings {
		s.stopFormRead()
	}
	var definitions []plugin.ManagementOperation
	if port.CanManage(item) {
		definitions = item.Management
	}
	if changed || !slices.Equal(definitions, s.definitions) {
		s.resetManagement()
		s.instance, s.version, s.service = item.ID, item.Version, service
		s.definitions = definitions
	}
	if len(definitions) == 0 || s.read != nil || (s.available != nil && !s.refreshAvailability) || s.active != nil || ctx.Err() != nil {
		return retire
	}
	read, stop := context.WithCancel(ctx)
	s.read = stop
	id, previous := s.instance, s.previous
	go func() {
		if previous != nil {
			select {
			case <-previous:
			case <-read.Done():
				return
			}
		}
		work, cancel := context.WithTimeout(read, 6*time.Second)
		cmd := managementCommand(id)
		cmd.Method, cmd.Request = "describe", rand.Text()
		desc, err := client.ManagePlugin(work, cmd)
		cancel()
		result := &port.Availability{Failed: err != nil}
		for _, op := range definitions {
			if slices.Contains(desc.Available, op.ID) {
				result.Operations = append(result.Operations, op)
			}
		}
		post(func() {
			if read.Err() == nil {
				stop()
				s.read, s.refreshAvailability = nil, false
				// Preserve the mounted controls when the operation list is unchanged.
				if s.available == nil || s.available.Failed != result.Failed || !slices.Equal(s.available.Operations, result.Operations) {
					s.available = result
				}
			}
		})
	}()
	return retire
}

func (s *Session) Retry() {
	if s.available != nil && s.available.Failed {
		s.available = nil
	}
}

type managementRun struct {
	id, operation string
	cancel        context.CancelFunc
	submit        chan string
}

func (s *Session) Cancel() {
	if s.active != nil {
		s.active.cancel()
		s.active = nil
	}
}

func (s *Session) Submit(input string) {
	if s.active != nil {
		select {
		case s.active.submit <- input:
		default:
		}
	}
}

// Start binds a declared operation to the selected instance. A refresh
// waits for the prior run to finish its bounded cancellation before starting.
func (s *Session) Start(ctx context.Context, post func(func()), id string, op plugin.ManagementOperation, show func(plugin.ManagementResult), finish func(port.Outcome)) bool {
	client := s.Client
	if id != s.instance || ctx.Err() != nil {
		return false
	}
	if s.active != nil {
		if s.active.operation != op.ID {
			return false
		}
		s.Cancel()
	} else if s.available == nil || s.available.Failed || !slices.Contains(s.available.Operations, op) {
		return false
	}
	work, cancel := context.WithCancel(ctx)
	run := &managementRun{id: id, operation: op.ID, cancel: cancel, submit: make(chan string, 1)}
	previous, done := s.previous, make(chan struct{})
	// Keep the settings visible under the modal and during the follow-up
	// read. A new run always checks availability again before starting.
	if s.read != nil {
		s.read()
		s.read = nil
	}
	s.active, s.previous, s.refreshAvailability = run, done, true
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		if work.Err() != nil {
			return
		}
		result := run.run(work, client, func(snapshot engineapi.ManagementSnapshot) {
			post(func() {
				if work.Err() != nil || s.active != run {
					return
				}
				if snapshot.Expires <= time.Now().UnixMilli() {
					show(plugin.ManagementResult{})
					return
				}
				show(snapshot.ManagementResult)
			})
		})
		post(func() {
			if work.Err() != nil || s.active != run {
				return
			}
			s.Cancel()
			// The operation may have changed the instance while a form
			// read was in flight. Only its follow-up read can refresh it.
			s.stopFormRead()
			finish(result)
		})
	}()
	return true
}

func managementCommand(id string) engineapi.ManagementCommand {
	return engineapi.ManagementCommand{Instance: engineapi.PluginID(id), Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
}

func (m *managementRun) run(ctx context.Context, client *api.Client, show func(engineapi.ManagementSnapshot)) port.Outcome {
	cmd := managementCommand(m.id)
	call := func(method string) (engineapi.ManagementSnapshot, error) {
		cmd.Method = method
		cmd.Request = rand.Text()
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		defer cancel()
		return client.ManagePlugin(bounded, cmd)
	}
	desc, err := call("describe")
	if err != nil || ctx.Err() != nil {
		return port.Failed
	}
	if !slices.Contains(desc.Available, m.operation) {
		return port.Unavailable
	}
	cmd.Subject = desc.Subject
	cmd.Operation = m.operation
	out, err := call("start")
	if err != nil {
		// Recover the same mutation if its first response was lost.
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		out, err = client.ManagePlugin(bounded, cmd)
		cancel()
		if err != nil {
			return port.Failed
		}
	}
	cmd.Run = out.Run
	defer func() {
		if out.Status == "running" {
			_, _ = call("cancel")
		}
	}()
	var displayed uint64
	for out.Status == "running" && ctx.Err() == nil {
		cmd.Revision, cmd.Step, cmd.Acknowledge, cmd.Input = out.Revision, out.Step, false, ""
		if out.Kind == "wait" {
			show(out)
		} else if displayed != out.Revision {
			revealed, err := call("reveal")
			if err != nil {
				return port.Failed
			}
			show(revealed)
			displayed = out.Revision
		}
		remaining := time.Until(time.UnixMilli(out.Expires))
		if remaining <= 0 {
			return port.Failed
		}
		if out.Poll || out.Kind == "wait" {
			select {
			case <-ctx.Done():
				return port.Failed
			case <-time.After(min(remaining, 750*time.Millisecond)):
			}
		} else {
			select {
			case <-ctx.Done():
				return port.Failed
			case <-time.After(remaining):
				return port.Failed
			case cmd.Input = <-m.submit:
				cmd.Acknowledge = true
			}
		}
		if ctx.Err() != nil {
			return port.Failed
		}
		method := "read"
		if cmd.Acknowledge {
			method = "submit"
		}
		next, callErr := call(method)
		cmd.Input = ""
		if callErr != nil {
			return port.Failed
		}
		out = next
	}
	if out.Status == "succeeded" {
		return port.Succeeded
	}
	return port.Failed
}

func (s *Session) Bind() port.Session {
	return port.Session{SessionState: &s.SessionState, SessionActions: s}
}
