package refresh

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	change "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Only fields named by Fields are authoritative. An empty list in a partial
// response must not clear a different reader's projection.
type Metadata struct {
	StatusUnavailable bool
	Fields            change.Set
	Saved             config.State
	Actions           []api.Action
	Plugins           []api.PluginInfo
	Backends          []api.SyncBackendInfo
	Tags              []string
	Status            api.Status
	Candidates        []desktopmodel.DeviceCandidate
}

func read(ctx context.Context, client *api.Client, fields change.Set, status *api.Status) (Metadata, error) {
	m := Metadata{Fields: fields}
	var err error
	if fields&change.Devices != 0 {
		if status != nil {
			m.Status = *status
		} else {
			m.Status, err = client.Status(ctx)
			m.StatusUnavailable = err != nil
		}
		if err != nil {
			return m, err
		}
	}
	if fields&change.Config != 0 {
		m.Saved, err = client.Config(ctx)
	}
	if fields&change.Plugins != 0 {
		m.Actions, _ = client.Actions(ctx)
		m.Plugins, _ = client.Plugins(ctx)
		m.Backends, _ = client.SyncBackends(ctx)
	}
	if err == nil && fields&change.Tags != 0 {
		m.Tags, err = client.HistoryTags(ctx)
	}
	if err == nil && fields&change.Candidates != 0 {
		m.Candidates, err = devices.ReadCandidates(ctx, client)
	}
	return m, err
}

// Reader has one incremental read and shares the session's one page slot.
// Only the serial owner changes the sets of fields each may still publish.
type Reader struct {
	panel                    bool
	pending, active, barrier change.Set
	cancel                   context.CancelFunc
	retry                    time.Time
}

// PanelReader never requests the plugin catalogue or pairing candidates.
// Their failures cannot stall panel settings or paired delivery targets.
func PanelReader() Reader { return Reader{panel: true} }

func (r *Reader) fields() change.Set {
	if r.panel {
		return change.Config | change.Devices | change.Tags
	}
	return metadata
}

// Barrier binds one admitted page. Its worker reuses the history status.
// The first page and recovery keep the original metadata order and errors.
// Only tags depend on a changed history revision.
func (r *Reader) Barrier(client *api.Client, apply func(Metadata)) func(context.Context, api.Status, bool) (func(), error) {
	scope := r.fields()
	r.barrier = scope
	return func(ctx context.Context, status api.Status, full bool) (func(), error) {
		fields := change.Tags
		if full {
			fields = scope
		}
		m, err := read(ctx, client, fields, &status)
		return func() {
			m.Fields &= r.barrier
			if m.Fields != 0 {
				r.retire(m.Fields)
				apply(m)
			}
		}, err
	}
}

func (r *Reader) Request(fields change.Set) { r.pending |= fields & r.fields() }
func (r *Reader) Deadline() time.Time       { return r.retry }

func (r *Reader) Invalidate(fields change.Set) {
	r.barrier &^= fields
	r.retire(fields)
}

func (r *Reader) retire(fields change.Set) {
	r.active &^= fields
	if r.active == 0 && r.cancel != nil {
		r.cancel()
	}
}

func (r *Reader) Recover() {
	r.Invalidate(metadata)
	r.pending = 0
	r.retry = time.Time{}
}

func (r *Reader) Update(ctx context.Context, client *api.Client, post func(func()), apply func(Metadata)) {
	if r.cancel != nil || r.pending == 0 || client == nil || ctx.Err() != nil || time.Now().Before(r.retry) {
		return
	}
	work, cancel := context.WithTimeout(ctx, 10*time.Second)
	fields := r.pending
	r.active, r.pending, r.cancel, r.retry = fields, 0, cancel, time.Time{}
	go func() {
		defer cancel()
		m, err := read(work, client, fields, nil)
		post(func() {
			m.Fields &= r.active
			r.active, r.cancel = 0, nil
			if m.Fields == 0 || ctx.Err() != nil {
				return
			}
			if err != nil {
				r.pending |= m.Fields
				r.retry = time.Now().Add(2 * time.Second)
				if m.StatusUnavailable && m.Fields&change.Devices != 0 {
					apply(Metadata{Fields: change.Devices, StatusUnavailable: true})
				}
				return
			}
			apply(m)
		})
	}()
}
