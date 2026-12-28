package settings

import (
	"reflect"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/internal/relayclient"
)

func RelayView(r config.RelaySync) model.Relay {
	return model.Relay{DefaultURL: relayclient.DefaultURL, Enabled: r.Enabled, URL: r.URL, MaxBytes: r.MaxBytes, OfficialMode: r.OfficialMode,
		AccessKeySet: r.AccessKeySet || strings.TrimSpace(r.AccessKey) != "", EnvAccessKeySet: r.EnvAccessKeySet}
}

func Fields(c config.Config) model.Fields {
	s, p := c.Sync, c.Plugins
	f := model.Fields{
		Desktop: c.Desktop, DeviceName: c.DeviceName, AuditEnabled: c.Audit.Enabled, Logging: c.Logging, Telemetry: c.Telemetry,
		History: c.History, Storage: c.Storage, ExternalAPI: preferences.ExternalAPI(c.ExternalAPI),
		Sync: model.Sync{Enabled: s.Enabled, Automatic: s.Automatic, OnRestore: s.OnRestore, Files: s.Files,
			Directories: s.Directories, LanDirect: s.LanDirect, TransportPolicy: s.TransportPolicy,
			CrossNetworkFileMaxBytes: s.CrossNetworkFileMaxBytes, Relay: RelayView(s.Relay)},
		Plugins: model.Plugins{Order: p.Order, OnError: p.OnError, MirrorURL: p.MirrorURL},
	}
	if p.Instances != nil {
		f.Plugins.Instances = make(map[string]model.Instance, len(p.Instances))
		for id, i := range p.Instances {
			f.Plugins.Instances[id] = model.Instance{Enabled: i.Enabled, Sync: preferences.BackendSync(i.Sync), OnError: i.OnError,
				Rules: i.Rules, DisabledDefaultTags: i.DisabledDefaultTags, EnabledOptionalTags: i.EnabledOptionalTags, Preview: i.Preview, Security: i.Security}
		}
	}
	return f
}

// View rebuilds only on an owner transition. Drawing never reads the service.
// A draft based on a pending plugin change cannot approve a rejected value.
func (s *Session) View() *model.Snapshot {
	if !s.projected {
		c := s.Current()
		v := model.Snapshot{Revision: c.Revision, Error: c.Error, ApplyError: c.ApplyError,
			RestartRequired: c.RestartRequired, ResolvedInbox: c.ResolvedInbox, Config: Fields(c.Config)}
		v.Config.Plugins.Review = s.review
		if s.pending != nil && !reflect.DeepEqual(c.Config.Plugins, s.saved.Config.Plugins) {
			v.Config.Plugins.Review++
		}
		s.display = v
		s.projected = true
	}
	return &s.display
}

func (s *Session) replaceSaved(saved config.State) {
	if !reflect.DeepEqual(s.saved.Config.Plugins, saved.Config.Plugins) {
		s.review += 2
	}
	s.saved = saved
	s.projected = false
}
