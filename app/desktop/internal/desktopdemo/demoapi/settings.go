package demoapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

func (s *Server) seedSettings() {
	s.levels.Local = observability.LevelState{Configured: "info", Effective: "info", Source: "config"}
	s.levels.Remote = s.levels.Local
	s.update = api.DesktopUpdateStatus{AutoCheckUpdate: true, AutoDownloadUpdate: true}
}

func (s *Server) registerSettings() {
	s.mux.HandleFunc("GET /v1/config", readOnly(func() config.State { return s.cfg }))
	s.mux.HandleFunc("PUT /v1/config", s.saveConfig)
	s.mux.HandleFunc("GET /v1/file-cache", readOnly(s.fileCache))
	s.mux.HandleFunc("GET /v1/external-api/token", readOnly(func() api.ExternalAPIToken { return s.token }))
	s.mux.HandleFunc("POST /v1/external-api/token", s.setToken(false))
	s.mux.HandleFunc("POST /v1/external-api/token/rotate", s.setToken(true))
	s.mux.HandleFunc("GET /v1/diagnostics/log-level", readOnly(func() observability.LogLevelState { return s.levels }))
	s.mux.HandleFunc("PUT /v1/diagnostics/log-level", s.editLogLevel)
	s.mux.HandleFunc("DELETE /v1/diagnostics/log-level", s.resetLogLevel)
	s.mux.HandleFunc("GET /v1/diagnostics/telemetry", readOnly(s.telemetry))
	s.mux.HandleFunc("POST /v1/diagnostics/resource-sample", noContent)
	s.mux.HandleFunc("POST /v1/diagnostics/quick-panel-sample", noContent)
	s.mux.HandleFunc("POST /v1/diagnostics/exception", noContent)
	s.mux.HandleFunc("GET /v1/desktop/update/status", readOnly(func() api.DesktopUpdateStatus { return s.update }))
	s.mux.HandleFunc("POST /v1/desktop/update/preferences", s.updatePrefs)
	s.mux.HandleFunc("POST /v1/desktop/update/check", readOnly(func() api.DesktopUpdateSelection { return api.DesktopUpdateSelection{} }))
}

func (s *Server) saveConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string
		TOML     string
	}
	if !decode(w, r, &in) || !revisionOK(w, s.cfg.Revision, in.Revision) {
		return
	}
	next, err := config.Parse([]byte(in.TOML))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid demo configuration")
		return
	}
	if next.DeviceName != "" {
		s.status.Name = next.DeviceName
	}
	next.Sync.Relay.AccessKeySet = next.Sync.Relay.AccessKey != "" || s.cfg.Config.Sync.Relay.AccessKeySet
	next.Sync.Relay.AccessKey = ""
	s.cfg.Config = next
	s.cfg.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(in.TOML)))
	s.changed("config", "")
	reply(w, s.cfg)
}

func (s *Server) fileCache() api.FileCacheState {
	return api.FileCacheState{
		Scope: s.cfg.CacheScope, StoredBytes: 96 * mib, ReservedBytes: 8 * mib,
		Files:             []engineapi.CacheFileState{{ID: "demo-cache-file", Size: 96 * mib, Available: true, CompletedMs: s.started.UnixMilli()}},
		CustomDestination: s.cfg.Config.Storage.Inbox != "",
	}
}

func (s *Server) setToken(rotate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if rotate || s.token.Token == "" {
			s.nextID++
			s.token.Token = fmt.Sprintf("demo-token-%d", s.nextID)
		}
		reply(w, s.token)
	}
}

func (s *Server) editLogLevel(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Target  string
		Level   string
		Seconds int `json:"duration_seconds"`
	}
	if !decode(w, r, &input) {
		return
	}
	expiry := time.Now().Add(time.Duration(input.Seconds) * time.Second).UnixMilli()
	state := observability.LevelState{Configured: "info", Effective: input.Level, Source: "override", Expires: &expiry}
	*s.level(input.Target) = state
	reply(w, s.levels)
}

func (s *Server) resetLogLevel(w http.ResponseWriter, r *http.Request) {
	*s.level(r.URL.Query().Get("target")) = observability.LevelState{Configured: "info", Effective: "info", Source: "config"}
	reply(w, s.levels)
}

func (s *Server) level(target string) *observability.LevelState {
	if target == "remote" {
		return &s.levels.Remote
	}
	return &s.levels.Local
}

func (s *Server) telemetry() observability.TelemetryState {
	off := observability.SignalState{State: "disabled"}
	return observability.TelemetryState{
		Configured: s.cfg.Config.Telemetry.Enabled, Logs: off, Metrics: off, Traces: off,
		Analytics: observability.AnalyticsState{SignalState: off},
	}
}

func (s *Server) updatePrefs(w http.ResponseWriter, r *http.Request) {
	var in api.DesktopUpdatePreferences
	if !decode(w, r, &in) {
		return
	}
	if in.AutoCheckUpdate != nil {
		s.update.AutoCheckUpdate = *in.AutoCheckUpdate
	}
	if in.AutoDownloadUpdate != nil {
		s.update.AutoDownloadUpdate = *in.AutoDownloadUpdate
	}
	reply(w, s.update)
}

func noContent(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
