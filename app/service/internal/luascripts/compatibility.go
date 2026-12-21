package luascripts

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/uniclipboard/unic/plugin"
)

// HostVersions is an observation of the service generation, never the CLI build.
type HostVersions struct{ Service, Desktop string }

func validVersion(v string) bool {
	return len(v) <= 64 && semver.IsValid("v"+v) && semver.Canonical("v"+v)+semver.Build("v"+v) == "v"+v
}

// HostLookup delays socket access until a manifest actually requires a host.
// A download may outlive the service generation that started it.
type HostLookup func() HostVersions

func (lookup HostLookup) Check(r plugin.HostRequirements) error {
	if r == (plugin.HostRequirements{}) {
		return nil
	}
	if lookup == nil {
		return HostVersions{}.Check(r)
	}
	return lookup().Check(r)
}

func checkVersion(role, current, minimum string) error {
	if minimum == "" {
		return nil
	}
	if !validVersion(minimum) {
		return errors.New("invalid minimum plugin host version")
	}
	if !validVersion(current) {
		return fmt.Errorf("requires %s >= %s (current version unknown)", role, minimum)
	}
	if semver.Compare("v"+current, "v"+minimum) < 0 {
		return fmt.Errorf("requires %s >= %s (current %s)", role, minimum, current)
	}
	return nil
}

func (h HostVersions) Check(r plugin.HostRequirements) error {
	return errors.Join(checkVersion("service", h.Service, r.MinServiceVersion), checkVersion("Desktop", h.Desktop, r.MinDesktopVersion))
}

// This published archive predates host requirements. Apply its immutable
// distribution constraint to the catalog, fetched source and offline lock.
func requirements(r plugin.HostRequirements, repository, commit string) plugin.HostRequirements {
	if strings.EqualFold(strings.TrimSuffix(repository, ".git"), "https://github.com/mkdir700/unic-plugin-xiaomi") && commit == "21b291723d3bcaeb2990b6c2ed2655ea950a6221" {
		for _, v := range []*string{&r.MinServiceVersion, &r.MinDesktopVersion} {
			if *v == "" || semver.Compare("v"+*v, "v2.7.0") < 0 {
				*v = "2.7.0"
			}
		}
	}
	return r
}
