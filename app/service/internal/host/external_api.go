package host

import (
	"context"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

// ConfigureExternal applies the profile setting to the persistent generation.
func (n *Node) ConfigureExternal(cfg config.ExternalAPI) error {
	if n.serviceInfo().Mode == servicelifecycle.ModeCLITemporary {
		return nil
	}
	return n.external.Configure(preferences.ExternalAPI(cfg))
}

func (n *Node) ExternalAPIStatus() (bool, string)       { return n.external.Status() }
func (n *Node) ExternalAPIToken() (string, error)       { return n.external.Token() }
func (n *Node) EnsureExternalAPIToken() (string, error) { return n.external.EnsureToken() }
func (n *Node) RotateExternalAPIToken() (string, error) { return n.external.RotateToken() }

func (n *Node) ExternalSystemAvailable() bool {
	a := &n.adapter
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready && time.Now().Before(a.until)
}

func (n *Node) ExternalSystemSnapshot(ctx context.Context) (clip.Snapshot, error) {
	return n.clip.Read(ctx)
}

func (n *Node) ExternalSystemCopy(ctx context.Context, content engineapi.ContentID, id engineapi.RequestID) (uint64, error) {
	applied, err := n.adapter.command(ctx, api.DesktopCommand{Kind: "external-copy", ContentID: content, RequestID: string(id)})
	return applied.Sequence, err
}
