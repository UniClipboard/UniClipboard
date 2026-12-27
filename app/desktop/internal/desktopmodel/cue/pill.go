// Package cue contains display values and private role messages for the floating pill.
package cue

import "math"

// Slot exposes the action identity and labels needed to render the pill.
// History IDs, expiration and dispatch details stay with the service controller.
type Slot struct {
	CueID   string
	Actions []Action
}

// Action describes one button in the current slot.
type Action struct {
	HostOpen bool
	Key      string
	Title    string
	Icon     string
}

// Visibility identifies a Cue across private Desktop role calls.
type Visibility struct {
	CueID string      `json:"cue_id,omitempty"`
	Send  *SendNotice `json:"send,omitempty"`
}

// Status describes the frame committed by the native surface. Only a matching
// event and first presentation of the same service slot produce a latency.
type Status struct {
	Visible        bool   `json:"visible"`
	CueID          string `json:"cue_id,omitempty"`
	EventToFrameUS int64  `json:"event_to_frame_us,omitempty"`
}

// SendNotice identifies a Quick Panel initiated send handed off to the Cue
// coordinator so short sends show a brief completion capsule and long/large
// transfers display live progress with cancellation.
// It carries only opaque local operation/request IDs and display metadata.
type SendNotice struct {
	OperationID string `json:"operation_id"`
	RequestID   string `json:"request_id,omitempty"`
	TargetName  string `json:"target_name,omitempty"`
	TargetCount int    `json:"target_count,omitempty"`
}

// SendPhase describes the lifecycle phase of a send-progress Cue.
type SendPhase uint8

const (
	SendPhaseNone SendPhase = iota
	SendPhaseSending
	SendPhaseCompleted
	SendPhasePartial
	SendPhaseFailed
)

// SendSnapshot is the immutable, privacy-safe view model of an outbound
// transfer shown in the Floating Pill. It never contains filenames, paths,
// clipboard text, or device addresses.
type SendSnapshot struct {
	OperationID   string
	RequestID     string
	Phase         SendPhase
	TargetName    string
	TargetCount   int
	SentCount     int
	FailedCount   int
	BytesSent     int64
	TotalBytes    int64
	Indeterminate bool
	Fraction      float32
}

// ReceivePhase describes the lifecycle phase of a receive-progress Cue.
type ReceivePhase uint8

const (
	ReceivePhaseNone ReceivePhase = iota
	ReceivePhaseReceiving
	ReceivePhaseCompleted
	ReceivePhaseFailed
)

// ReceiveSnapshot is the immutable, privacy-safe view model of an inbound
// transfer shown in the Floating Pill. It never contains filenames, paths,
// clipboard text, or device addresses.
type ReceiveSnapshot struct {
	OperationID     string
	Phase           ReceivePhase
	CancelledByPeer bool
	PeerName        string
	ContentKind     string
	FileCount       int
	BytesReceived   int64
	TotalBytes      int64
	Indeterminate   bool
	Fraction        float32
}

// PillState is a thread-safe render snapshot for the Floating Pill UI.
type PillState struct {
	Slot       *Slot
	Receive    *ReceiveSnapshot
	PrevRecv   *ReceiveSnapshot // non-nil while morphing from receive -> action
	Send       *SendSnapshot
	MorphT     float32 // 0..1 transition progress, 1 when settled
	Transition WidthTransition
	AnimTime   float64 // monotonic seconds for subtle motion cues
	Language   string
	Shortcut   string
	Progress   float32 // 1.0 = full time remaining, 0.0 = expired
	Hovered    bool
	PulseSeq   int
	Closed     bool
}

// ActionVisible reports whether a slot has any actions to present.
func (s PillState) ActionVisible() bool {
	return s.Slot != nil && len(s.Slot.Actions) > 0
}

// IsMorphing reports whether the pill is actively transitioning from a
// completed receive into a follow-up Action Cue.
func (s PillState) IsMorphing() bool {
	return s.Slot != nil && s.PrevRecv != nil && s.MorphT < 1
}

// IsReceiveMode reports whether the pill is currently displaying receive state
// (receiving, completed, or failed) rather than an Action Cue.
func (s PillState) IsReceiveMode() bool {
	return s.Slot == nil && s.Receive != nil
}

// IsSendMode reports whether the pill is currently displaying outbound send
// progress or completion state.
func (s PillState) IsSendMode() bool {
	return s.Slot == nil && s.Receive == nil && s.Send != nil
}

// ActionOpacity is shared by drawing, hit testing and shortcut admission.
// The first part of a receive-to-action morph still shows only the receipt.
func (s PillState) ActionOpacity() float32 {
	if !s.ActionVisible() {
		return 0
	}
	if !s.IsMorphing() {
		return 1
	}
	opacity := EaseOutMorph((s.MorphT - .12) / .88)
	if opacity < .01 {
		return 0
	}
	return opacity
}

// PaintedActionID excludes actions that are still invisible during a transition.
func (s PillState) PaintedActionID() string {
	if s.ActionOpacity() > 0 {
		return s.Slot.CueID
	}
	return ""
}

// EaseOutMorph uses the prototype's cubic-bezier(0.22, 1, 0.36, 1).
// Solve x(u) for elapsed time before evaluating y(u). The x derivative
// stays above 0.62, so four Newton steps suffice over the whole interval.
func EaseOutMorph(t float32) float32 {
	t = max(0, min(1, t))
	u := t
	for range 4 {
		x := u * (.66 + u*(-.24+.58*u))
		u -= (x - t) / (.66 + u*(-.48+1.74*u))
	}
	inv := 1 - u
	return 1 - inv*inv*inv
}

// A visible Cue owns one width transition. Progress samples never change
// its endpoints. An interrupted transition starts at the last painted width.
type WidthTransition struct {
	From, To int
}

func (w WidthTransition) At(t float32) int {
	if t >= 1 || w.From == w.To {
		return w.To
	}
	return w.From + int(math.Round(float64(w.To-w.From)*float64(EaseOutMorph(t))))
}
