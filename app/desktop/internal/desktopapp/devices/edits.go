package devices

import (
	"context"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Write separates service I/O from publication on the serial owner. A queue
// refusal also settles any optimistic edit before the next admission.
type Write struct {
	work    func(context.Context) error
	resolve func(error)
}

// Begin binds the worker to the current service. The worker may return after
// a reconnect, when only the new authoritative read can settle the controls.
func (s *Session) Begin(w Write) func(context.Context) func() error {
	if w.work == nil {
		return nil
	}
	if s.recovering {
		w.Cancel()
		return nil
	}
	generation := s.generation
	return func(ctx context.Context) func() error {
		err := w.work(ctx)
		return func() error {
			if s.generation != generation {
				return context.Canceled
			}
			w.resolve(err)
			return err
		}
	}
}

func (w Write) Cancel() { w.resolve(context.Canceled) }

func (s *Session) Rename(client *api.Client, id string, revision int64, name string) Write {
	var updated api.PeerStatus
	return Write{work: func(ctx context.Context) error {
		var err error
		updated, err = client.RenamePeer(ctx, id, api.PeerRename{Revision: revision, Name: name})
		return err
	}, resolve: func(err error) {
		p := s.peer(id)
		if err != nil || updated.ID != id || p == nil || p.Revision != revision {
			return
		}
		if updated.Name != "" {
			p.Name = updated.Name
		}
		p.UserName = updated.UserName
		if updated.ReportedName != "" {
			p.ReportedName = updated.ReportedName
		}
		if updated.Revision > 0 {
			p.Revision = updated.Revision
		}
		if updated.DeviceInfo != nil {
			p.DeviceInfo = projectPeer(updated).DeviceInfo
		}
		p.SyncCompatibility = updated.SyncCompatibility
	}}
}

type bindingEdit struct {
	id       string
	edit     api.BindingEdit
	previous engineapi.DeviceBinding
	result   engineapi.DeviceBinding
}

// WithDirection changes one content kind. A preset changes every kind and
// resumes a paused path only when the preset allows traffic.
func WithDirection(enabled bool, policy engineapi.BindingSyncPolicy, kind string, dir engineapi.SyncDirection) (*bool, engineapi.BindingSyncPolicy) {
	policy = policy.Normalized()
	switch kind {
	case "text":
		policy.Text = dir
	case "images":
		policy.Images = dir
	case "files":
		policy.Files = dir
	case "":
		policy = engineapi.BindingSyncPolicy{Text: dir, Images: dir, Files: dir}
		if !enabled && dir != engineapi.SyncDirectionDisabled {
			enabled = true
			return &enabled, policy
		}
	}
	return nil, policy
}

func (s *Session) EditBinding(client *api.Client, id string, revision int64, enabled *bool, policy *engineapi.BindingSyncPolicy) Write {
	if policy != nil {
		normalized := policy.Normalized()
		policy = &normalized
	}
	return s.editBindings(client, []bindingEdit{{id: id, edit: api.BindingEdit{Revision: revision, Enabled: enabled, Policy: policy}}})
}

func (s *Session) SetAll(client *api.Client, id string, enabled bool) Write {
	peer := s.peer(id)
	if peer == nil {
		return Write{}
	}
	var edits []bindingEdit
	for _, b := range peer.Bindings {
		if b.State == engineapi.BindingAuthorized && b.SyncEnabled != enabled {
			edits = append(edits, bindingEdit{id: b.ID, edit: api.BindingEdit{Revision: b.Revision, Enabled: &enabled}})
		}
	}
	return s.editBindings(client, edits)
}

func (s *Session) editBindings(client *api.Client, edits []bindingEdit) Write {
	if len(edits) == 0 {
		return Write{}
	}
	for i := range edits {
		e := &edits[i]
		if b := s.binding(e.id); b != nil && b.Revision == e.edit.Revision {
			e.previous = *b
			if e.edit.Enabled != nil {
				b.SyncEnabled = *e.edit.Enabled
			}
			if e.edit.Policy != nil {
				b.Policy = *e.edit.Policy
			}
		}
	}
	return Write{work: func(ctx context.Context) error {
		for i := range edits {
			e := &edits[i]
			result, err := client.SetBindingSync(ctx, e.id, e.edit)
			if err != nil {
				return err
			}
			e.result = result
		}
		return nil
	}, resolve: func(err error) {
		// A batch can commit a prefix. Keep its returned revisions and
		// undo only our own uncommitted edits at their original revisions.
		for _, e := range edits {
			b := s.binding(e.id)
			if b == nil || b.Revision != e.edit.Revision || e.previous.ID == "" {
				continue
			}
			if e.result.ID == e.id {
				mergeBinding(b, e.result)
			} else if err != nil {
				b.SyncEnabled, b.Policy = e.previous.SyncEnabled, e.previous.Policy
			}
		}
	}}
}

func mergeBinding(b *engineapi.DeviceBinding, updated engineapi.DeviceBinding) {
	b.SyncEnabled = updated.SyncEnabled
	b.Policy = updated.Policy.Normalized()
	if updated.Revision > 0 {
		b.Revision = updated.Revision
	}
	if updated.State != "" {
		b.State = updated.State
	}
	if updated.Connection != "" {
		b.Connection = updated.Connection
	}
	if updated.ConnectionPath != "" {
		b.ConnectionPath = updated.ConnectionPath
	}
	if updated.LatencyMs > 0 {
		b.LatencyMs = updated.LatencyMs
	}
	if updated.LastCheckedMs > 0 {
		b.LastCheckedMs = updated.LastCheckedMs
	}
	if updated.LastActiveMs > 0 {
		b.LastActiveMs = updated.LastActiveMs
	}
	b.LastError = updated.LastError
}

func (s *Session) RenameChannel(client *api.Client, id string, revision int64, name string) Write {
	return s.editChannel(client, id, api.ChannelUpdate{Revision: revision, Name: &name})
}

func (s *Session) EnableChannel(client *api.Client, id string, revision int64, enabled bool) Write {
	return s.editChannel(client, id, api.ChannelUpdate{Revision: revision, Enabled: &enabled})
}

func (s *Session) AutoApply(client *api.Client, id string, revision int64, enabled bool) Write {
	return s.editChannel(client, id, api.ChannelUpdate{Revision: revision, AutoApply: &enabled})
}

func (s *Session) editChannel(client *api.Client, id string, u api.ChannelUpdate) Write {
	var previous desktopmodel.ExternalChannel
	if ch := s.channel(id); ch != nil && ch.Revision == u.Revision {
		previous = *ch
		if u.Name != nil {
			ch.Name = *u.Name
		}
		if u.Enabled != nil {
			ch.Enabled = *u.Enabled
		}
		if u.AutoApply != nil {
			ch.AutoApply = *u.AutoApply
		}
	}
	var updated api.PeerStatus
	return Write{work: func(ctx context.Context) error {
		var err error
		updated, err = client.UpdateChannel(ctx, id, u)
		return err
	}, resolve: func(err error) {
		ch := s.channel(id)
		if ch == nil || ch.Revision != u.Revision || previous.ID == "" {
			return
		}
		if err != nil {
			ch.Name, ch.Enabled, ch.AutoApply = previous.Name, previous.Enabled, previous.AutoApply
			return
		}
		if updated.ID != id {
			return
		}
		if updated.Name != "" {
			ch.Name = updated.Name
		}
		ch.Enabled, ch.AutoApply, ch.RemoteRevocation = updated.Enabled, updated.AutoApply, updated.RemoteRevocation
		if updated.Revision > 0 {
			ch.Revision = updated.Revision
		}
		if updated.LastSeen > 0 {
			ch.LastSeen = updated.LastSeen
		}
		ch.LastError = updated.LastError
	}}
}

func (s *Session) Unpair(client *api.Client, id string) Write {
	p := s.peer(id)
	if p == nil {
		return Write{}
	}
	rev := p.Revision
	return Write{work: func(ctx context.Context) error {
		if rev > 0 {
			return client.UnpairAt(ctx, id, rev)
		}
		return client.Unpair(ctx, id)
	}, resolve: func(err error) {
		if err == nil {
			s.peers = slices.DeleteFunc(s.peers, func(p desktopmodel.Peer) bool { return p.ID == id && p.Revision == rev })
		}
	}}
}

func (s *Session) RemoveBinding(client *api.Client, deviceID, id string) Write {
	p := s.peer(deviceID)
	if p == nil {
		return Write{}
	}
	i := slices.IndexFunc(p.Bindings, func(b engineapi.DeviceBinding) bool { return b.ID == id })
	if i < 0 {
		return Write{}
	}
	revision := p.Bindings[i].Revision
	return Write{work: func(ctx context.Context) error { return client.RemoveBinding(ctx, id, revision) }, resolve: func(err error) {
		if p := s.peer(deviceID); err == nil && p != nil {
			p.Bindings = slices.DeleteFunc(p.Bindings, func(b engineapi.DeviceBinding) bool { return b.ID == id && b.Revision == revision })
		}
	}}
}

func (s *Session) RemoveChannel(client *api.Client, id string) Write {
	ch := s.channel(id)
	if ch == nil {
		return Write{}
	}
	revision := ch.Revision
	return Write{work: func(ctx context.Context) error { return client.RemoveChannel(ctx, id, revision) }, resolve: func(err error) {
		if err == nil {
			s.channels = slices.DeleteFunc(s.channels, func(ch desktopmodel.ExternalChannel) bool { return ch.ID == id && ch.Revision == revision })
		}
	}}
}

func IgnoreCandidate(client *api.Client, id string) func(context.Context) error {
	return func(ctx context.Context) error { return client.IgnoreCandidate(ctx, id, true) }
}
