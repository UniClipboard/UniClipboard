package cuehelper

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
