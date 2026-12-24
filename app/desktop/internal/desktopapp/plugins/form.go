package plugins

import (
	"context"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (s *Session) stopFormRead() {
	if s.formRead != nil {
		s.formRead()
		s.formRead = nil
		s.readingForm = nil
		s.FormReadSince = time.Time{}
	}
}

// ReadForm follows the selected instance. It never occupies the window's
// mutation queue or prevents history from refreshing.
func (s *Session) ReadForm(parent context.Context, post func(func()), f *port.Form, done func(port.FormResult)) {
	client := s.Client
	if s.instance != f.InstanceID() || s.readingForm == f || parent.Err() != nil {
		return
	}
	s.stopFormRead()
	read, stop := context.WithCancel(parent)
	s.readingForm = f
	s.formRead, s.FormReadSince = stop, time.Now()
	id, version := f.BeginRead()
	go func() {
		ctx, cancel := context.WithTimeout(read, 15*time.Second)
		state, err := client.PluginSettings(ctx, id)
		cancel()
		post(func() {
			if read.Err() != nil {
				return
			}
			s.stopFormRead()
			done(f.Accept(version, state, err, api.ReasonOf(err) == "conflict"))
		})
	}()
}

// BeginSave captures the revision and values before the worker takes over.
func (s *Session) BeginSave(f *port.Form) (func(context.Context) func() port.FormResult, port.FormResult) {
	id, version, revision, raw, status := f.Submission()
	if status != port.FormOK {
		return nil, status
	}
	client := s.Client
	edit := api.PluginSettingsEdit{Revision: revision, Values: raw}
	return func(ctx context.Context) func() port.FormResult {
		state, err := client.SavePluginSettings(ctx, id, edit)
		return func() port.FormResult { return f.Accept(version, state, err, api.ReasonOf(err) == "conflict") }
	}, port.FormOK
}
