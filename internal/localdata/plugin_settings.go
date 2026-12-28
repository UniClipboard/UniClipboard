package localdata

import "encoding/json"

type PluginSettings struct {
	Revision string          `json:"revision"`
	Schema   json.RawMessage `json:"schema"`
	Values   json.RawMessage `json:"values"`
	Secrets  map[string]bool `json:"secrets"`
	Restart  bool            `json:"restart_required"`
}
