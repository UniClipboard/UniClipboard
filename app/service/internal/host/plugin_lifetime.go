package host

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/luascripts"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// PrepareStandalone holds the same locks, in the same order, as activation
// and replacement. The owner publishes the new mode before calling unlock.
func (n *Node) PrepareStandalone(ctx context.Context) (func(), error) {
	n.pluginMu.Lock()
	unlockInstall, err := luascripts.LockInstallation(n.luaDir)
	if err != nil {
		n.pluginMu.Unlock()
		return nil, err
	}
	unlock := func() {
		unlockInstall()
		n.pluginMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		unlock()
		return nil, err
	}

	// The selected disk pin may have changed since this generation started.
	// Each running alias carries the effective requirements of its own pin.
	var ids []string
	for id, s := range n.runningPlugins {
		if s.Manifest.MinDesktopVersion != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return unlock, nil
	}
	cleanup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := n.retirePlugins(cleanup, ids); err != nil {
		// Registrations are already fenced. Never reactivate them on timeout.
		n.diagnostics.Logger().Warn("host.failed", "backend", "external", "code", "incomplete")
	}
	for _, id := range ids {
		if s, ok := n.lua[id]; ok && n.luaWatcher != nil {
			_ = n.luaWatcher.Remove(s.Dir)
		}
		delete(n.pluginRevisions, id)
		delete(n.lua, id)
	}
	if len(n.lua) == 0 && n.luaWatcher != nil {
		_ = n.luaWatcher.Close()
		n.luaWatcher = nil
	}
	n.runningPluginsMu.Lock()
	for _, id := range ids {
		delete(n.runningPlugins, id)
	}
	n.runningPluginsMu.Unlock()
	if err := ctx.Err(); err != nil {
		unlock()
		return nil, err
	}
	return func() {
		unlock()
		n.hub.emit(api.Event{Kind: "config"})
	}, nil
}
