package plugins

import (
	"context"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	FormReadSince time.Time
}

type Session struct {
	*SessionState
	SessionActions
}

type SessionActions interface {
	ReadForm(parent context.Context, post func(func()), f *Form, done func(FormResult))
	BeginSave(f *Form) (func(context.Context) func() FormResult, FormResult)
	Enabled(item localdata.PluginInfo, on bool) (model.Edit, func(context.Context) (localdata.PluginInfo, error))
	Availability() *Availability
	Managing() bool
	Active() bool
	Generation() uint64
	Recover(f *Form)
	Select(ctx context.Context, post func(func()), service string, item localdata.PluginInfo) bool
	Retry()
	Cancel()
	Submit()
	Start(ctx context.Context, post func(func()), id string, op plugin.ManagementOperation, show func(plugin.ManagementResult), finish func(Outcome)) bool
	PairChannel(item localdata.PluginInfo, backends []localdata.SyncBackendInfo, code string, resume bool) func(context.Context) func() PairResult
}
