package e2e

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure inventory: missing handler, unauthorized reveal, crossed instances,
// repeated effects, stale steps, unbounded cleanup and leaked payloads.
func scenarioManagementAdmission(t *testing.T) {
	root, err := filepath.Abs("../../..")
	must(t, err)
	dir := desktopWorkdir(t)
	binary := "unicd"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", fixtureBuildArgs("-tags", "unic_e2e", "-o", filepath.Join(dir, binary), "./app/service/cmd/unicd")...)
	build.Dir = root
	build.Stderr = os.Stderr
	must(t, build.Run())
	t.Setenv("UNIC_DESKTOP_E2E_BIN", dir)
	s := desktopScenario{name: "plugin-management-admission", root: root, private: dir, ctx: t.Context(), externalBackend: true}
	p, _, err := s.spawnPeer()
	if s.policyPeer != nil {
		t.Cleanup(func() {
			if s.policyPeer != nil {
				must(t, s.policyPeer.stop())
			}
		})
	}
	must(t, err)
	cmd := engineapi.ManagementCommand{Instance: "e2e.peer", Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
	check := func(method, reason string) engineapi.ManagementSnapshot {
		t.Helper()
		cmd.Method = method
		out, err := p.client.ManagePlugin(t.Context(), cmd)
		if (err == nil) != (reason == "") || err != nil && api.ReasonOf(err) != reason {
			t.Fatalf("%s expected %q, got %q", method, reason, api.ReasonOf(err))
		}
		if method != "reveal" && (out.Text != "" || out.QR != "") {
			t.Fatal("ordinary snapshot contained display data")
		}
		return out
	}
	cmd.Subject = check("describe", "").Subject
	cmd.Request = rand.Text()
	cmd.Operation = "approve"
	check("start", "unsupported")
	cmd.Operation = "connect"
	first := check("start", "")
	if first.Kind != "display" || first.Run == "" || check("start", "").Run != first.Run {
		t.Fatal("start replay changed run")
	}
	cmd.Operation = "fail"
	check("start", "conflict")
	cmd.Run = first.Run
	cmd.Revision = first.Revision
	cmd.Step = first.Step
	cmd.Instance = "e2e.other"
	other := check("describe", "").Subject
	cmd.Subject = other
	check("reveal", "permission_denied")
	cmd.Instance = "e2e.peer"
	cmd.Subject = first.Subject
	owner := cmd.Authorization
	cmd.Authorization = rand.Text() + rand.Text()
	check("reveal", "permission_denied")
	cmd.Authorization = owner
	display := check("reveal", "")
	if display.QR == "" || display.Text == "" {
		t.Fatal("no reveal")
	}
	check("reveal", "resource_expired")
	cmd.Request = rand.Text()
	cmd.Acknowledge = true
	cmd.Revision++
	check("submit", "conflict")
	cmd.Request = rand.Text()
	if check("cancel", "").Status != "cancelled" {
		t.Fatal("cancellation missing")
	}
	cmd.Operation = "connect"
	cmd.Request = rand.Text()
	cmd.Run = ""
	interrupted := check("start", "")
	stopErr := p.stop()
	s.policyPeer = nil
	must(t, stopErr)
	files, err := filepath.Glob(filepath.Join(dir, "policy-peer", "management-*.json"))
	must(t, err)
	if len(files) == 0 {
		t.Fatal("missing restart receipts")
	}
	for _, path := range append(files, filepath.Join(dir, "policy-peer.log")) {
		data, readErr := os.ReadFile(path)
		must(t, readErr)
		if bytes.Contains(data, []byte(owner)) || bytes.Contains(data, []byte(display.QR)) || bytes.Contains(data, []byte(display.Text)) {
			t.Fatal("sensitive management data persisted")
		}
	}
	p, _, err = s.spawnPeer()
	must(t, err)
	cmd.Run = interrupted.Run
	if check("read", "").Status != "interrupted" {
		t.Fatal("running operation survived restart")
	}
	cmd.Run = first.Run
	if check("read", "").Status != "cancelled" {
		t.Fatal("lost terminal receipt")
	}
	must(t, os.WriteFile(filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE"), "manifest.json"), []byte(`{"instance_isolation":true,"one_use_reveal":true,"cancelled":true,"deduplicated":true}`), 0o600))
}
