// Package cue contains display values and private role messages for the floating pill.
package cue

// Slot exposes the action identity and labels needed to render the pill.
// History IDs, expiration and dispatch details stay with the service controller.
type Slot struct {
	CueID   string
	Actions []Action
}

// Action describes one button in the current slot.
type Action struct {
	Key   string
	Title string
	Icon  string
}

// Visibility identifies a Cue across private Desktop role calls.
type Visibility struct {
	CueID string      `json:"cue_id,omitempty"`
	Send  *SendNotice `json:"send,omitempty"`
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
	Slot     *Slot
	Receive  *ReceiveSnapshot
	PrevRecv *ReceiveSnapshot // non-nil while morphing from receive -> action
	Send     *SendSnapshot
	MorphT   float32 // 0..1 morph progress (1 when settled in action mode)
	AnimTime float64 // monotonic seconds for subtle motion cues
	Language string
	Shortcut string
	Progress float32 // 1.0 = full time remaining, 0.0 = expired
	Hovered  bool
	PulseSeq int
	Closed   bool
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
