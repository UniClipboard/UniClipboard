package receive

import (
	"iter"
	"slices"
	"time"
)

// replaceOldestOnFullInbox is Receive's sole policy for whether a full inbox
// replaces its oldest unpinned victim or rejects the newcomer.
const replaceOldestOnFullInbox = true

type entry interface {
	Expiry() time.Time
}

// Inbox owns the ordered receipt slots and their one expiry timer. The
// caller holds the publication lock, including across selection and install.
// Pin status is derived from Clipboard's live active ticket, never mirrored
// in an independently writable flag on the receipt.
type Inbox[T entry] struct {
	items  []T
	timer  *time.Timer
	expire func()
	pinned func(T) bool
}

func NewInbox[T entry](expire func(), pinned func(T) bool) Inbox[T] {
	return Inbox[T]{expire: expire, pinned: pinned}
}

func (b *Inbox[T]) IsPinned(item T) bool {
	return b.pinned != nil && b.pinned(item)
}

func (b *Inbox[T]) isPinned(item T) bool { return b.IsPinned(item) }

// Items borrows the oldest-first list until the next mutation.
func (b *Inbox[T]) Items() []T { return b.items }

func (b *Inbox[T]) visible(item T, now time.Time) bool {
	return b.isPinned(item) || now.Before(item.Expiry())
}

func (b *Inbox[T]) Visible(now time.Time) iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, item := range slices.Backward(b.items) {
			if b.visible(item, now) && !yield(item) {
				return
			}
		}
	}
}

// Oldest skips busy slots. Reclaiming bytes additionally needs the last reference.
func (b *Inbox[T]) Oldest(eligible func(T) bool) int {
	for i, item := range b.items {
		if !b.isPinned(item) && (eligible == nil || eligible(item)) {
			return i
		}
	}
	return -1
}

// Slot only plans replacement. A failed transaction leaves the victim intact.
func (b *Inbox[T]) Slot(limit int) (int, bool) {
	if len(b.items) < limit {
		return -1, true
	}
	if !replaceOldestOnFullInbox {
		return -1, false
	}
	i := b.Oldest(nil)
	return i, i >= 0
}

// Install returns the detached receipt for cleanup outside the lock.
func (b *Inbox[T]) Install(slot int, item T) (victim T) {
	if slot >= 0 {
		victim = b.remove(slot)
	}
	b.items = append(b.items, item)
	b.Schedule()
	return victim
}

func (b *Inbox[T]) remove(i int) T {
	item := b.items[i]
	b.items = slices.Delete(b.items, i, i+1)
	return item
}

func (b *Inbox[T]) Dismiss(i int) T {
	item := b.remove(i)
	b.Schedule()
	return item
}

func (b *Inbox[T]) Expire(now time.Time) (gone []T) {
	b.items = slices.DeleteFunc(b.items, func(item T) bool {
		if b.visible(item, now) {
			return false
		}
		gone = append(gone, item)
		return true
	})
	b.Schedule()
	return gone
}

// Schedule also runs when application releases a previously protected receipt.
func (b *Inbox[T]) Schedule() {
	b.Stop()
	var next time.Time
	for _, item := range b.items {
		if !b.isPinned(item) && (next.IsZero() || item.Expiry().Before(next)) {
			next = item.Expiry()
		}
	}
	if !next.IsZero() {
		b.timer = time.AfterFunc(time.Until(next), b.expire)
	}
}

func (b *Inbox[T]) Scheduled() bool { return b.timer != nil }

func (b *Inbox[T]) Stop() {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
}

func (b *Inbox[T]) Clear() {
	b.Stop()
	b.items = nil
}
