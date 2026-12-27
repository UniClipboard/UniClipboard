package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRegistrySchema(t *testing.T) {
	workspace(t)
	for _, bad := range []string{
		"{}", "version: 1\ndomains: {}", "version: 1\ndomains: {bad: {mode: model, risk: F5}}",
		"version: 1\ndomains: {bad: {mode: matrix, risk: F1}}",
		"version: 1\ndomains: {bad: {mode: model, risk: F1, unknown: 1}}",
		"version: 1\ndomains: {bad: {mode: matrix, risk: F3, regression: local, catalog: ../script.py}}",
		"version: 1\ndomains: {bad: {mode: model, risk: F1, risk: F2}}",
	} {
		if decode([]byte(bad), "registry", new(Registry)) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if code, _ := run([]string{"verify", "unknown"}); code != 2 {
		t.Fatal("unregistered domain")
	}
}

func TestDomainSelection(t *testing.T) {
	workspace(t)
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	m, err := r.Domains[domain].matrix(domain)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range m.Rows {
		for _, ref := range append(slices.Clone(row.Implementation), row.Contract) {
			path, _, _ := strings.Cut(ref, "#")
			got, err := r.selectDomains(eventDiff{Paths: []string{path}})
			if err != nil || !slices.ContainsFunc(got, func(x Selection) bool { return x.Domain == domain }) {
				t.Fatal(path, err)
			}
		}
	}
	for path, want := range map[string]string{
		"formal/lan-invite/recovery/Recovery.tla":           "lifecycle,recovery",
		"formal/schema/matrix.schema.json":                  "*",
		"formal/registry.yaml":                              "*",
		"tools/formalcheck/main.go":                         "*",
		".github/workflows/batch-checks.yml":                "*",
		".github/workflows/go-race-audit.yml":               "*",
		"internal/landirect/identity.go":                    "*",
		"internal/localapi/api.go":                          "*",
		"engine/internal/devices/invite_test.go":            "*",
		"e2e/invitations.py":                                "*",
		"e2e/run.py":                                        "*",
		"e2e/runner.py":                                     "*",
		"e2e/scenarios.py":                                  "*",
		"e2e/test_invitations.py":                           "*",
		"e2e/testderp/server.go":                            "*",
		"e2e/cli/lan_direct_cutover_e2e_test.go":            "*",
		"e2e/mobile/device.mjs":                             "*",
		"e2e/mobile-to-desktop/run.py":                      "*",
		"e2e/mobile-to-desktop/desktop_guest.ps1":           "*",
		"e2e/mobile-to-desktop/MacPaste.swift":              "*",
		"e2e/mobile-to-desktop/lan_invite.py":               "*",
		"e2e/mobile-to-desktop/lan_paste.py":                "*",
		"e2e/mobile-to-desktop/invite_driver.py":            "*",
		"e2e/mobile-to-desktop/invite_windows.py":           "*",
		"e2e/mobile-to-desktop/invite_avd.py":               "*",
		"README.md":                                         "",
		"e2e/packaging/README.md":                           "",
		"e2e/packaging/windows-lifecycle.ps1":               "",
		"e2e/packaging/windows-build.py":                    "",
		"e2e/release/prepare_release_test.py":               "",
		"e2e/cli/plugin_install_e2e_test.go":                "",
		"e2e/mobile-to-desktop/flows/windows-to-safari.mjs": "",
	} {
		got, err := r.selectDomains(eventDiff{Paths: []string{path}})
		if err != nil {
			t.Fatal(err)
		}
		var groups string
		for _, x := range got {
			if x.Domain == domain {
				groups = strings.Join(x.Groups, ",")
			}
		}
		if groups != want {
			t.Errorf("%s: %s", path, groups)
		}
	}
	got, err := r.selectDomains(eventDiff{Fallback: "divergent"})
	if err != nil || len(got) != len(r.Domains) {
		t.Fatal(got, err)
	}
}

func TestGateDefersDeclaredPhysicalCases(t *testing.T) {
	row := Assessment{ID: "T01", Physical: []string{"phone"}, Gaps: []string{"devices/phone NOT_RUN"}}
	a := Audit{Config: Domain{Physical: "devices"}, Match: true, Rows: []Assessment{row}}
	if len(blocking(a)) != 0 {
		t.Fatal(blocking(a))
	}
	for _, gap := range []string{"devices/phone FAIL", "devices/other NOT_RUN", "local/case NOT_RUN", "core/safety STALE", "missing Go symbol", "no direct mutant"} {
		a.Rows[0].Gaps = []string{gap}
		if len(blocking(a)) == 0 {
			t.Error(gap)
		}
	}
	a.Rows[0] = row
	a.Match = false
	if len(blocking(a)) == 0 {
		t.Fatal("stale sources")
	}
	a.Match = true
	a.Gaps = []string{"unmapped TLC"}
	if len(blocking(a)) == 0 {
		t.Fatal("unmapped")
	}
}

func TestGateDefersOnlyDeclaredEngineAbsences(t *testing.T) {
	row := Assessment{ID: "T01", Engines: []string{"restore"}}
	a := Audit{Config: Domain{Engines: "engines"}, Match: true, Rows: []Assessment{row}}
	for _, gap := range []string{"engines/restore NOT_RUN", "engines/restore FAIL", "engines/other NOT_RUN", "protocol/restore NOT_RUN", "missing Go symbol"} {
		a.Rows[0].Gaps = []string{gap}
		if (len(blocking(a)) == 0) != (gap == "engines/restore NOT_RUN") {
			t.Error(gap)
		}
	}
}

func TestStandaloneDomain(t *testing.T) {
	workspace(t)
	dir := t.TempDir()
	for _, kind := range []string{"registry", "suite"} {
		path := "formal/schema/" + kind + ".schema.json"
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "formal", "schema"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	if err := os.MkdirAll("formal/tiny", 0o700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		"formal/registry.yaml": "version: 1\ndomains: {tiny: {mode: model, risk: F1, inputs: [queue/]}}",
		"formal/tiny/Tiny.tla": "---- MODULE Tiny ----\nVARIABLE x\nInit == x = FALSE\nNext == x' = TRUE\nOK == x \\in BOOLEAN\n====\n",
		"formal/tiny/suite.yaml": `version: 1
domain: tiny
groups:
  core:
    modules: [Tiny]
    cases:
      - name: safety
        kind: check
        allow_terminal: true
        config: |
          INIT Init
          NEXT Next
          INVARIANT OK
`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.selectDomains(eventDiff{Paths: []string{"queue/send.go"}})
	if err != nil || len(got) != 1 || got[0].Domain != "tiny" {
		t.Fatal(got, err)
	}
	if code, err := run([]string{"list", "tiny"}); code != 0 || err != nil {
		t.Fatal(err)
	}
}
