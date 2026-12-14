package usecase

import (
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

type eventsStream = events.Stream[EventKind, ObjectRef]

// commitLocked records an observable change: it advances the revision and
// emits one event per kind. Runtime.Lock must be held. Delivery never blocks.
func (e *Node) commitLocked(kinds ...EventKind) {
	e.commitObjsLocked(nil, kinds...)
}

func (e *Node) commitObjsLocked(objs []ObjectRef, kinds ...EventKind) {
	e.events.Publish(objs, kinds...)
}

func (e *Node) submissionChangedLocked(id RequestID) {
	if submission.ValidExternalID(string(id)) {
		e.commitObjsLocked([]ObjectRef{{Type: "submission", ID: string(id)}}, EventSubmissions)
	}
}

func (e *Node) commit(kinds ...EventKind) {
	e.lifetime.Lock()
	e.commitLocked(kinds...)
	e.lifetime.Unlock()
}
