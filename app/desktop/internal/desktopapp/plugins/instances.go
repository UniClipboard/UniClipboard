package plugins

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Enabled chooses one mutation. Live-start instances use the running service.
// Other edits share the ordinary revision-aware settings writer.
func (s *Session) Enabled(item api.PluginInfo, on bool) (model.Edit, func(context.Context) (api.PluginInfo, error)) {
	client := s.Client
	if on && item.Incompatible != "" {
		return nil, nil
	}
	id := item.ID
	if item.LiveStart && on != (item.RunningVersion != "") {
		return nil, func(ctx context.Context) (api.PluginInfo, error) {
			if on {
				return client.StartPlugin(ctx, id)
			}
			return client.StopPlugin(ctx, id)
		}
	}
	edit := settings.ExternalPluginEnabled(id, on)
	return edit, nil
}
