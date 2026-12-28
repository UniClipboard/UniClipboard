package plugins

import (
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
)

type Availability struct {
	Operations []plugin.ManagementOperation
	Failed     bool
}

func CanManage(item localdata.PluginInfo) bool {
	return len(item.Management) > 0 && item.Configured && item.RunningVersion != "" && !item.Restart
}

type Outcome int

const (
	Failed Outcome = iota
	Unavailable
	Succeeded
)
