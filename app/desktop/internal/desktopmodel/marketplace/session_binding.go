package marketplace

import (
	"context"
	"time"

	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/localdata"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	Installed            []localdata.PluginInfo
	Tasks                []*Task
	Catalog              localdata.PluginMarketplace
	Loaded               bool
	LoadingSince         time.Time
	Explicit, Refreshing bool
}

type Session struct {
	*SessionState
	SessionActions
}

type SessionActions interface {
	ApplyEnabled(id string, on bool, live *localdata.PluginInfo)
	HasData() bool
	Loading() bool
	Recover()
	Visit(visible, browsing bool, publish func(warning string, err error)) bool
	Refresh(publish func(string, error)) bool
	Task(id string) *Task
	Cancel(id string) bool
	Find(id string) (localdata.PluginInfo, bool)
	CanUpdate(installed localdata.PluginInfo, entry localdata.MarketplaceEntry) bool
	Updates(visit func(localdata.MarketplaceEntry, localdata.PluginInfo)) int
	Install(choice Install, label, instance string, done func(Outcome)) bool
	Uninstall(id string, done func(error, bool)) func(context.Context) func()
	Rollback(id string, done func(error)) func(context.Context) func()
	Stages(cfg form.Fields) Stages
	Filter(query, category, language string) []localdata.MarketplaceEntry
}
