package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/app/service/internal/luascripts"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

func (n *Node) pluginHost() luascripts.HostVersions {
	if n.serviceInfo == nil {
		return luascripts.HostVersions{}
	}
	info := n.serviceInfo()
	return luascripts.HostVersions{Service: info.ServiceVersion, Desktop: info.DesktopVersion}
}

// CheckPluginEnablement covers switches persisted through the general config
// route. Existing quarantined entries must not block unrelated edits.
func (n *Node) CheckPluginEnablement(old, next config.Config) error {
	if n.luaDir == "" {
		return nil
	}
	previous := old.ExternalPlugins()
	var found map[string]luascripts.Script
	for _, id := range next.ExternalPlugins() {
		impl := next.PluginImplementation(id)
		if slices.Contains(previous, id) && old.PluginImplementation(id) == impl {
			continue
		}
		if found == nil {
			found, _ = luascripts.Scan(n.luaDir)
		}
		s, err := luascripts.ResolveInstance(found, impl, id)
		if err != nil {
			return err
		}
		if err := n.pluginHost().Check(s.Manifest.HostRequirements); err != nil {
			return err
		}
	}
	return nil
}

func (n *Node) Plugins(context.Context) ([]api.PluginInfo, error) {
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	return n.pluginsLocked(), nil
}

func (n *Node) pluginDisplayIcon(s luascripts.Script) (string, []byte) {
	if s.Commit == "" || !strings.HasSuffix(s.Manifest.Icon, ".png") {
		return s.DisplayIcon()
	}
	if png, ok := n.pluginIcons[s.Dir]; ok {
		return "", slices.Clone(png)
	}
	if n.pluginIcons == nil || len(n.pluginIcons) >= 128 {
		n.pluginIcons = make(map[string][]byte)
	}
	_, png := s.DisplayIcon()
	n.pluginIcons[s.Dir] = png
	return "", slices.Clone(png)
}

func (n *Node) pluginsLocked() []api.PluginInfo {
	out := []api.PluginInfo{}
	if n.luaDir == "" {
		return out
	}
	host := n.pluginHost()
	found, _ := luascripts.Scan(n.luaDir)
	cfg := n.cfg.Current()
	enabled := cfg.ExternalPlugins()
	for id, in := range cfg.Plugins.Instances {
		if in.Implementation != "" {
			if s, err := luascripts.ResolveInstance(found, in.Implementation, id); err == nil {
				found[id] = s
			}
		}
	}
	for id, s := range n.runningPlugins {
		if _, ok := found[id]; !ok {
			found[id] = s
		}
	}
	type displayIcon struct {
		name string
		png  []byte
	}
	icons := make(map[string]displayIcon)
	for id, s := range found {
		running, active := n.runningPlugins[id]
		wanted := slices.Contains(enabled, id)
		needsSettings := false
		if wanted && !active && s.Schema != nil {
			_, err := s.RuntimeConfig(n.luaDir, nil)
			needsSettings = luascripts.MissingRequiredSettings(err)
		}
		liveStart := canStartLive(s)
		restart := active && (!wanted || !running.Same(s)) || wanted && !active && !needsSettings && !liveStart
		if !restart && active && s.Manifest.Kind == "go" && s.Schema != nil {
			revision, _, err := s.ReadSettings(n.luaDir)
			restart = err != nil || revision != n.pluginRevisions[id]
		}
		source := s.SourceKind
		if source == "" {
			source = "local"
		}
		icon, ok := icons[s.Dir]
		if !ok {
			icon.name, icon.png = n.pluginDisplayIcon(s)
			icons[s.Dir] = icon
		}
		var actions []api.PluginActionInfo
		for _, a := range s.Manifest.Actions {
			actions = append(actions, api.PluginActionInfo{
				ID:          a.ID,
				Key:         id + "/" + a.ID,
				Title:       a.Title,
				Accepts:     slices.Clone(a.Accepts),
				Placements:  slices.Clone(a.Placements),
				PostActions: slices.Clone(a.PostActions),
				TimeoutMS:   a.TimeoutMS,
			})
		}
		var incompatible string
		if err := host.Check(s.Manifest.HostRequirements); err != nil {
			incompatible = err.Error()
		}
		out = append(out, api.PluginInfo{
			HostRequirements: s.Manifest.HostRequirements,
			Incompatible:     incompatible,
			ID:               id,
			ImplementationID: s.Manifest.ID,
			Name:             s.Manifest.Name,
			Icon:             icon.name,
			IconPNG:          icon.png,
			Summary:          s.Manifest.Summary,
			I18N:             pluginTexts(s.Manifest.I18N),
			Version:          s.Manifest.Version,
			Kind:             s.Manifest.Kind,
			Source:           source,
			Repository:       s.Repository,
			Commit:           s.Commit,
			HasPrevious:      s.HasPrevious,
			PreviousVersion:  s.PreviousVersion,
			Events:           slices.Clone(s.Manifest.Events),
			Actions:          actions,
			Capabilities:     slices.Clone(s.Manifest.Capabilities),
			ProcessorStage:   s.Manifest.ProcessorStage,
			TransportKind:    s.Manifest.TransportKind,
			ExternalChannels: s.Manifest.ExternalChannels,
			Management:       s.Manifest.Management,
			Configured:       wanted,
			RunningVersion:   running.Manifest.Version,
			LiveStart:        liveStart,
			HasSettings:      s.Schema != nil,
			NeedsSettings:    needsSettings,
			Restart:          restart,
		})
	}
	slices.SortFunc(out, func(a, b api.PluginInfo) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

func (n *Node) PluginMarketplace(ctx context.Context, refresh bool) (api.PluginMarketplace, error) {
	cfg := n.cfg.Current()
	return n.pluginHost().SelectMarketplace(ctx, luascripts.FetchCatalog(ctx, n.luaDir, refresh, cfg.Plugins.MirrorURL, cfg.Desktop.DownloadProxy)), nil
}

func (n *Node) CachedPluginMarketplace(ctx context.Context) (api.PluginMarketplace, error) {
	cat, ok := luascripts.CachedMarketplace(n.luaDir, n.cfg.Current().Plugins.MirrorURL)
	if !ok {
		host := n.pluginHost()
		cat.ServiceVersion, cat.DesktopVersion = host.Service, host.Desktop
		return cat, nil
	}
	return n.pluginHost().SelectMarketplace(ctx, cat), nil
}

func (n *Node) InstallPlugin(ctx context.Context, in api.PluginInstallRequest) (api.PluginInfo, error) {
	if n.luaDir == "" {
		return api.PluginInfo{}, &api.Error{Status: 400, Reason: "unsupported", Message: "plugin installation unavailable"}
	}
	repo := strings.TrimSpace(in.Repository)
	if repo == "" {
		return api.PluginInfo{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "repository URL is required"}
	}
	// Download, verify, and build outside n.pluginMu so listing plugins,
	// reading plugin settings, and refreshing history stay responsive.
	cfg := n.cfg.Current()
	prep, err := luascripts.PrepareInstall(ctx, n.luaDir, luascripts.InstallOptions{
		Host:          n.pluginHost,
		Selection:     in.Selection,
		Repository:    repo,
		Ref:           strings.TrimSpace(in.Ref),
		Path:          strings.TrimSpace(in.Path),
		MirrorURL:     cfg.Plugins.MirrorURL,
		DownloadProxy: cfg.Desktop.DownloadProxy,
		Build:         in.Build,
		Replace:       in.Replace,
	})
	if err != nil {
		return api.PluginInfo{}, installAPIError(ctx, err)
	}
	defer func() { _ = prep.Close() }()
	if ctx.Err() != nil {
		return api.PluginInfo{}, installAPIError(ctx, ctx.Err())
	}

	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	id, err := prep.Commit(ctx, func(candidate luascripts.Script, commit func() error) error {
		id := candidate.Manifest.ID
		if in.Enable && candidate.Schema != nil {
			if _, err := candidate.RuntimeConfig(n.luaDir, nil); err != nil {
				return &api.Error{Status: 400, Reason: "invalid_config", Message: "configure the plugin before enabling it"}
			}
		}
		activate := func(publish func() error) error {
			if running, ok := n.runningPlugins[id]; ok && running.Same(candidate) {
				return publish()
			}
			return n.replaceInstalledPluginLocked(ctx, candidate, publish)
		}
		if !in.Enable {
			return activate(commit)
		}
		return n.withInstallEnablement(id, func(enable func() error) error {
			return activate(func() error {
				if err := commit(); err != nil {
					return err
				}
				return enable()
			})
		})
	})
	if err != nil {
		return api.PluginInfo{}, installAPIError(ctx, err)
	}
	clear(n.pluginIcons)
	n.hub.emit(api.Event{Kind: "config"})
	for _, item := range n.pluginsLocked() {
		if item.ID == id {
			return item, nil
		}
	}
	return api.PluginInfo{ID: id, ImplementationID: id}, nil
}

func installAPIError(ctx context.Context, err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return &api.Error{Status: 499, Reason: "cancelled", Message: "plugin installation cancelled"}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &api.Error{Status: 504, Reason: "timeout", Message: "plugin installation timed out"}
	}
	return &api.Error{Status: 400, Reason: "install_failed", Message: err.Error()}
}

func (n *Node) UninstallPlugin(_ context.Context, id string) error {
	if n.luaDir == "" || !luascripts.ValidID(id) {
		return &api.Error{Status: 400, Reason: "invalid_argument", Message: "invalid plugin id"}
	}
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	err := luascripts.Uninstall(n.luaDir, id, func() error {
		return n.setPluginEnabledLocked(id, false)
	})
	if err != nil {
		return &api.Error{Status: 400, Reason: "invalid_argument", Message: err.Error()}
	}
	clear(n.pluginIcons)
	n.hub.emit(api.Event{Kind: "config"})
	return nil
}

func (n *Node) RollbackPlugin(_ context.Context, id string) (api.PluginInfo, error) {
	if n.luaDir == "" || !luascripts.ValidID(id) {
		return api.PluginInfo{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "invalid plugin id"}
	}
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	if err := luascripts.Rollback(n.luaDir, id, n.pluginHost); err != nil {
		return api.PluginInfo{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: err.Error()}
	}
	n.hub.emit(api.Event{Kind: "config"})
	for _, item := range n.pluginsLocked() {
		if item.ID == id {
			return item, nil
		}
	}
	return api.PluginInfo{ID: id, ImplementationID: id}, nil
}

func (n *Node) setPluginEnabledLocked(id string, on bool) error {
	_, err := n.writePluginEnabled(n.cfg.State(), id, on)
	return err
}

// Backend binding can still fail after the Engine calls publish. Undo only our own write.
func (n *Node) withInstallEnablement(id string, activate func(func() error) error) error {
	var previous []byte
	var written string
	err := activate(func() error {
		st := n.cfg.State()
		if slices.Contains(st.Config.ExternalPlugins(), id) {
			return nil
		}
		raw, err := os.ReadFile(st.Path)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(raw)
		if hex.EncodeToString(digest[:]) != st.Revision {
			return config.ErrConflict
		}
		next, err := n.writePluginEnabled(st, id, true)
		if err == nil {
			previous, written = raw, next.Revision
		}
		return err
	})
	if err != nil && written != "" {
		if _, restoreErr := n.cfg.Replace(written, previous); restoreErr != nil {
			return errors.Join(err, errors.New("could not restore plugin configuration after failed update"))
		}
	}
	return err
}

func (n *Node) writePluginEnabled(st config.State, id string, on bool) (config.State, error) {
	cfg := st.Config
	cfg.Plugins.Lua = slices.DeleteFunc(slices.Clone(cfg.Plugins.Lua), func(x string) bool { return x == id })
	cfg.Plugins.Order = slices.DeleteFunc(slices.Clone(cfg.Plugins.Order), func(x string) bool { return x == id })
	if cfg.Plugins.Instances != nil {
		nextInstances := make(map[string]config.Instance, len(cfg.Plugins.Instances))
		for k, v := range cfg.Plugins.Instances {
			nextInstances[k] = v
		}
		if in, known := nextInstances[id]; known {
			in.Enabled = nil
			if !on {
				disabled := false
				in.Enabled = &disabled
			}
			nextInstances[id] = in
		}
		cfg.Plugins.Instances = nextInstances
	}
	if on {
		cfg.Plugins.Order = append(cfg.Plugins.Order, id)
	}
	var raw bytes.Buffer
	if err := toml.NewEncoder(&raw).Encode(cfg); err != nil {
		return config.State{}, err
	}
	next, err := n.cfg.Replace(st.Revision, raw.Bytes())
	if err != nil {
		if errors.Is(err, config.ErrConflict) {
			return config.State{}, &api.Error{Status: 409, Reason: "conflict", Message: "configuration changed; retry"}
		}
		return config.State{}, err
	}
	return next, nil
}

func (n *Node) PluginSettings(ctx context.Context, id string) (api.PluginSettings, error) {
	return n.pluginSettings(ctx, id, nil)
}

func (n *Node) SavePluginSettings(ctx context.Context, id string, in api.PluginSettingsEdit) (api.PluginSettings, error) {
	return n.pluginSettings(ctx, id, &in)
}

func (n *Node) pluginSettings(ctx context.Context, id string, edit *api.PluginSettingsEdit) (api.PluginSettings, error) {
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	var out api.PluginSettings
	if n.luaDir == "" || !luascripts.ValidID(id) {
		return out, &api.Error{Status: 404, Reason: "not_found", Message: "plugin settings not found"}
	}
	found, _ := luascripts.Scan(n.luaDir)
	s, err := luascripts.ResolveInstance(found, n.cfg.Current().PluginImplementation(id), id)
	if err != nil || s.Schema == nil {
		return out, &api.Error{Status: 404, Reason: "not_found", Message: "plugin settings not found"}
	}
	revision, values, err := s.ReadSettings(n.luaDir)
	if err != nil {
		return out, err
	}
	running, active := n.runningPlugins[id]
	wanted := slices.Contains(n.cfg.Current().ExternalPlugins(), id)
	canStart := !active && wanted && canStartLive(s) && n.pluginHost().Check(s.Manifest.HostRequirements) == nil
	canReload := active && s.Manifest.Kind == "lua" && running.Same(s)
	if edit != nil {
		if edit.Revision != revision {
			return out, &api.Error{Status: 409, Reason: "conflict", Message: "plugin settings changed"}
		}
		values, err = s.EditSettings(values, edit.Values)
		if err != nil {
			return out, &api.Error{Status: 400, Reason: "invalid_config", Message: err.Error()}
		}
		persist := func() error {
			var err error
			revision, err = s.WriteSettings(n.luaDir, values)
			if err != nil {
				return errors.New("could not save plugin settings")
			}
			return nil
		}
		if canReload {
			var cfg plugin.Config
			if err := json.Unmarshal(values, &cfg); err != nil {
				return out, err
			}
			if err := n.e.ConfigureLuaPlugin(ctx, engineapi.PluginID(id), cfg, persist); err != nil {
				return out, err
			}
		} else if canStart {
			var cfg plugin.Config
			if err := json.Unmarshal(values, &cfg); err != nil {
				return out, err
			}
			onError, _ := n.cfg.Current().ProcessorSettings(id)
			if err := s.ActivateWithSettings(n.luaDir, func(commit func() error) error {
				return n.activatePluginLocked(ctx, s, id, onError, cfg, &revision, commit)
			}, &revision, values); err != nil {
				return out, err
			}
		} else if err := persist(); err != nil {
			return out, err
		}
		n.hub.emit(api.Event{Kind: "config"})
	}
	out, err = s.SettingsView(revision, values)
	out.Restart = active && !canReload && (!running.Same(s) || revision != n.pluginRevisions[id])
	if !active && wanted && !canStart {
		_, validationErr := s.Schema.Normalize(values)
		out.Restart = !luascripts.MissingRequiredSettings(validationErr)
	}
	return out, err
}

func (n *Node) CreatePluginInstance(ctx context.Context, in api.PluginInstanceCreate) (configState api.PluginInfo, err error) {
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	found, _ := luascripts.Scan(n.luaDir)
	s, err := luascripts.ResolveInstance(found, in.ImplementationID, in.ID)
	if err != nil {
		return configState, &api.Error{Reason: "invalid_argument", Message: err.Error()}
	}
	cfg, err := n.cfg.Current().AddBackendInstance(in.ImplementationID, in.ID)
	if err != nil {
		return configState, &api.Error{Reason: "invalid_argument", Message: err.Error()}
	}
	var raw bytes.Buffer
	if err = toml.NewEncoder(&raw).Encode(cfg); err != nil {
		return configState, err
	}
	if _, err = n.cfg.Replace(in.Revision, raw.Bytes()); err != nil {
		if errors.Is(err, config.ErrConflict) {
			return configState, &api.Error{Status: 409, Reason: "conflict", Message: "configuration changed; read it again"}
		}
		return configState, err
	}
	n.hub.emit(api.Event{Kind: "config"})
	icon, iconPNG := n.pluginDisplayIcon(s)
	return api.PluginInfo{
		ID: in.ID, ImplementationID: in.ImplementationID, Name: s.Manifest.Name,
		Icon: icon, IconPNG: iconPNG, Summary: s.Manifest.Summary, I18N: pluginTexts(s.Manifest.I18N),
		Kind: s.Manifest.Kind, Version: s.Manifest.Version, Capabilities: s.Manifest.Capabilities,
		TransportKind: s.Manifest.TransportKind, ExternalChannels: s.Manifest.ExternalChannels, HasSettings: s.Schema != nil,
	}, nil
}

func pluginTexts(in map[string]luascripts.Text) map[string]api.PluginText {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]api.PluginText, len(in))
	for tag, text := range in {
		out[tag] = api.PluginText{Name: text.Name, Summary: text.Summary}
	}
	return out
}

func (n *Node) managementAllowed(id string) bool {
	n.pluginMu.Lock()
	defer n.pluginMu.Unlock()
	running, ok := n.runningPlugins[id]
	return ok && len(running.Manifest.Management) > 0 && n.pluginHost().Check(running.Manifest.HostRequirements) == nil && slices.Contains(n.cfg.Current().ExternalPlugins(), id)
}

func (n *Node) ManagePlugin(ctx context.Context, in engineapi.ManagementCommand) (engineapi.ManagementSnapshot, error) {
	denied := &api.Error{Status: 403, Reason: "permission_denied", Message: "management unavailable"}
	if !n.managementAllowed(string(in.Instance)) {
		return engineapi.ManagementSnapshot{}, denied
	}
	out, err := n.e.ManagePlugin(ctx, in)
	if err != nil {
		reason := "unavailable"
		if e, ok := errors.AsType[*engine.Error](err); ok {
			reason = string(e.Code)
		}
		return engineapi.ManagementSnapshot{}, &api.Error{Reason: reason, Message: "management unavailable"}
	}
	if !n.managementAllowed(string(in.Instance)) {
		return engineapi.ManagementSnapshot{}, denied
	}
	return out, nil
}
