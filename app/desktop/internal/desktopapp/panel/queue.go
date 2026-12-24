// Package panel owns the ordered selection and a single merge attempt per opening.
package panel

import (
	"context"
	"maps"
	"slices"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Queue runs on the opening's owner. Only an immutable work snapshot leaves it.
type Queue struct {
	ids                    []string
	sizes                  []int
	items                  map[string]model.Item
	separator              string
	generation             uint64
	cancel                 context.CancelFunc
	started                time.Time
	requestID, committedID string
	unconfirmed            bool
}

// IDs returns a read-only view until the next selection change.
func (q *Queue) IDs() []string       { return q.ids }
func (q *Queue) Order(id string) int { return slices.Index(q.ids, id) + 1 }
func (q *Queue) Busy() bool          { return q.cancel != nil }
func (q *Queue) Started() time.Time  { return q.started }
func (q *Queue) Generation() uint64  { return q.generation }
func (q *Queue) RequestID() string   { return q.requestID }
func (q *Queue) CommittedID() string { return q.committedID }
func (q *Queue) Separator() string {
	if q.separator == "" {
		return "nl"
	}
	return q.separator
}

func (q *Queue) Invalidate() {
	q.generation++
	q.sizes = nil
	if q.cancel != nil {
		q.cancel()
		q.cancel = nil
	}
	q.started = time.Time{}
	q.requestID, q.committedID, q.unconfirmed = "", "", false
}

func (q *Queue) Clear() {
	q.Invalidate()
	q.ids = nil
	q.items = nil
}

func (q *Queue) Add(id string, item model.Item) bool {
	if q.items == nil {
		q.items = make(map[string]model.Item)
	}
	_, ok := q.items[id]
	if !ok {
		q.Invalidate()
		q.ids = append(q.ids, id)
	}
	q.items[id] = item
	return !ok
}

func (q *Queue) Refresh(id string, item model.Item) {
	if _, ok := q.items[id]; ok {
		q.items[id] = item
	}
}

func (q *Queue) Remove(id string) {
	q.Invalidate()
	if idx := slices.Index(q.ids, id); idx >= 0 {
		q.ids = slices.Delete(q.ids, idx, idx+1)
	}
	delete(q.items, id)
}

func (q *Queue) Toggle(id string, item model.Item) bool {
	if _, ok := q.items[id]; ok {
		q.Remove(id)
		return false
	}
	return q.Add(id, item)
}

func (q *Queue) Move(idx, delta int) bool {
	to := idx + delta
	if idx < 0 || idx >= len(q.ids) || to < 0 || to >= len(q.ids) {
		return false
	}
	q.Invalidate()
	q.ids[idx], q.ids[to] = q.ids[to], q.ids[idx]
	return true
}
func (q *Queue) Reorder(id string, to int) bool {
	from := slices.Index(q.ids, id)
	if from < 0 || to < 0 || to >= len(q.ids) || from == to {
		return false
	}
	q.Invalidate()
	q.ids = slices.Delete(q.ids, from, from+1)
	q.ids = slices.Insert(q.ids, to, id)
	return true
}
func (q *Queue) Reverse() bool {
	if len(q.ids) < 2 {
		return false
	}
	q.Invalidate()
	slices.Reverse(q.ids)
	return true
}

func (q *Queue) SetSeparator(id string) bool {
	if _, ok := model.Separator(id); !ok || q.Separator() == id {
		return false
	}
	q.Invalidate()
	q.separator = id
	return true
}

func (q *Queue) Blocker() model.Blocker {
	if len(q.ids) < 2 {
		return model.TooFew
	}
	for _, id := range q.ids {
		it := q.items[id]
		if it.Lost {
			return model.Missing
		}
		switch it.Kind {
		case model.Text, model.RichText, model.Code, model.Link:
		default:
			return model.NonText
		}
		if it.NoPlainText {
			return model.NoPlainText
		}
	}
	return model.Allowed
}

// FailedPaste preserves only the selected identities and facts required to
// retry a committed merge. The host supplies the outcome before dismissal.
func (q *Queue) FailedPaste(failed bool) *model.Resume {
	if !failed || q.committedID == "" || len(q.ids) < 2 {
		return nil
	}
	return &model.Resume{
		IDs: slices.Clone(q.ids), Sizes: slices.Clone(q.sizes), Items: maps.Clone(q.items),
		Separator: q.Separator(), RequestID: q.requestID, CommittedID: q.committedID,
	}
}

// Restore takes ownership of a single-use resume value. No action is started.
func (q *Queue) Restore(r model.Resume) {
	q.Invalidate()
	q.ids, q.items, q.separator, q.sizes = r.IDs, r.Items, r.Separator, r.Sizes
	q.requestID, q.committedID = r.RequestID, r.CommittedID
}

func Item(kind model.Kind, lost bool, it api.HistoryItem) model.Item {
	_, plain := findPlainTextPart(it)
	return model.Item{Kind: kind, Lost: lost, NoPlainText: len(it.Parts) > 0 && !plain}
}

// Merge posts completion through the host's blur-aware dispatcher. A canceled
// edit cannot hand its result to the next selection or opening.
func (q *Queue) Merge(ctx context.Context, client *api.Client, items map[string]api.HistoryItem, now time.Time, post func(context.Context, func()), done func(string, uint64)) {
	if q.Busy() || q.Blocker() != model.Allowed || ctx.Err() != nil {
		return
	}
	gen := q.generation
	if q.committedID != "" {
		done(q.committedID, gen)
		return
	}
	if q.requestID == "" {
		q.requestID = mergeRequestID()
	}
	requestID, unconfirmed := q.requestID, q.unconfirmed
	ids := slices.Clone(q.ids)
	cached := make(map[string]api.HistoryItem, len(ids))
	for _, id := range ids {
		if it, ok := items[id]; ok {
			cached[id] = it
		}
	}
	sep, _ := model.Separator(q.Separator())
	input := mergeInput{ids: ids, cached: cached, sep: sep, sizes: make([]int, len(ids))}
	copy(input.sizes, q.sizes)
	mergeCtx, cancel := context.WithCancel(ctx)
	q.cancel, q.started = cancel, now
	go func() {
		callCtx, stop := context.WithTimeout(mergeCtx, 15*time.Second)
		defer stop()
		id, next, unknown, err := input.submit(callCtx, client, requestID, unconfirmed)
		post(mergeCtx, func() {
			defer cancel()
			if gen != q.generation || mergeCtx.Err() != nil {
				return
			}
			q.cancel, q.started = nil, time.Time{}
			q.requestID, q.unconfirmed, q.sizes = next, unknown, input.sizes
			if err != nil {
				done("", gen)
				return
			}
			q.committedID = id
			done(id, gen)
		})
	}()
}

func Content(it api.HistoryItem) model.Kind {
	switch it.Kind {
	case "text":
		for _, part := range it.Parts {
			if part.MIME == "text/html" {
				return model.RichText
			}
		}
		return model.Text
	case "image":
		return model.Image
	case "directory", "directory_reference":
		return model.Folder
	case "files":
		return model.File
	}
	return model.Kind(it.Kind)
}
