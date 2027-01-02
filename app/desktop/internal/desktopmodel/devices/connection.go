package devices

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type ConnectionSummary struct {
	Paths, Enabled, Connected int
	Connecting, Unknown       bool
}

func PathEnabled(config *form.Sync, instance string) bool {
	if config == nil {
		return true
	}
	if !config.Enabled {
		return false
	}
	policy := config.TransportPolicy
	if instance == engineapi.LANInstance {
		if policy.Enabled {
			return policy.LanDirect
		}
		return config.LanDirect.Enabled
	}
	return !policy.Enabled || policy.P2P
}

func (summary *ConnectionSummary) Include(enabled bool, connection string) {
	summary.Paths++
	if !enabled {
		return
	}
	summary.Enabled++
	switch connection {
	case "connected":
		summary.Connected++
	case "connecting":
		summary.Connecting = true
	case "disconnected":
	default:
		summary.Unknown = true
	}
}

func (summary ConnectionSummary) Label() string {
	switch {
	case summary.Paths == 0:
		return "无路径"
	case summary.Enabled == 0:
		return "已暂停"
	case summary.Connected > 0:
		return "在线"
	case summary.Connecting:
		return "重连中"
	case summary.Unknown:
		return "状态未知"
	default:
		return "离线"
	}
}

func PeerConnection(peer desktopmodel.Peer, config *form.Sync) ConnectionSummary {
	var summary ConnectionSummary
	for _, binding := range peer.Bindings {
		if binding.State == engineapi.BindingAuthorized {
			summary.Include(binding.SyncEnabled && PathEnabled(config, binding.InstanceID), string(binding.Connection))
		}
	}
	return summary
}
