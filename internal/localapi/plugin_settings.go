package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
)

type PluginActionInfo = localdata.PluginActionInfo

type PluginText = localdata.PluginText

type PluginInfo = localdata.PluginInfo

type PluginSettings = localdata.PluginSettings

type PluginSettingsEdit struct {
	Revision string          `json:"revision"`
	Values   json.RawMessage `json:"values"`
}

type MarketplaceAsset = localdata.MarketplaceAsset

type MarketplaceEntry = localdata.MarketplaceEntry

type MarketplaceText = localdata.MarketplaceText

type PluginMarketplace = localdata.PluginMarketplace

type MarketplaceSelection struct {
	plugin.HostRequirements
	ID      string `json:"id"`
	Version string `json:"version"`
}

type PluginInstallRequest struct {
	Selection  *MarketplaceSelection `json:"selection,omitempty"`
	Repository string                `json:"repository"`
	Ref        string                `json:"ref,omitempty"`
	Path       string                `json:"path,omitempty"`
	Build      bool                  `json:"build,omitempty"`
	Replace    bool                  `json:"replace,omitempty"`
	Enable     bool                  `json:"enable,omitempty"`
}

func (c *Client) Plugins(ctx context.Context) (out []PluginInfo, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/plugins", nil, &out)
	return
}

func (c *Client) PluginMarketplace(ctx context.Context, refresh bool) (out PluginMarketplace, err error) {
	path := "/v1/plugins/marketplace"
	if refresh {
		path += "?refresh=1"
	}
	err = c.do(ctx, http.MethodGet, path, nil, &out)
	return
}

func (c *Client) CachedPluginMarketplace(ctx context.Context) (out PluginMarketplace, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/plugins/marketplace?cache_only=1", nil, &out)
	return
}

func (c *Client) InstallPlugin(ctx context.Context, in PluginInstallRequest) (out PluginInfo, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugins/install", in, &out)
	return
}

func (c *Client) StartPlugin(ctx context.Context, id string) (out PluginInfo, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugins/"+url.PathEscape(id)+"/start", nil, &out)
	return
}

func (c *Client) StopPlugin(ctx context.Context, id string) (out PluginInfo, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugins/"+url.PathEscape(id)+"/stop", nil, &out)
	return
}

func (c *Client) UninstallPlugin(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/plugins/"+url.PathEscape(id), nil, nil)
}

func (c *Client) RollbackPlugin(ctx context.Context, id string) (out PluginInfo, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugins/"+url.PathEscape(id)+"/rollback", nil, &out)
	return
}

func (c *Client) PluginSettings(ctx context.Context, id string) (out PluginSettings, err error) {
	err = c.do(ctx, http.MethodGet, "/v1/plugins/"+url.PathEscape(id)+"/settings", nil, &out)
	return
}

func (c *Client) SavePluginSettings(ctx context.Context, id string, in PluginSettingsEdit) (out PluginSettings, err error) {
	err = c.do(ctx, http.MethodPut, "/v1/plugins/"+url.PathEscape(id)+"/settings", in, &out)
	return
}

type PluginInstanceCreate struct {
	ID               string `json:"id"`
	ImplementationID string `json:"implementation_id"`
	Revision         string `json:"revision"`
}

func (c *Client) CreatePluginInstance(ctx context.Context, in PluginInstanceCreate) (out PluginInfo, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugin-instances", in, &out)
	return
}

func (c *Client) ManagePlugin(ctx context.Context, in engineapi.ManagementCommand) (out engineapi.ManagementSnapshot, err error) {
	err = c.do(ctx, http.MethodPost, "/v1/plugin-management", in, &out)
	return
}
