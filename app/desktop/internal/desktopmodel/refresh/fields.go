// Package refresh names the independent changes delivered to a surface.
package refresh

type Set uint32

const (
	History Set = 1 << iota
	Config
	Plugins
	Devices
	Candidates
	Tags
	Operations
	Audit
	Recovery
)
