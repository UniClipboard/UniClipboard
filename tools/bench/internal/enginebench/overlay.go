package enginebench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The snapshot includes the same benchmark fixtures for both revisions.
func (r run) fixture(name string) string {
	return filepath.Join(r.root, "tools", "bench", "engine", "testdata", name)
}

func (r run) copyFixture(name string) (string, error) {
	data, err := os.ReadFile(r.fixture(name))
	if err != nil {
		return "", err
	}
	path := filepath.Join(r.out, name)
	return path, os.WriteFile(path, data, 0o600)
}

func (r run) overlay(id string) (string, string, error) {
	pkg := "./engine"
	template := "workload_test.go"
	marker := "engine/internal/delivery/send_set.go"
	replace := map[string]string{}
	if id == "engine.retention" {
		pkg = "./engine/internal/history"
		template = "retention_test.go"
		marker = "engine/internal/history/retention.go"
		if err := r.instrument(replace); err != nil {
			return "", "", err
		}
	}
	data, err := os.ReadFile(r.fixture(template + ".tmpl"))
	if err != nil {
		return "", "", err
	}
	api, err := os.ReadFile(filepath.Join(r.root, marker))
	if err != nil {
		return "", "", err
	}
	// Adapt only the probe when comparing historical source revisions.
	probe := string(data)
	if id == "engine.retention" {
		if strings.Contains(string(api), "func (r Retention) CommitLocked(") {
			// Older writers took the history and shared shortfalls directly.
			probe = strings.ReplaceAll(probe, "r.commitLocked(context.Background(), &next, nil, &content.Object{})",
				"r.CommitLocked(context.Background(), &next, nil, 0, 1)")
		}
		if strings.Contains(string(api), "plan(incoming *store.HistoryItem,") {
			probe = strings.NewReplacer(
				`Prepared{Item: store.HistoryItem{ID: "next", CreatedMs: 123}, Stored: 1}`, `store.HistoryItem{ID: "next", CreatedMs: 123}`,
				"Background(), &next,", "Background(), next,").Replace(probe)
		}
	} else if !strings.Contains(string(api), "func ContentParts(") {
		probe = strings.NewReplacer("delivery.ContentParts(c).Select(policy, true)", "delivery.BuildBackendSendSet(c, policy, true)",
			"FilterBinding(binding)", "FilterBinding(api.BackendTailcat, binding, false)").Replace(probe)
	}
	path := filepath.Join(r.out, template)
	if err := os.WriteFile(path, []byte(probe), 0o600); err != nil {
		return "", "", err
	}
	replace[filepath.Join(r.root, pkg, "probe_test.go")] = path
	spec, err := json.Marshal(map[string]map[string]string{"Replace": replace})
	if err != nil {
		return "", "", err
	}
	file := filepath.Join(r.out, "overlay.json")
	return pkg, file, os.WriteFile(file, spec, 0o600)
}

func (r run) instrument(replace map[string]string) error {
	store := filepath.Join(r.root, "internal", "store", "history.go")
	data, err := os.ReadFile(store)
	if err != nil {
		return err
	}
	queries := regexp.MustCompile(`\bs\.db\.(Query(?:Row)?)\(`)
	if !queries.Match(data) {
		return errors.New("history query sites missing")
	}
	path := filepath.Join(r.out, "history.go")
	if err := os.WriteFile(path, queries.ReplaceAll(data, []byte("s.countedDB().$1(")), 0o600); err != nil {
		return err
	}
	replace[store] = path
	src, err := r.copyFixture("store.go.tmpl")
	if err != nil {
		return err
	}
	replace[filepath.Join(r.root, "internal", "store", "probe.go")] = src
	return nil
}
