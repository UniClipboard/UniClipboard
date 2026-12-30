package extapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

const replaySize = 64

// Change carries only the metadata needed for a clipboard notification.
type Change struct {
	Source        string
	Ref           string
	Origin        string
	ClientWriteID string
	Parts         []engineapi.PartDescriptor
}

type changeEvent struct {
	Seq           uint64   `json:"seq"`
	Source        string   `json:"source"`
	Ref           string   `json:"ref,omitempty"`
	Origin        string   `json:"origin"`
	Kind          string   `json:"kind"`
	Formats       []string `json:"formats"`
	PartCount     int      `json:"part_count"`
	ClientWriteID string   `json:"client_write_id,omitempty"`
	TimestampMS   int64    `json:"timestamp_ms"`
}

// eventState keeps a ring of metadata and short, nonblocking subscriber queues.
type eventState struct {
	mu              sync.Mutex
	seq             uint64
	replayFloor     uint64
	ring            *[replaySize]changeEvent
	start           int
	count           int
	subscribers     map[*eventSubscriber]struct{}
	lastSystemEvent uint64
	lastSystemWrite uint64
	systemSeq       uint64
	systemDigest    [32]byte
	systemFiles     []os.FileInfo
}

type eventSubscriber struct {
	wake     chan struct{}
	pending  []changeEvent
	overflow bool
}

type cursor struct {
	Seq uint64 `json:"seq"`
}

type readyEvent struct {
	cursor
	Capabilities capabilities `json:"capabilities"`
}

func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := range len(id) {
		b := id[i]
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', b == '_', b == '-':
		default:
			return false
		}
	}
	return true
}

func eventMeta(change Change) changeEvent {
	event := changeEvent{Source: change.Source, Origin: change.Origin, Kind: "empty",
		Formats: []string{}, PartCount: len(change.Parts), TimestampMS: time.Now().UnixMilli()}
	switch event.Origin {
	case "clipboard", "remote", "external", "local":
	default:
		event.Origin = "unknown"
	}
	if event.Source == "received" && validID(change.Ref) {
		event.Ref = change.Ref
	}
	if event.Source == "system" && strings.HasPrefix(change.ClientWriteID, "ext-") && validID(change.ClientWriteID) {
		event.ClientWriteID = change.ClientWriteID
	}
	for _, p := range change.Parts {
		format := p.MIME
		switch {
		case p.Kind == engineapi.PartFile:
			format = binaryMIME
			event.Kind = "files"
		case format == clip.PNG:
			if event.Kind != "files" {
				event.Kind = "image"
			}
		case format == clip.Text || format == clip.HTML:
			if event.Kind == "empty" {
				event.Kind = "text"
			}
		default:
			continue
		}
		if !slices.Contains(event.Formats, format) {
			event.Formats = append(event.Formats, format)
		}
	}
	return event
}

// Publish records a change and returns its sequence. Slow consumers never
// block publication or retain clipboard bytes.
func (h *Handler) Publish(change Change) uint64 {
	if change.Source != "system" && change.Source != "received" {
		return 0
	}
	event := eventMeta(change)
	bus := &h.events
	bus.mu.Lock()
	defer bus.mu.Unlock()

	bus.seq++
	event.Seq = bus.seq
	if event.Source == "system" {
		bus.lastSystemEvent = event.Seq
		if event.ClientWriteID != "" {
			bus.lastSystemWrite = event.Seq
		}
	}
	if bus.ring == nil {
		bus.ring = new([replaySize]changeEvent)
	}
	if bus.count == replaySize {
		bus.replayFloor = bus.ring[bus.start].Seq
		bus.ring[bus.start] = event
		bus.start = (bus.start + 1) % replaySize
	} else {
		bus.ring[(bus.start+bus.count)%replaySize] = event
		bus.count++
	}
	for sub := range bus.subscribers {
		sub.offer(event)
	}
	return event.Seq
}

// Resync invalidates replay across a gap in the host's upstream event queue.
func (s *Service) Resync() {
	h := s.handler.Load()
	if h == nil {
		return
	}
	bus := &h.events
	bus.mu.Lock()
	defer bus.mu.Unlock()
	bus.seq++
	bus.replayFloor = bus.seq
	bus.ring = nil
	bus.start, bus.count = 0, 0
	for sub := range bus.subscribers {
		sub.invalidate()
		sub.notify()
	}
}

func (sub *eventSubscriber) invalidate() {
	clear(sub.pending)
	sub.pending = sub.pending[:0]
	sub.overflow = true
}

func (sub *eventSubscriber) offer(event changeEvent) {
	if !sub.overflow {
		if len(sub.pending) == cap(sub.pending) {
			sub.invalidate()
		} else {
			sub.pending = append(sub.pending, event)
		}
	}
	sub.notify()
}
func (sub *eventSubscriber) notify() {
	select {
	case sub.wake <- struct{}{}:
	default:
	}
}

func (bus *eventState) subscribe(lastID string) (*eventSubscriber, uint64, []changeEvent, bool) {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.subscribers) >= 8 {
		return nil, 0, nil, false
	}

	sub := &eventSubscriber{wake: make(chan struct{}, 1), pending: make([]changeEvent, 0, 32)}
	if bus.subscribers == nil {
		bus.subscribers = make(map[*eventSubscriber]struct{})
	}
	bus.subscribers[sub] = struct{}{}
	if lastID == "" {
		return sub, bus.seq, nil, false
	}

	last, err := strconv.ParseUint(lastID, 10, 64)
	if err != nil || last < bus.replayFloor || last > bus.seq {
		return sub, bus.seq, nil, true
	}
	var replay []changeEvent
	for i := range bus.count {
		event := bus.ring[(bus.start+i)%replaySize]
		if event.Seq > last {
			replay = append(replay, event)
		}
	}
	return sub, bus.seq, replay, false
}

func (bus *eventState) unsubscribe(sub *eventSubscriber) {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	delete(bus.subscribers, sub)
}

func (bus *eventState) subscriberNext(sub *eventSubscriber) (event changeEvent, resync uint64, ok bool) {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if sub.overflow {
		sub.overflow = false
		return changeEvent{}, bus.seq, true
	}
	if len(sub.pending) == 0 {
		return changeEvent{}, 0, false
	}
	event = sub.pending[0]
	copy(sub.pending, sub.pending[1:])
	sub.pending[len(sub.pending)-1] = changeEvent{}
	sub.pending = sub.pending[:len(sub.pending)-1]
	return event, 0, true
}

func (bus *eventState) current() uint64 {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	return bus.seq
}

func (bus *eventState) receiptSeq(ref string) uint64 {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	for i := bus.count - 1; i >= 0; i-- {
		event := bus.ring[(bus.start+i)%replaySize]
		if event.Source == "received" && event.Ref == ref {
			return event.Seq
		}
	}
	return bus.seq
}

func (h *Handler) serveEvents(w http.ResponseWriter, r *http.Request) {
	if !h.allowRead {
		fail(w, http.StatusForbidden, "read_disabled")
		return
	}
	revoke, _ := r.Context().Value(revocationKey).(<-chan struct{})
	if stopped(r.Context(), revoke) {
		return
	}
	sub, seq, replay, resync := h.events.subscribe(r.Header.Get("Last-Event-ID"))
	if sub == nil {
		fail(w, http.StatusTooManyRequests, "resource_exhausted")
		return
	}
	defer h.events.unsubscribe(sub)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	writer := eventWriter{out: w, control: http.NewResponseController(w), ctx: r.Context(), revoke: revoke}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	writer.authorized = func() bool {
		generation, ok := h.authenticate(token)
		return ok && generation == revoke
	}
	if !writer.event("ready", 0, readyEvent{cursor{seq}, h.capabilities()}) {
		return
	}
	if resync && !writer.event("resync", seq, cursor{seq}) {
		return
	}
	for _, event := range replay {
		if !writer.event("clipboard.changed", event.Seq, event) {
			return
		}
	}
	h.eventLoop(writer, sub)
}

func (h *Handler) eventLoop(writer eventWriter, sub *eventSubscriber) {
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-writer.ctx.Done():
			return
		case <-writer.revoke:
			return
		case <-ping.C:
			if !writer.frame(": ping\n\n") {
				return
			}
		case <-sub.wake:
			for {
				event, resync, ok := h.events.subscriberNext(sub)
				if !ok {
					break
				}
				if resync != 0 {
					ok = writer.event("resync", resync, cursor{resync})
				} else {
					ok = writer.event("clipboard.changed", event.Seq, event)
				}
				if !ok {
					return
				}
			}
		}
	}
}

type eventWriter struct {
	out        http.ResponseWriter
	control    *http.ResponseController
	ctx        context.Context
	revoke     <-chan struct{}
	authorized func() bool
}

func (w eventWriter) event(name string, id uint64, data any) bool {
	body, err := json.Marshal(data)
	if err != nil {
		return false
	}
	frame := fmt.Sprintf("event: %s\ndata: %s\n\n", name, body)
	if id != 0 {
		frame = "id: " + strconv.FormatUint(id, 10) + "\n" + frame
	}
	return w.frame(frame)
}

func (w eventWriter) frame(frame string) bool {
	if stopped(w.ctx, w.revoke) || !w.authorized() {
		return false
	}
	_ = w.control.SetWriteDeadline(time.Now().Add(requestTimeout))
	if _, err := fmt.Fprint(w.out, frame); err != nil {
		return false
	}
	return w.control.Flush() == nil
}

func stopped(ctx context.Context, revoke <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return true
	case <-revoke:
		return true
	default:
		return false
	}
}
