package plugins

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Result holds one checked value. Only export_file carries a source part.
type Result struct {
	Kind  string
	Value string
	File  plugin.ExportFileSpec
}

// ActionCall owns the result and the source grants of one invocation. A
// failure to read a granted part invalidates even an already staged result.
type ActionCall struct {
	Source
	effect  string
	maxText int64
	result  Result
}

const actionEnded = "the action has ended"

func NewActionCall(effect string, maxText int64, parts int) *ActionCall {
	a := &ActionCall{effect: effect, maxText: maxText}
	a.parts = parts
	a.kind = "action"
	a.ended = actionEnded
	return a
}

func (a *ActionCall) SetText(text string) error {
	return a.set(Result{Kind: plugin.ActionEffectCommitText, Value: text}, "this action does not return text")
}

func (a *ActionCall) OpenURL(raw string) error {
	return a.set(Result{Kind: plugin.ActionEffectOpenURL, Value: raw}, "this action does not return an open_url intent")
}

func (a *ActionCall) SetNotice(msg string) error {
	return a.set(Result{Kind: plugin.ActionEffectNotify, Value: msg}, "this action does not return a notice")
}

func (a *ActionCall) ExportFile(spec plugin.ExportFileSpec) error {
	return a.set(Result{Kind: plugin.ActionEffectExportFile, File: spec}, "this action does not return an export_file intent")
}

func (a *ActionCall) set(r Result, mismatch string) error {
	return a.change(actionEnded, func() error {
		switch {
		case a.effect != r.Kind:
			return fault.New(api.CodeInvalidArgument, mismatch)
		case a.result.Kind != "":
			return fault.New(api.CodeInvalidArgument, "the action already produced a result")
		case r.Kind == plugin.ActionEffectCommitText:
			if r.Value == "" || !utf8.ValidString(r.Value) {
				return fault.New(api.CodeInvalidArgument, "the result must be non-empty UTF-8 text")
			}
			if int64(len(r.Value)) > a.maxText {
				return fault.New(api.CodeLimitExceeded, "the result is over the representation limit")
			}
		case r.Kind == plugin.ActionEffectOpenURL && plugin.ValidatePluginOpenURL(r.Value) != nil:
			return fault.New(api.CodeInvalidArgument, "the open URL is invalid or not permitted")
		case r.Kind == plugin.ActionEffectNotify && plugin.ValidateActionNotice(r.Value) != nil:
			return fault.New(api.CodeInvalidArgument, "the notice must be non-empty single-line UTF-8 within 256 bytes")
		case r.Kind == plugin.ActionEffectExportFile && (plugin.ValidateExportFileSpec(r.File) != nil || r.File.PartIndex >= a.parts):
			return fault.New(api.CodeInvalidArgument, "the export_file spec is invalid or out of range")
		}
		a.result = r
		return nil
	})
}

// Finish publishes no partial result. A latched source or mutation fault takes
// precedence over the actor's own failure.
func (a *ActionCall) Finish(ctx context.Context, runErr error) (Result, error) {
	if sealErr := a.seal(); sealErr != nil {
		return Result{}, sealErr
	}
	// Actor errors are untrusted. Only the two public rejection classes cross
	// the boundary. Never return the actor's message or an actor-supplied SDK error.
	var remote *rpc.Error
	isRemote := errors.As(runErr, &remote) && remote != nil
	switch {
	case ctx.Err() != nil || errors.Is(runErr, context.DeadlineExceeded) || (isRemote && remote.Code == rpc.CodeTimeout):
		return Result{}, fault.New(api.CodeTimeout, "the action took too long")
	case errors.Is(runErr, plugin.ErrInvalidArgument) || (isRemote && remote.Code == rpc.CodeInvalidArgument):
		return Result{}, fault.New(api.CodeInvalidArgument, "the action rejected the input")
	case runErr != nil:
		return Result{}, fault.New(api.CodeInternal, "the action failed")
	case a.result.Kind != "":
		return a.result, nil
	}
	reason := "the action produced no result"
	switch a.effect {
	case plugin.ActionEffectOpenURL:
		reason = "the action produced no valid open_url"
	case plugin.ActionEffectNotify:
		reason = "the action produced no valid notice"
	case plugin.ActionEffectExportFile:
		reason = "the action produced no valid export_file intent"
	}
	return Result{}, fault.New(api.CodeInvalidArgument, reason)
}
