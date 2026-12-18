package headless

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/e2e/testderp"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Check the packaged process path for version-only comparison, stale offline
// observations, approval-preserving restart, and reminders that clear on update.
func TestProductionSyncCompatibility(t *testing.T) {
	if os.Getenv("UNIC_HEADLESS_E2E") == "" {
		t.Skip("set UNIC_HEADLESS_E2E=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	fixture, identities, root, source := newExternalFixture(ctx, t)
	var checks []string
	builds := map[string]json.RawMessage{}
	t.Cleanup(func() {
		current, err := sourceHashes(root)
		if err != nil || !reflect.DeepEqual(source, current) {
			t.Error("source changed during sync compatibility acceptance")
		}
		data, err := json.MarshalIndent(map[string]any{
			"builds": builds,
			"rerun":  "UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS=/private/tmp/unic-0061 go test -race ./e2e/headless -run '^TestProductionSyncCompatibility$' -count=1 -v",
		}, "", "  ")
		need(t, err)
		identities["builds.json"] = fmt.Sprintf("%x", sha256.Sum256(data))
		dir := writeHeadlessEvidence(t, "peer-sync-compatibility", identities, checks)
		need(t, os.WriteFile(filepath.Join(dir, "builds.json"), data, 0o600))
	})

	currentVersion := engineapi.SyncCompatibilityVersion
	nextVersion := currentVersion + 1
	defaultDaemon := filepath.Join(fixture.bin, "unicd")
	buildSyncDaemon(ctx, t, root, fixture.bin, defaultDaemon, "", "0.0.100", 1, currentVersion, builds, identities)
	same := filepath.Join(fixture.bin, "same-compat-unicd")
	buildSyncDaemon(ctx, t, root, fixture.bin, same, "", "0.0.101", 2, currentVersion, builds, identities)

	// Compile a second compatibility version without changing production source or adding a runtime override.
	overlay := writeSyncCompatibilityVersionOverlay(t, root, fixture.bin, currentVersion, nextVersion)
	newer := filepath.Join(fixture.bin, "newer-compat-unicd")
	buildSyncDaemon(ctx, t, root, fixture.bin, newer, overlay, "0.0.102", 3, nextVersion, builds, identities)

	relay, err := testderp.Start()
	need(t, err)
	t.Cleanup(relay.Close)
	fixture.derpMapURL = relay.URL()
	a, b := fixture.node(t), fixture.node(t)
	a.start(t)
	b.startBinary(t, same)
	for _, node := range []*externalNode{a, b} {
		node.config(t, "sync.relay.enabled", "false")
	}
	pairExternalNodes(t, a, b)
	assertSyncCompatibility(t, a, engineapi.SyncCompatibilityMatch, currentVersion, currentVersion, false)
	assertSyncCompatibility(t, b, engineapi.SyncCompatibilityMatch, currentVersion, currentVersion, false)
	checks = append(checks, "different product versions matched on both devices at the same sync version")

	stopCatchupDaemon(t, b)
	stopCatchupDaemon(t, a)
	a.startBinary(t, newer)
	assertSyncCompatibility(t, a, engineapi.SyncCompatibilityUpdatePeer, nextVersion, currentVersion, true)
	output, err := a.command(t, "status")
	need(t, err)
	if !bytes.Contains(output, []byte("Check for updates on peer (last confirmed ")) {
		t.Fatal("CLI did not label the offline version observation")
	}
	checks = append(checks, "upgraded process read the last confirmed peer version with the peer offline and displayed the CLI reminder")

	b.startBinary(t, same)
	assertSyncCompatibility(t, a, engineapi.SyncCompatibilityUpdatePeer, nextVersion, currentVersion, false)
	assertSyncCompatibility(t, b, engineapi.SyncCompatibilityUpdateLocal, currentVersion, nextVersion, false)
	checks = append(checks, "the reconnected processes reported both update directions")
	stopCatchupDaemon(t, b)
	waitCatchupOffline(t, a)
	b.startBinary(t, newer)
	assertSyncCompatibility(t, a, engineapi.SyncCompatibilityMatch, nextVersion, nextVersion, false)
	assertSyncCompatibility(t, b, engineapi.SyncCompatibilityMatch, nextVersion, nextVersion, false)
	const text = "sync-compatibility-synthetic-item"
	_, err = a.local.Submit(ctx, api.SubmitInput{RequestID: "sync-compatibility", Snapshot: snapshot(text)})
	need(t, err)
	until(t, "clipboard item synced after both daemons upgraded", func() bool {
		return slices.Contains(catchupHistory(t, b, "remote_device"), text)
	})
	checks = append(checks, "peer upgrade and reconnect cleared both reminders and the clipboard item synced")
}

func assertSyncCompatibility(t *testing.T, node *externalNode, state engineapi.SyncCompatibilityStatus, local, peer uint32, cached bool) {
	t.Helper()
	until(t, fmt.Sprintf("sync compatibility %s (cached %t)", state, cached), func() bool {
		status, err := node.local.Status(node.fixture.ctx)
		if err != nil || len(status.Peers) != 1 {
			return false
		}
		value := status.Peers[0].SyncCompatibility
		return value != nil && value.Status == state && value.LocalVersion == local && value.PeerVersion == peer &&
			value.PeerVersionObservedMS > 0 && value.PeerVersionCached == cached
	})
}

func buildSyncDaemon(ctx context.Context, t *testing.T, root, bin, output, overlay, version string, build int, syncVersion uint32, builds map[string]json.RawMessage, identities map[string]string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = root
	head, err := cmd.Output()
	need(t, err)
	const release = "github.com/uniclipboard/unic/internal/releaseinfo"
	flags := fmt.Sprintf("-X %s.Version=%s -X %s.BuildNumber=%d -X %s.Source=%s", release, version, release, build, release, strings.TrimSpace(string(head)))
	args := []string{"build", "-race", "-ldflags", flags, "-o", output}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	cmd = exec.CommandContext(ctx, "go", append(args, "./app/service/cmd/unicd")...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sync compatibility daemon: %v\n%s", err, out)
	}
	data, err := os.ReadFile(output)
	need(t, err)
	label, err := filepath.Rel(bin, output)
	need(t, err)
	identities[label] = fmt.Sprintf("%x", sha256.Sum256(data))
	data, err = exec.CommandContext(ctx, output, "--version", "--json").Output()
	need(t, err)
	var reported struct {
		Version     string `json:"version"`
		SyncVersion uint32 `json:"sync_compat_version"`
	}
	need(t, json.Unmarshal(data, &reported))
	if reported.Version != version || reported.SyncVersion != syncVersion {
		t.Fatal("compiled daemon did not report the expected product and sync compatibility versions")
	}
	builds[label] = data
}

func writeSyncCompatibilityVersionOverlay(t *testing.T, root, bin string, currentVersion, nextVersion uint32) string {
	t.Helper()
	type match struct {
		path     string
		original []byte
		start    int
		end      int
	}
	var matches []match
	engineRoot := filepath.Join(root, "engine")
	err := filepath.WalkDir(engineRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		tokFile := fset.File(file.Pos())
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if name.Name != "SyncCompatibilityVersion" || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.INT {
						continue
					}
					val, err := strconv.ParseUint(lit.Value, 0, 32)
					if err != nil || val != uint64(currentVersion) {
						continue
					}
					matches = append(matches, match{
						path:     path,
						original: src,
						start:    tokFile.Offset(lit.Pos()),
						end:      tokFile.Offset(lit.End()),
					})
				}
			}
		}
		return nil
	})
	need(t, err)
	if len(matches) != 1 {
		t.Fatalf("located %d SyncCompatibilityVersion integer declarations under engine/, want 1", len(matches))
	}
	m := matches[0]
	updated := make([]byte, 0, len(m.original)+8)
	updated = append(updated, m.original[:m.start]...)
	updated = strconv.AppendUint(updated, uint64(nextVersion), 10)
	updated = append(updated, m.original[m.end:]...)
	variant := filepath.Join(bin, filepath.Base(m.path))
	need(t, os.WriteFile(variant, updated, 0o600))
	overlay := filepath.Join(bin, "overlay.json")
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{m.path: variant}})
	need(t, err)
	need(t, os.WriteFile(overlay, data, 0o600))
	return overlay
}
