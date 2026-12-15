package host

import (
	"context"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (n *Node) SetBindingSync(ctx context.Context, id string, in api.BindingEdit) (engineapi.DeviceBinding, error) {
	out, err := n.e.UpdateBinding(ctx, engine.UpdateBindingRequest{
		ID:               id,
		ExpectedRevision: in.Revision,
		Enabled:          in.Enabled,
		Policy:           in.Policy,
	})
	return out, apiErr0(err)
}
func (n *Node) RemoveBinding(ctx context.Context, id string, revision int64) error {
	return apiErr0(n.e.RemoveBinding(ctx, engineapi.BindingRequest{ID: id, ExpectedRevision: revision}))
}
