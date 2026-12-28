package marketplace

import (
	"slices"
	"strings"

	"github.com/uniclipboard/unic/internal/localdata"
)

type Task struct {
	TrackID, Label      string
	Replace, Cancelling bool
}

func Implementation(item localdata.PluginInfo) string {
	if item.ImplementationID != "" {
		return item.ImplementationID
	}
	return item.ID
}

// Install retains the catalogue entry the user chose. The application
// checks the selection when it builds the request for the service.
type Install struct {
	Selection              *localdata.MarketplaceEntry
	Repository, Ref, Path  string
	Replace, Enable, Build bool
}

func FromCatalog(entry localdata.MarketplaceEntry, replace bool) Install {
	return Install{
		Selection:  &entry,
		Repository: entry.Repository, Ref: entry.Ref, Path: entry.Path, Replace: replace,
	}
}

func CanInstallRepository(repo string) bool {
	return strings.HasPrefix(strings.TrimSpace(repo), "https://github.com/")
}

func Manual(repo, ref, path string, build, enable bool) Install {
	return Install{Repository: strings.TrimSpace(repo), Ref: strings.TrimSpace(ref), Path: strings.TrimSpace(path), Build: build, Enable: enable}
}

func Configurable(info localdata.PluginInfo) bool {
	return info.HasSettings || info.NeedsSettings || slices.Contains(info.Capabilities, "sync_backend")
}

type Outcome struct {
	Task          *Task
	Info          localdata.PluginInfo
	SettingsID    string
	ConfigChanged bool
	Err           error
}
