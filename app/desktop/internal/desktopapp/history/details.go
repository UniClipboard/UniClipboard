package history

import (
	"context"
	"slices"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Details has a single serial owner. Bindings can inspect Content, Window
// and Reads on that owner. Only workers read streams and prepare media.
type Details struct {
	Originals  model.Originals
	Client     *api.Client
	Content    map[string]Detail
	Window     []string
	Reads      map[string]*DetailRead
	QuickPanel bool
	selected   string
}

type DetailRead struct {
	Cancel   context.CancelFunc
	Edge     int
	obsolete bool
}

func (r *DetailRead) stop() {
	if !r.obsolete {
		r.obsolete = true
		r.Cancel()
	}
}

// Visible is inclusive. Keep IDs across refreshes and prioritize the viewport
// before neighboring items on each side.
func (s *Details) Visible(first, last, count int, id func(int) string) {
	s.Window = s.Window[:0]
	if first < 0 || last < first || first >= count {
		return
	}
	last = min(last, count-1)
	for i := first; i <= last; i++ {
		s.Window = append(s.Window, id(i))
	}
	neighbors := 10
	if s.QuickPanel {
		// One extra grid row in either direction. Even a thumbnail can
		// require decoding the full source raster before resizing.
		neighbors = 3
	}
	for i := max(0, first-neighbors); i < first; i++ {
		s.Window = append(s.Window, id(i))
	}
	for i := last + 1; i <= min(count-1, last+neighbors); i++ {
		s.Window = append(s.Window, id(i))
	}
}

func (s *Details) Reset() {
	s.Window = nil
	s.selected = ""
	for _, read := range s.Reads {
		read.stop()
	}
}

func (s *Details) Drop(id string, publish func(string, bool)) {
	if read := s.Reads[id]; read != nil {
		read.stop()
	}
	if _, ok := s.Content[id]; ok {
		delete(s.Content, id)
		publish(id, true)
	}
}

func (s *Details) ReleaseOriginals(publish func(string, bool)) {
	for _, r := range s.Reads {
		if r.Edge == 0 {
			r.stop()
		}
	}
	for id, v := range s.Content {
		if v.Picture != nil && v.Picture.Edge == 0 {
			s.Drop(id, publish)
		}
	}
}

// Reconcile invalidates only missing or changed content. A newer revision
// can retry an error even when an edit already updated the metadata map.
func (s *Details) Reconcile(old, next map[string]api.HistoryItem, publish func(string, bool)) {
	for id, previous := range old {
		current, present := next[id]
		v := s.Content[id]
		if !present || model.ContentChanged(previous, current) || v.Problem != model.ContentOK && current.Revision != v.Revision {
			s.Drop(id, publish)
		}
	}
}

func (s *Details) wanted(f model.DetailFocus, id string) bool {
	_, ok := f.Items[id]
	return ok && (id == f.Selected || slices.Contains(s.Window, id))
}

func (s *Details) edge(f model.DetailFocus, id string) int {
	if f.Original && id == f.Selected {
		return 0
	}
	return thumbnailEdge(len(s.Window) + 1)
}

func (v Detail) needsPreviews(it api.HistoryItem) bool {
	return v.PreviewRevision != it.Revision && (v.Link != nil || v.canLoadPreviews(it))
}

func (s *Details) prune(f model.DetailFocus, out model.DetailOutput) bool {
	for id, read := range s.Reads {
		it := f.Items[id]
		edge := s.edge(f, id)
		wrongTier := (it.Kind == "image" || it.Kind == "files") && ((read.Edge == 0) != (edge == 0) || read.Edge > edge && edge > 0)
		if !s.wanted(f, id) || wrongTier {
			read.stop()
		}
	}
	// Exhausted retries pause neighboring reads until another selection.
	paused := false
	for id, v := range s.Content {
		if !s.wanted(f, id) || (v.Busy && s.selected != f.Selected) {
			s.Drop(id, out.Publish)
			continue
		}
		paused = paused || v.Busy
		target := s.edge(f, id)
		if v.Picture == nil || matches(v.Picture, target) {
			continue
		}
		if !f.Original && v.Picture.Edge == 0 {
			s.Drop(id, out.Publish)
			continue
		}
		if thumb := v.Picture.Thumbnail; target > 0 && v.Picture.Edge == 0 && thumb != nil && matches(thumb, target) {
			v.Picture = thumb
			s.Content[id] = v
			out.Publish(id, true)
		}
	}
	return paused
}

// Reserve the next slot for the selection. Cancelled reads continue to
// count against the four-read bound until their completion is dispatched.
func (s *Details) prioritize(id string) {
	if s.Reads[id] != nil || len(s.Reads) < model.DetailReadLimit {
		return
	}
	for _, r := range s.Reads {
		if r.obsolete {
			return
		}
	}
	for _, r := range s.Reads {
		if r.Edge > 0 {
			r.stop()
			return
		}
	}
}

func (s *Details) Update(ctx context.Context, out model.DetailOutput) {
	client := s.Client
	if client == nil || ctx.Err() != nil {
		return
	}
	f := out.Current()
	if f.Suspended {
		return
	}
	paused := s.prune(f, out)
	s.selected = f.Selected
	selected, cached := s.Content[f.Selected]
	it, exists := f.Items[f.Selected]
	reading := exists && (!cached || (selected.Picture != nil && !matches(selected.Picture, s.edge(f, f.Selected))) || selected.needsPreviews(it))
	if out.Progress != nil {
		out.Progress(f.Selected, exists && !cached, reading)
	}
	if reading {
		s.prioritize(f.Selected)
	}
	if s.Reads == nil {
		s.Reads = make(map[string]*DetailRead)
	}
	if s.Content == nil {
		s.Content = make(map[string]Detail)
	}
	for index := -1; index < len(s.Window) && len(s.Reads) < model.DetailReadLimit; index++ {
		id := f.Selected
		if index >= 0 {
			if paused {
				break
			}
			id = s.Window[index]
		}
		it, ok := f.Items[id]
		if !ok || s.Reads[id] != nil {
			continue
		}
		v, ok := s.Content[id]
		edge := s.edge(f, id)
		refresh := ok && (v.Picture == nil || matches(v.Picture, edge))
		if refresh && !v.needsPreviews(it) {
			continue
		}
		s.start(ctx, client, out, it, f.Key, edge, v, refresh)
	}
}

func (s *Details) start(ctx context.Context, client *api.Client, out model.DetailOutput, it api.HistoryItem, key string, edge int, v Detail, refresh bool) {
	id := it.ID
	job, cancel := context.WithTimeout(ctx, 8*time.Second)
	read := &DetailRead{Cancel: cancel, Edge: edge}
	s.Reads[id] = read
	var decoder model.Decoder
	var commit func(model.Detail)
	if out.Prepare != nil {
		decoder, commit = out.Prepare(id, refresh)
		decoder.Originals = s.Originals
	}
	go func() {
		defer cancel()
		if refresh {
			v.refreshPreviews(job, client, it, edge, decoder)
		} else {
			v = LoadDetail(job, client, it, edge, decoder)
		}
		out.Post(func() {
			delete(s.Reads, id)
			if ctx.Err() != nil {
				return
			}
			if out.ImageDone != nil && (it.Kind == "image" || v.Picture != nil) {
				out.ImageDone()
			}
			f := out.Current()
			if !read.obsolete && !f.Suspended && f.Key == key && s.wanted(f, id) && f.Items[id].Revision == it.Revision && (v.Picture == nil || matches(v.Picture, s.edge(f, id))) {
				prev, hadPrev := s.Content[id]
				v.retainThumbnail(prev)
				s.Content[id] = v
				if commit != nil {
					commit(v.Detail)
				}
				out.Publish(id, !refresh || !hadPrev || !samePreviews(prev, v))
			}
			s.Update(ctx, out)
		})
	}()
}

func (v *Detail) retainThumbnail(prev Detail) {
	if v.Picture == nil || v.Picture.Edge != 0 || v.Picture.Thumbnail != nil || prev.Picture == nil {
		return
	}
	if prev.Picture.Edge > 0 {
		v.Picture.Thumbnail = prev.Picture
	} else {
		v.Picture.Thumbnail = prev.Picture.Thumbnail
	}
}

func (s *Details) Cached(id string) (model.Detail, bool) {
	v, ok := s.Content[id]
	return v.Detail, ok
}

func (s *Details) Viewport() []string { return s.Window }
func (s *Details) CacheSize() int     { return len(s.Content) }
func (s *Details) Pending() int       { return len(s.Reads) }
