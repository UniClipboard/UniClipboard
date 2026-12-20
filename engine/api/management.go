package api

import "github.com/uniclipboard/unic/plugin"

// ManagementCommand binds a plugin request to the local caller and instance.
// Authorization is a random per-session capability and never crosses plugin RPC.
type ManagementCommand struct {
	Instance      PluginID `json:"instance"`
	Authorization string   `json:"authorization"`
	Subject       string   `json:"subject,omitempty"`
	Profile       string   `json:"profile"`
	plugin.ManagementRequest
}

type ManagementSnapshot struct {
	Run         string                       `json:"run,omitempty"`
	Subject     string                       `json:"subject,omitempty"`
	Revision    uint64                       `json:"revision,omitempty"`
	Expires     int64                        `json:"expires,omitempty"`
	Definitions []plugin.ManagementOperation `json:"definitions,omitempty"`
	plugin.ManagementResult
}
