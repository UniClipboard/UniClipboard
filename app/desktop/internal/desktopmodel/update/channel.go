package update

import (
	"strings"
)

type CheckResult uint8

const (
	NoNotice CheckResult = iota
	Manual
	Unsupported
	Failed
)

func ConfiguredChannel(channel string) string {
	if channel == "alpha" {
		return channel
	}
	return "stable"
}

func ReleaseChannel(version, configured string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "-alpha"):
		return "alpha"
	case strings.Contains(lower, "-beta"):
		return "beta"
	case strings.Contains(lower, "-rc"):
		return "rc"
	case lower == "dev":
		if configured == "alpha" {
			return "alpha"
		}
		return "dev"
	case configured == "alpha":
		return "alpha"
	default:
		return "stable"
	}
}

const PortableOwner = "portable archive"
