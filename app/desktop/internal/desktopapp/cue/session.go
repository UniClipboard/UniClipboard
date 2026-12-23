package cue

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// InitialState seeds the Cue window with an Action Cue slot, an active
// inbound ReceiveSnapshot, an outbound SendSnapshot, or combinations thereof.
type InitialState struct {
	Slot       *api.CueSlot
	Receive    *model.ReceiveSnapshot
	Send       *model.SendSnapshot
	SendNotice *model.SendNotice
}

// Initial reads the service slot and active transfers before creating a window.
// Pending sends come from the host's private Helper IPC or launcher environment.
func Initial(ctx context.Context, c *api.Client, pending func(context.Context) *model.SendNotice) InitialState {
	var initial InitialState
	if st, err := c.Cue(ctx); err == nil && st.Slot != nil {
		initial.Slot = st.Slot
	}
	if notice := pending(ctx); notice != nil {
		if op, err := c.Operation(ctx, notice.OperationID); err == nil {
			if ss, ok := SendSnapshotFromOperation(op, func(id engineapi.DeviceID) string {
				return resolvePeerDisplayName(ctx, c, id)
			}, *notice); ok {
				initial.Send = &ss
				initial.SendNotice = notice
			}
		} else if notice.OperationID != "" {
			ss := SendSnapshotFromNotice(*notice)
			initial.Send = &ss
			initial.SendNotice = notice
		}
	}
	ops, err := c.Operations(ctx, api.OperationsFilter{Active: true})
	if err != nil {
		return initial
	}
	for _, op := range ops {
		if op.Kind != engineapi.OperationReceive || !ShouldShowReceiveCue(op.Receive) {
			continue
		}
		peerName := resolvePeerDisplayName(ctx, c, op.Receive.PeerID)
		if rs, ok := ReceiveSnapshotFromOperation(op, peerName); ok {
			initial.Receive = &rs
			break
		}
	}
	return initial
}

func resolvePeerDisplayName(ctx context.Context, c *api.Client, id engineapi.DeviceID) string {
	status, err := c.Status(ctx)
	if err != nil {
		return ""
	}
	for _, p := range status.Peers {
		if engineapi.DeviceID(p.ID) != id {
			continue
		}
		return peerDisplayName(p)
	}
	return ""
}

// Session follows the service for the lifetime of one Cue window. Only the
// host knows about the native window, input regions and presentation thread.
type Session struct {
	*Controller
	ctx     context.Context
	cancel  context.CancelFunc
	client  *api.Client
	execute func(*api.ActionOutput) error

	expiredSlot chan string
	opsWake     chan struct{}
	cueWake     chan struct{}

	peerMu          sync.RWMutex
	peerNames       map[engineapi.DeviceID]string
	activeReceiveID atomic.Value
	activeSendMu    sync.Mutex
	activeSend      model.SendNotice
}

// NewSession seeds the controller and transfer polling state before the first frame.
func NewSession(ctx context.Context, client *api.Client, cfg config.DesktopCue, initial InitialState, execute func(*api.ActionOutput) error) *Session {
	ctx, cancel := context.WithCancel(ctx)
	s := &Session{
		ctx:         ctx,
		cancel:      cancel,
		client:      client,
		execute:     execute,
		expiredSlot: make(chan string, 1),
		opsWake:     make(chan struct{}, 1),
		cueWake:     make(chan struct{}, 1),
	}
	duration := time.Duration(cfg.DurationOrDefault()) * time.Millisecond
	s.Controller = NewController(duration, cfg.Shortcut, s.sendKeepAlive)

	now := time.Now()
	if initial.Receive != nil {
		s.UpdateReceive(*initial.Receive, now)
		s.activeReceiveID.Store(initial.Receive.OperationID)
	} else {
		s.activeReceiveID.Store("")
	}
	if initial.Send != nil {
		s.UpdateSend(*initial.Send, now)
		if initial.Send.Phase == model.SendPhaseSending {
			notice := model.SendNotice{
				OperationID: initial.Send.OperationID,
				RequestID:   initial.Send.RequestID,
				TargetName:  initial.Send.TargetName,
				TargetCount: initial.Send.TargetCount,
			}
			if initial.SendNotice != nil {
				notice = *initial.SendNotice
			}
			s.setActiveSend(notice)
		}
	}
	if initial.Slot != nil {
		s.Update(*initial.Slot, now)
	}
	return s
}

// Context ends when the role stops or its last overlay closes.
func (s *Session) Context() context.Context { return s.ctx }

// Stop releases the event stream, outstanding reads and keepalive requests.
func (s *Session) Stop() {
	s.cancel()
	s.Close()
}

func (s *Session) setActiveSend(notice model.SendNotice) {
	s.activeSendMu.Lock()
	s.activeSend = notice
	s.activeSendMu.Unlock()
}

func (s *Session) getActiveSend() model.SendNotice {
	s.activeSendMu.Lock()
	defer s.activeSendMu.Unlock()
	return s.activeSend
}

func (s *Session) clearActiveSend(opID string) {
	s.activeSendMu.Lock()
	if opID == "" || s.activeSend.OperationID == opID {
		s.activeSend = model.SendNotice{}
	}
	s.activeSendMu.Unlock()
}

func (s *Session) sendKeepAlive(cueID string) {
	go func() {
		kctx, kcancel := context.WithTimeout(s.ctx, 2*time.Second)
		defer kcancel()
		state, err := s.client.KeepAliveCue(kctx, cueID)
		if err == nil && state.Slot == nil {
			select {
			case s.expiredSlot <- cueID:
			case <-s.ctx.Done():
			}
		}
	}()
}

func (s *Session) wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *Session) LoadPeers() {
	pctx, pcancel := context.WithTimeout(s.ctx, time.Second)
	defer pcancel()
	st, err := s.client.Status(pctx)
	if err != nil {
		return
	}
	m := make(map[engineapi.DeviceID]string, len(st.Peers))
	for _, p := range st.Peers {
		name := peerDisplayName(p)
		if name != "" {
			m[engineapi.DeviceID(p.ID)] = name
		}
	}
	s.peerMu.Lock()
	s.peerNames = m
	s.peerMu.Unlock()
}

func (s *Session) resolvePeerName(id engineapi.DeviceID) string {
	s.peerMu.RLock()
	name := s.peerNames[id]
	s.peerMu.RUnlock()
	if name != "" {
		return name
	}
	s.LoadPeers()
	s.peerMu.RLock()
	name = s.peerNames[id]
	s.peerMu.RUnlock()
	return name
}

func peerDisplayName(p api.PeerStatus) string {
	if p.Name != "" {
		return p.Name
	}
	if p.UserName != "" {
		return p.UserName
	}
	return p.ReportedName
}

// Changes returns the coalesced wakeups and ordered slot clear events.
func (s *Session) Changes() (expired <-chan string, operations, slots <-chan struct{}) {
	return s.expiredSlot, s.opsWake, s.cueWake
}

// Watch reconnects the service stream until the window session ends.
func (s *Session) Watch() {
	for s.ctx.Err() == nil {
		_ = s.client.Events(s.ctx, func(ev api.Event) {
			switch ev.Kind {
			case "operations":
				s.wake(s.opsWake)
			case "cue.updated":
				s.wake(s.cueWake)
			case "cue.cleared":
				if ev.Info != "" {
					select {
					case s.expiredSlot <- ev.Info:
					case <-s.ctx.Done():
					}
				}
			}
		})
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Receiving and Sending limit periodic reads to tracked transfers.
func (s *Session) Receiving() bool {
	return s.activeReceiveID.Load().(string) != ""
}

func (s *Session) Sending() bool {
	return s.getActiveSend().OperationID != ""
}

// ReadReceive resolves a tracked operation before accepting another transfer.
// A discarded operation clears the matching capsule with ReceivePhaseNone.
func (s *Session) ReadReceive() (model.ReceiveSnapshot, bool) {
	tracked, _ := s.activeReceiveID.Load().(string)
	rctx, rcancel := context.WithTimeout(s.ctx, time.Second)
	ops, err := s.client.Operations(rctx, api.OperationsFilter{})
	rcancel()
	if err != nil {
		return model.ReceiveSnapshot{}, false
	}
	target := selectReceiveOperation(ops, tracked)
	if target == nil {
		if tracked != "" {
			s.activeReceiveID.Store("")
			s.wake(s.cueWake)
		}
		return model.ReceiveSnapshot{}, false
	}
	if target.Receive.State == engineapi.ReceiveDiscarded {
		s.activeReceiveID.Store("")
		return model.ReceiveSnapshot{OperationID: string(target.ID)}, true
	}
	rs, ok := ReceiveSnapshotFromOperation(*target, s.resolvePeerName(target.Receive.PeerID))
	if ok && rs.Phase == model.ReceivePhaseCompleted {
		s.wake(s.cueWake)
	}
	return rs, ok
}

func selectReceiveOperation(ops []engine.Operation, tracked string) *engine.Operation {
	var foundTracked, activeOp *engine.Operation
	for i := range ops {
		op := &ops[i]
		if op.Kind != engineapi.OperationReceive || op.Receive == nil {
			continue
		}
		if tracked != "" && string(op.ID) == tracked {
			foundTracked = op
		}
		if activeOp == nil && ShouldShowReceiveCue(op.Receive) {
			activeOp = op
		}
	}
	if foundTracked != nil {
		return foundTracked
	}
	return activeOp
}

// ReadSend accepts a new handoff or refreshes the tracked operation. Only a
// new handoff may display progress before the service materializes the record.
// A cancelled or superseded send clears its capsule with SendPhaseNone.
func (s *Session) ReadSend(in *model.SendNotice) (model.SendSnapshot, model.SendNotice, bool) {
	var notice model.SendNotice
	if in != nil {
		notice = *in
		s.setActiveSend(notice)
	} else {
		notice = s.getActiveSend()
	}
	if notice.OperationID == "" {
		return model.SendSnapshot{}, notice, false
	}
	ctx, cancel := context.WithTimeout(s.ctx, time.Second)
	op, err := s.client.Operation(ctx, notice.OperationID)
	cancel()
	if err != nil {
		if in != nil {
			return SendSnapshotFromNotice(notice), notice, true
		}
		return model.SendSnapshot{}, notice, false
	}
	ss, ok := SendSnapshotFromOperation(op, s.resolvePeerName, notice)
	if !ok {
		s.clearActiveSend(notice.OperationID)
		return model.SendSnapshot{OperationID: notice.OperationID}, notice, true
	}
	return ss, notice, true
}

// ReadSlot rejects a refresh for a different slot.
func (s *Session) ReadSlot(ctx context.Context, id string) *api.CueSlot {
	st, err := s.client.Cue(ctx)
	if err != nil || st.Slot == nil || (id != "" && st.Slot.CueID != id) {
		return nil
	}
	return st.Slot
}

func (s *Session) PresentReceive(rs model.ReceiveSnapshot) {
	s.UpdateReceive(rs, time.Now())
	if rs.Phase == model.ReceivePhaseReceiving {
		s.activeReceiveID.Store(rs.OperationID)
	} else {
		s.activeReceiveID.Store("")
	}
}

func (s *Session) PresentSend(ss model.SendSnapshot, notice model.SendNotice) {
	s.UpdateSend(ss, time.Now())
	if ss.Phase == model.SendPhaseSending {
		notice.OperationID = ss.OperationID
		notice.RequestID = ss.RequestID
		s.setActiveSend(notice)
	} else {
		s.clearActiveSend(ss.OperationID)
	}
}

// Stop tracking before the host starts the asynchronous discard or cancellation.
func (s *Session) StopReceive(opID string) {
	s.activeReceiveID.Store("")
	s.ClearReceive(opID)
}

func (s *Session) StopSend(opID string) {
	s.clearActiveSend(opID)
	s.ClearSend(opID)
}

func (s *Session) Activate(cueID, actionKey string) {
	_ = Trigger(s.ctx, s.client, cueID, actionKey, "cue-", s.execute)
}

func (s *Session) Dismiss(cueID string) {
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
	defer cancel()
	_ = s.client.DismissCue(ctx, cueID)
}

func (s *Session) Discard(opID string) {
	if opID != "" {
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		defer cancel()
		_ = s.client.DiscardReceive(ctx, opID)
	}
}

func (s *Session) Cancel(reqID string) {
	if reqID != "" {
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		defer cancel()
		_ = s.client.CancelSubmission(ctx, reqID)
	}
}
