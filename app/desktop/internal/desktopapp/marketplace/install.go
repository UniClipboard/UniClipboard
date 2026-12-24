package marketplace

import (
	"context"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (s *Session) Task(id string) *port.Task {
	for _, t := range s.Tasks {
		if t.TrackID == id {
			return t
		}
	}
	return nil
}

func (s *Session) Cancel(id string) bool {
	t := s.Task(id)
	if t == nil || t.Cancelling {
		return false
	}
	t.Cancelling = true
	s.installs[id]()
	return true
}

func (s *Session) Find(id string) (api.PluginInfo, bool) {
	for _, item := range s.Installed {
		if item.ID == id {
			return item, true
		}
	}
	return api.PluginInfo{}, false
}

func (s *Session) CanUpdate(installed api.PluginInfo, entry api.MarketplaceEntry) bool {
	if entry.Incompatible != "" || entry.ID == "" || entry.Version == "" {
		return false
	}
	if installed.ID != entry.ID {
		if implementation, ok := s.Find(entry.ID); ok {
			installed = implementation
		}
	}
	return installed.Version != "" && semver.IsValid("v"+installed.Version) &&
		semver.Compare("v"+entry.Version, "v"+installed.Version) > 0 && installed.Source != "local"
}

// Each instance shares the underlying implementation's release and task.
func (s *Session) Updates(visit func(api.MarketplaceEntry, api.PluginInfo)) int {
	count := 0
	for _, entry := range s.Catalog.Plugins {
		if inst, ok := s.Find(entry.ID); ok && s.CanUpdate(inst, entry) {
			count++
			if visit != nil {
				visit(entry, inst)
			}
		}
	}
	return count
}

func (s *Session) Install(choice port.Install, label, instance string, done func(port.Outcome)) bool {
	if s.client == nil || s.ctx.Err() != nil {
		return false
	}
	req := api.PluginInstallRequest{Repository: choice.Repository, Ref: choice.Ref, Path: choice.Path, Build: choice.Build, Enable: choice.Enable, Replace: choice.Replace}
	if entry := choice.Selection; entry != nil {
		req.Selection = &api.MarketplaceSelection{ID: entry.ID, Version: entry.Version, HostRequirements: entry.HostRequirements}
	}
	id := req.Repository
	if req.Selection != nil {
		id = req.Selection.ID
	} else if !port.CanInstallRepository(req.Repository) {
		return false
	}
	if id == "" || s.Task(id) != nil {
		return false
	}
	if label == "" {
		label = repositoryLabel(req.Repository, id)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Minute)
	task := &port.Task{TrackID: id, Label: label, Replace: req.Replace}
	if s.installs == nil {
		s.installs = make(map[string]context.CancelFunc)
	}
	s.installs[id] = cancel
	s.Tasks = append(s.Tasks, task)
	saved := s.config.Read()
	go func() {
		defer cancel()
		info, err := s.client.InstallPlugin(ctx, req)
		var list []api.PluginInfo
		if err == nil {
			refresh, stop := context.WithTimeout(s.ctx, 5*time.Second)
			list, _ = s.client.Plugins(refresh)
			if req.Enable {
				saved.Load(refresh, s.client)
			}
			stop()
		}
		s.post(func() {
			delete(s.installs, id)
			s.Tasks = slices.DeleteFunc(s.Tasks, func(t *port.Task) bool { return task == t })
			if s.ctx.Err() != nil {
				return
			}
			result := port.Outcome{Task: task, Info: info, Err: err}
			if err != nil {
				done(result)
				return
			}
			s.applyInstall(info, list)
			result.ConfigChanged = s.config.Accept(saved)
			if info.ID != "" && port.Configurable(info) {
				result.SettingsID = info.ID
				if selected, ok := s.Find(instance); ok && port.Implementation(selected) == port.Implementation(info) {
					result.SettingsID = selected.ID
				}
			}
			done(result)
		})
	}()
	return true
}

// A parallel install may finish after this worker reads the list. Only
// replace rows owned by the completed implementation.
func (s *Session) applyInstall(info api.PluginInfo, list []api.PluginInfo) {
	if info.ID == "" {
		return
	}
	rows := slices.Clone(s.Installed)
	if list == nil {
		if i := slices.IndexFunc(rows, func(item api.PluginInfo) bool { return item.ID == info.ID }); i >= 0 {
			rows[i] = info
		} else {
			rows = append(rows, info)
		}
	} else {
		id := port.Implementation(info)
		rows = slices.DeleteFunc(rows, func(item api.PluginInfo) bool { return port.Implementation(item) == id })
		for _, item := range list {
			if port.Implementation(item) == id {
				rows = append(rows, item)
			}
		}
		slices.SortFunc(rows, func(a, b api.PluginInfo) int { return strings.Compare(a.ID, b.ID) })
	}
	s.Installed = rows
}

// Uninstall and rollback share the window's serialized mutation queue.
func (s *Session) Uninstall(id string, done func(error, bool)) func(context.Context) func() {
	saved := s.config.Read()
	return func(ctx context.Context) func() {
		err := s.client.UninstallPlugin(ctx, id)
		var installed []api.PluginInfo
		if err == nil {
			installed, _ = s.client.Plugins(ctx)
			saved.Load(ctx, s.client)
		}
		return func() {
			if s.ctx.Err() != nil {
				return
			}
			if installed != nil {
				s.Installed = installed
			}
			done(err, s.config.Accept(saved))
		}
	}
}

func (s *Session) Rollback(id string, done func(error)) func(context.Context) func() {
	return func(ctx context.Context) func() {
		_, err := s.client.RollbackPlugin(ctx, id)
		var installed []api.PluginInfo
		if err == nil {
			installed, _ = s.client.Plugins(ctx)
		}
		return func() {
			if s.ctx.Err() != nil {
				return
			}
			if installed != nil {
				s.Installed = installed
			}
			done(err)
		}
	}
}

func repositoryLabel(repository, id string) string {
	path := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(repository), "/"), ".git")
	if name := path[strings.LastIndexByte(path, '/')+1:]; name != "" {
		return name
	}
	return id
}
