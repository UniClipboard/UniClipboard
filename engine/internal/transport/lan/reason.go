package lan

import (
	"context"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

type lanFaultSpec struct {
	code      api.Code
	msg       string
	retryable bool
}

var lanFailureSpecs = map[Failure]lanFaultSpec{
	Unconfirmed:      {api.CodeTimeout, "peer delivery receipt is unconfirmed", false},
	SyncDisabled:     {api.CodeSyncDisabled, "LAN Direct file sync is disabled", false},
	FilesDisabled:    {api.CodeSyncDisabled, "LAN Direct file sync is disabled", false},
	Unsupported:      {api.CodeUnsupported, "the device does not support LAN Direct reception", false},
	Busy:             {api.CodeResourceExhausted, "the device cannot reserve space for the LAN Direct transfer", true},
	DiskFull:         {api.CodeResourceExhausted, "the device cannot reserve space for the LAN Direct transfer", true},
	Rejected:         {api.CodePermissionDenied, "the device rejected the LAN Direct offer", false},
	UserCancelled:    {api.CodeCancelled, "the receiver cancelled the LAN Direct transfer", false},
	TokenUnavailable: {api.CodeUnavailable, "LAN Direct could not create a transfer token", false},
	InvalidManifest:  {api.CodeInvalidArgument, "LAN Direct manifest is invalid", false},
	SourceChanged:    {api.CodeSourceChanged, "the LAN Direct file source changed", false},
}

// Reason translates a LAN Direct transport failure to a stable Engine fault.
func Reason(reason Failure) *fault.Error {
	if reason == Interrupted {
		return fault.Context(context.Canceled)
	}
	spec, ok := lanFailureSpecs[reason]
	if !ok {
		return fault.Retryable(fault.New(api.CodeLANUnreachable, "the device is unreachable over the local network"))
	}
	err := fault.New(spec.code, spec.msg)
	if spec.retryable {
		return fault.Retryable(err)
	}
	return err
}
