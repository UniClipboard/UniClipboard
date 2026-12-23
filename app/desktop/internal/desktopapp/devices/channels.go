package devices

import (
	"context"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// SyncChannels combines running capabilities with inactive configured
// instances. A running backend always takes precedence over its manifest.
func (p *Pairing) SyncChannels(saved *config.State, backends []api.SyncBackendInfo, plugins []api.PluginInfo) ([]desktopmodel.SyncChannel, bool) {
	const builtin = "builtin.tailcat"
	cfg := &saved.Config
	byID := make(map[string]api.PluginInfo, len(plugins))
	for _, pl := range plugins {
		byID[pl.ID] = pl
	}
	seen := map[string]bool{}
	restart := slices.ContainsFunc(saved.RestartRequired, func(k string) bool { return k == "plugins" || strings.HasPrefix(k, "plugins.") })
	channels := make([]desktopmodel.SyncChannel, 0, len(backends)+len(plugins)+1)
	disabled := func(b *bool) bool { return b != nil && !*b }
	add := func(ch desktopmodel.SyncChannel) {
		sc := cfg.Plugins.Instances[ch.ID].Sync
		ch.NoText, ch.NoImages, ch.NoFiles = disabled(sc.Text), disabled(sc.Images), disabled(sc.Files)
		ch.AutoFileMaxBytes = int64(sc.AutoFileMaxBytes)
		seen[ch.ID] = true
		restart = restart || ch.Restart
		channels = append(channels, ch)
	}
	valid := false
	fallback := ""
	for _, b := range backends {
		pl, ok := byID[b.ID]
		add(desktopmodel.SyncChannel{ID: b.ID, ImplementationID: b.ImplementationID, State: b.State,
			Pairing: b.Pairing, ExternalChannels: b.ExternalChannels, Restart: pl.Restart || !ok && b.ID == builtin && !cfg.PluginEnabled(builtin)})
		if b.Pairing && b.State == "running" {
			valid = valid || b.ID == p.Backend
			if fallback != builtin {
				fallback = b.ID
			}
		}
	}
	if !seen[builtin] {
		add(desktopmodel.SyncChannel{ID: builtin, ImplementationID: builtin, State: "disabled", Pairing: true, Restart: cfg.PluginEnabled(builtin)})
	}
	for _, pl := range plugins {
		if seen[pl.ID] || !slices.Contains(pl.Capabilities, "sync_backend") {
			continue
		}
		add(desktopmodel.SyncChannel{ID: pl.ID, ImplementationID: pl.ImplementationID, State: "disabled",
			Pairing: pl.TransportKind == "peer_sessions" && !pl.ExternalChannels, ExternalChannels: pl.ExternalChannels, Restart: pl.Restart || pl.Configured})
	}
	if !valid && p.Backend != fallback {
		p.ResetInvitation()
		p.Backend = fallback
	}
	return channels, restart
}

func (s *Session) PairChannel(client *api.Client, id, code string, resume bool) Write {
	req := api.ChannelPairRequest{BackendID: id, Resume: resume}
	if !resume {
		req.Code = code
	}
	var reply api.PeerStatus
	return Write{work: func(ctx context.Context) error {
		var err error
		reply, err = client.PairChannel(ctx, req)
		return err
	}, resolve: func(err error) {
		if err != nil || reply.ID == "" {
			return
		}
		value := projectChannel(reply)
		if ch := s.channel(reply.ID); ch != nil {
			if ch.Revision <= reply.Revision {
				*ch = value
			}
		} else {
			s.channels = append(s.channels, value)
		}
	}}
}

type Restriction uint8

const (
	Unrestricted Restriction = iota
	SyncDisabled
	FilesDisabled
	ChannelDisabled
)

func BindingRestriction(global, files bool, ch *desktopmodel.SyncChannel, kind string) Restriction {
	switch {
	case !global:
		return SyncDisabled
	case kind == "files" && !files:
		return FilesDisabled
	case ch != nil && (kind == "text" && ch.NoText || kind == "images" && ch.NoImages || kind == "files" && ch.NoFiles):
		return ChannelDisabled
	}
	return Unrestricted
}
