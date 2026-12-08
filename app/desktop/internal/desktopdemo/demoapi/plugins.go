package demoapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	api "github.com/uniclipboard/unic/internal/localapi"
)

const lanPluginID = "acme.lan-sync"

func (s *Server) seedPlugins() {
	s.plugins = []api.PluginInfo{
		{ID: "e2e.work", ImplementationID: lanPluginID, Name: "Demo LAN Sync", Kind: "proc", Source: "marketplace",
			Version: "1.2.0", RunningVersion: "1.2.0", Configured: true, LiveStart: true, HasSettings: true,
			Capabilities: []string{"sync"}, TransportKind: "peer_sessions", Summary: "Synthetic local-area sync connection."},
		{ID: "wx.bridge", ImplementationID: "community.wechat-ime", Name: "Demo Channel Bridge", Kind: "proc", Source: "marketplace",
			Version: "0.8.1", RunningVersion: "0.8.1", Configured: true, HasSettings: true,
			Capabilities: []string{"sync"}, TransportKind: "external", ExternalChannels: true},
	}
	s.pluginSettings = map[string]api.PluginSettings{}
	for _, p := range s.plugins {
		s.pluginSettings[p.ID] = api.PluginSettings{
			Revision: "seed", Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"label":{"type":"string","title":"Connection label"}}}`),
			Values: json.RawMessage(`{"label":"Office"}`),
		}
	}
	s.marketplace = api.PluginMarketplace{Version: 1, Source: "bundled", Plugins: []api.MarketplaceEntry{
		{ID: lanPluginID, Name: "Demo LAN Sync", Author: "UniClipboard", Category: "sync", Version: "1.2.0",
			Summary: "Browse an example sync plugin.", Repository: "https://example.invalid/lan-sync",
			Capabilities: []string{"sync"}},
		{ID: "demo.text-tools", Name: "Demo Text Tools", Author: "UniClipboard", Category: "action", Version: "1.0.0",
			Summary: "Transform clipboard text with local actions.", Description: "Example actions for local text processing.",
			Highlights: []string{"Local processing", "Uppercase conversion"}, ZeroConfig: true,
			Repository: "https://example.invalid/text-tools", Capabilities: []string{"action"}},
		{ID: "demo.link-metadata", Name: "Demo Link Metadata", Author: "UniClipboard", Category: "enricher", Version: "0.4.0",
			Summary: "Display metadata on link cards.", Repository: "https://example.invalid/link-metadata",
			Capabilities: []string{"enricher"}},
	}}
}

func (s *Server) registerPlugins() {
	s.mux.HandleFunc("GET /v1/plugins", readOnly(func() []api.PluginInfo { return s.plugins }))
	s.mux.HandleFunc("GET /v1/plugins/marketplace", readOnly(func() api.PluginMarketplace { return s.marketplace }))
	s.mux.HandleFunc("GET /v1/plugins/{id}/settings", s.readPluginSettings)
	s.mux.HandleFunc("PUT /v1/plugins/{id}/settings", s.editPluginSettings)
	s.mux.HandleFunc("POST /v1/plugins/install", s.installPlugin)
	s.mux.HandleFunc("POST /v1/plugins/{id}/start", s.setPluginRunning(true))
	s.mux.HandleFunc("POST /v1/plugins/{id}/stop", s.setPluginRunning(false))
	s.mux.HandleFunc("POST /v1/plugins/{id}/rollback", s.rollbackPlugin)
	s.mux.HandleFunc("DELETE /v1/plugins/{id}", s.uninstallPlugin)
	s.mux.HandleFunc("POST /v1/plugin-instances", s.createPluginInstance)
}

func (s *Server) settingsForPlugin(w http.ResponseWriter, id string) (api.PluginSettings, bool) {
	settings, ok := s.pluginSettings[id]
	if !ok {
		fail(w, http.StatusNotFound, "demo plugin settings not found")
	}
	return settings, ok
}

func (s *Server) readPluginSettings(w http.ResponseWriter, r *http.Request) {
	if settings, ok := s.settingsForPlugin(w, r.PathValue("id")); ok {
		reply(w, settings)
	}
}

func (s *Server) editPluginSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	settings, ok := s.settingsForPlugin(w, id)
	var edit api.PluginSettingsEdit
	if !ok || !decode(w, r, &edit) || !revisionOK(w, settings.Revision, edit.Revision) {
		return
	}
	var values map[string]any
	if json.Unmarshal(edit.Values, &values) != nil || values == nil {
		fail(w, http.StatusBadRequest, "invalid demo plugin settings")
		return
	}
	s.nextID++
	settings.Revision = fmt.Sprintf("plugin-%d", s.nextID)
	settings.Values = edit.Values
	s.pluginSettings[id] = settings
	s.changed("config", "")
	reply(w, settings)
}

func (s *Server) pluginIndex(id string) int {
	return slices.IndexFunc(s.plugins, func(p api.PluginInfo) bool { return p.ID == id })
}

func (s *Server) installPlugin(w http.ResponseWriter, r *http.Request) {
	var request api.PluginInstallRequest
	if !decode(w, r, &request) {
		return
	}
	i := slices.IndexFunc(s.marketplace.Plugins, func(p api.MarketplaceEntry) bool { return p.Repository == request.Repository })
	if i < 0 {
		fail(w, http.StatusBadRequest, "select a synthetic plugin from the demo catalogue")
		return
	}
	entry := s.marketplace.Plugins[i]
	p := api.PluginInfo{
		ID: entry.ID, ImplementationID: entry.ID, Version: entry.Version, Repository: entry.Repository,
		Name: entry.Name, Summary: entry.Summary, Kind: "proc", Source: "marketplace", Capabilities: entry.Capabilities,
		LiveStart: true, Configured: request.Enable,
	}
	if p.Configured {
		p.RunningVersion = p.Version
	}
	if index := s.pluginIndex(p.ID); index >= 0 {
		previous := s.plugins[index]
		p.HasPrevious, p.PreviousVersion, p.HasSettings = true, previous.Version, previous.HasSettings
		s.plugins[index] = p
	} else {
		s.plugins = append(s.plugins, p)
	}
	s.changed("config", "")
	reply(w, p)
}

func (s *Server) setPluginRunning(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		index := s.pluginIndex(r.PathValue("id"))
		if index < 0 {
			fail(w, http.StatusNotFound, "demo plugin not found")
			return
		}
		p := &s.plugins[index]
		p.Configured = enabled
		p.RunningVersion = ""
		if enabled {
			p.RunningVersion = p.Version
		}
		s.changed("config", "")
		reply(w, p)
	}
}

func (s *Server) rollbackPlugin(w http.ResponseWriter, r *http.Request) {
	index := s.pluginIndex(r.PathValue("id"))
	if index < 0 || !s.plugins[index].HasPrevious {
		fail(w, http.StatusNotFound, "previous demo plugin version not found")
		return
	}
	p := &s.plugins[index]
	p.Version, p.PreviousVersion = p.PreviousVersion, p.Version
	if p.Configured {
		p.RunningVersion = p.Version
	}
	s.changed("config", "")
	reply(w, p)
}

func (s *Server) uninstallPlugin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if index := s.pluginIndex(id); index >= 0 {
		s.plugins = slices.Delete(s.plugins, index, index+1)
		delete(s.pluginSettings, id)
		s.changed("config", "")
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) createPluginInstance(w http.ResponseWriter, r *http.Request) {
	var request api.PluginInstanceCreate
	if !decode(w, r, &request) || !revisionOK(w, s.cfg.Revision, request.Revision) {
		return
	}
	index := slices.IndexFunc(s.plugins, func(p api.PluginInfo) bool { return p.ImplementationID == request.ImplementationID })
	if index < 0 || request.ID == "" || s.pluginIndex(request.ID) >= 0 {
		fail(w, http.StatusBadRequest, "invalid demo plugin instance")
		return
	}
	p := s.plugins[index]
	if settings, ok := s.pluginSettings[p.ID]; ok {
		s.pluginSettings[request.ID] = settings
	}
	p.ID = request.ID
	s.plugins = append(s.plugins, p)
	s.changed("config", "")
	reply(w, p)
}
