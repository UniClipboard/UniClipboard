package api

// Code is a stable, machine-readable error class. Programs branch on Code;
// Message is for people only.
type Code string

const (
	CodeInvalidArgument   Code = "invalid_argument"
	CodeInvalidState      Code = "invalid_state"
	CodeClosed            Code = "closed"
	CodeInUse             Code = "in_use"
	CodeConflict          Code = "conflict"
	CodeNotFound          Code = "not_found"
	CodeResourceExpired   Code = "resource_expired"
	CodeUnsupported       Code = "unsupported"
	CodePermissionDenied  Code = "permission_denied"
	CodeSyncDisabled      Code = "sync_disabled"
	CodeSuspended         Code = "suspended"
	CodeNoTargets         Code = "no_targets"
	CodeLimitExceeded     Code = "limit_exceeded"
	CodeResourceExhausted Code = "resource_exhausted"
	CodeUnavailable       Code = "unavailable"
	CodeLANUnreachable    Code = "lan_unreachable"
	CodeTimeout           Code = "timeout"
	CodeCancelled         Code = "cancelled"
	CodeIdentityMismatch  Code = "identity_mismatch"
	CodeProtocolMismatch  Code = "protocol_mismatch"
	CodeSourceChanged     Code = "source_changed"
	CodeIncomplete        Code = "incomplete"
	CodeInvalid           Code = "invalid"
	CodeExpired           Code = "expired"
	CodeRateLimited       Code = "rate_limited"
	CodeResyncRequired    Code = "resync_required"
	CodeInternal          Code = "internal"
)
