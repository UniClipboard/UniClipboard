package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/climigration"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/v1migration"
	"github.com/uniclipboard/unic/internal/v1migration/v1fixture"
)

// Failure inventory is specified in docs/exec/0026-first-install-setup.md.
// This scenario uses actual encrypted source data, target storage and service IPC.
func scenarioFirstInstallSetup(t *testing.T) {
	ctx := context.Background()
	base, err := os.MkdirTemp("", "uc-setup-")
	must(t, err)
	defer func() {
		if err := os.RemoveAll(base); err != nil {
			t.Errorf("remove isolated setup profile: %v", err)
		}
	}()
	checks := []string{}
	receipt := map[string]any{"native_visual_tested": false, "system_credentials_tested": false, "fixture": "internal/v1migration/testdata/v3.json"}
	defer func() {
		receipt["checks"], receipt["status"] = checks, "passed"
		if t.Failed() {
			receipt["status"] = "failed"
		}
		raw, err := json.MarshalIndent(receipt, "", "  ")
		must(t, err)
		must(t, os.WriteFile(filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE"), "manifest.json"), raw, 0600))
	}()
	fresh, err := setupflow.Open(filepath.Join(base, "skip"))
	must(t, err)
	cli := filepath.Join(base, "unic")
	if os.PathSeparator == '\\' {
		cli += ".exe"
	}
	goArgs := []string{"build"}
	if runtime.GOOS != "windows" || runtime.GOARCH != "arm64" {
		goArgs = append(goArgs, "-race")
	}
	buildCLI := exec.CommandContext(ctx, "go", append(goArgs, "-o", cli, "./app/service/cmd/unic")...)
	buildCLI.Dir = "../../.."
	if output, err := buildCLI.CombinedOutput(); err != nil {
		t.Fatalf("build fixture CLI: %v: %s", err, output)
	}
	receipt["cli_sha256"] = hash(t, cli)
	discovery := filepath.Join(base, "discovery")
	runCLIWithInput := func(profile, input string, args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.CommandContext(ctx, cli, args...)
		cmd.Env = append(os.Environ(), "UNIC_HOME="+profile, "UNIC_PROFILE=", "UNIC_SOCK="+filepath.Join(profile, "test.sock"),
			"HOME="+discovery, "USERPROFILE="+discovery, "APPDATA="+discovery, "LOCALAPPDATA="+discovery,
			"XDG_DATA_HOME="+discovery, "XDG_CONFIG_HOME="+discovery, "UC_PROFILE=")
		cmd.Stdin = strings.NewReader(input)
		return cmd.CombinedOutput()
	}
	runCLI := func(profile string, args ...string) ([]byte, error) {
		return runCLIWithInput(profile, "", args...)
	}
	if !fresh.Required() {
		t.Fatal("fresh profile bypassed setup")
	}
	found, err := setupflow.Detect(filepath.Join(base, "absent"))
	must(t, err)
	if found {
		t.Fatal("absent source detected")
	}
	must(t, fresh.Complete(ctx, false))
	reopened, err := setupflow.Open(filepath.Join(base, "skip"))
	must(t, err)
	if reopened.Required() {
		t.Fatal("skip did not persist completion")
	}
	if output, err := runCLI(filepath.Join(base, "skip"), "status", "--json"); err != nil {
		t.Fatalf("CLI rejected Desktop initialization: %v: %s", err, output)
	}
	cliFirst := filepath.Join(base, "cli-first")
	unfinished, err := setupflow.Open(cliFirst)
	must(t, err)
	if !unfinished.Required() {
		t.Fatal("new profile did not require setup")
	}
	if output, err := runCLI(cliFirst, "init", "--fresh", "--json"); err != nil {
		t.Fatalf("CLI initialization failed: %v: %s", err, output)
	}
	desktopSecond, err := setupflow.Open(cliFirst)
	must(t, err)
	if desktopSecond.Required() {
		t.Fatal("Desktop rejected CLI initialization")
	}
	must(t, setupflow.CheckAdmission(cliFirst))
	legacy := filepath.Join(base, "legacy")
	must(t, os.Mkdir(legacy, 0700))
	must(t, os.WriteFile(filepath.Join(legacy, "desktop-setup.json"), []byte("{\"complete\":true}\n"), 0600))
	pending := filepath.Join(legacy, climigration.Filename)
	originalPending := []byte("{\"status\":\"pending\",\"source_id\":\"fixture\"}\n")
	must(t, os.WriteFile(pending, originalPending, 0600))
	if output, err := runCLI(legacy, "status", "--json"); err != nil {
		t.Fatalf("CLI rejected previously initialized Desktop profile: %v: %s", err, output)
	}
	if output, err := runCLI(legacy, "init", "--json"); err != nil || !bytes.Contains(output, []byte("\"already_initialized\":true")) {
		t.Fatalf("CLI repeated Desktop initialization: %v: %s", err, output)
	}
	must(t, setupflow.CheckAdmission(legacy))
	retained, err := os.ReadFile(pending)
	must(t, err)
	if !bytes.Equal(originalPending, retained) {
		t.Fatal("admission or ordinary initialization modified pending migration")
	}
	checks = append(checks, "Desktop and CLI accept each other's initialization; legacy pending migration remains intact")
	old := filepath.Join(base, "existing")
	e, err := engine.New(ctx, engine.Options{DataDir: old, MigrationMode: true})
	must(t, err)
	must(t, e.Close(ctx))
	established, err := setupflow.Open(old)
	must(t, err)
	if established.Required() {
		t.Fatal("established empty profile entered setup")
	}
	checks = append(checks, "fresh, absent source, skip persistence and established empty v2 profile")
	source, dbpath, fixture, err := v1fixture.Build(filepath.Join(base, "v1"))
	must(t, err)
	found, err = setupflow.Detect(source)
	must(t, err)
	if !found {
		t.Fatal("fixture not discovered")
	}
	layoutPath := filepath.Join(source, "history-tags", "layout.v1.json")
	must(t, os.MkdirAll(filepath.Dir(layoutPath), 0700))
	must(t, os.WriteFile(layoutPath, []byte(`{"version":1,"sidebar":["link"],"colors":{"tag-one":"#23AB45","link":"orange"}}`), 0600))
	settingsPath := filepath.Join(source, "settings.json")
	must(t, os.WriteFile(settingsPath, []byte(`{"general":{"device_name":"Desktop Fixture","theme":"light","usage_analytics_enabled":false}}`), 0600))
	initialSettingsHash := hash(t, settingsPath)
	initialLayoutHash := hash(t, layoutPath)
	shortcutPath := filepath.Join(source, "desktop-settings.json")
	legacySettings := []byte(`{"version":1,"keyboardShortcuts":{"nav.settings":"mod+1","clipboard.favorite":["f","alt+f"],"clipboard.search":"","global.toggleQuickPanel":"ctrl+alt+j ctrl+alt+k"},"quickPanel":{"doubleTapModifier":"alt"}}`)
	must(t, os.WriteFile(shortcutPath, legacySettings, 0600))
	initialShortcutHash := hash(t, shortcutPath)
	receipt["source_shortcuts_sha256"] = initialShortcutHash
	colorKey := func(id string) string { sum := sha256.Sum256([]byte(id)); return hex.EncodeToString(sum[:]) }
	target := filepath.Join(base, "target")
	flow, err := setupflow.Open(target)
	must(t, err)
	must(t, flow.SelectSource(source))
	initialSourceHash := hash(t, dbpath)
	// Seed an untouched record as produced by the old importer, with no tags or
	// color configuration. The ordinary desktop flow must repair it itself.
	func() {
		src, err := v1migration.Open(ctx, source, "fixture", []byte(fixture.Passphrase), nil)
		must(t, err)
		defer func() { must(t, src.Close()) }()
		e, err := engine.New(ctx, engine.Options{DataDir: target, MigrationMode: true})
		must(t, err)
		defer func() { must(t, e.Close(ctx)) }()
		must(t, src.Walk(ctx, func(r *v1migration.Record, sourceErr error) error {
			if r.ID != "entry-text" {
				return nil
			}
			if sourceErr != nil {
				return sourceErr
			}
			req := engineapi.HistoryImportRequest{Source: src.ID(), RecordID: r.ID, CreatedAtMs: r.CreatedAtMs, UpdatedAtMs: r.UpdatedAtMs}
			for _, part := range r.Parts {
				reader, err := part.Open()
				if err != nil {
					return err
				}
				defer func() { must(t, reader.Close()) }()
				req.Content.Representations = append(req.Content.Representations, engineapi.RepresentationInput{MIME: part.MIME, Size: part.Size, Reader: reader})
			}
			_, err := e.ImportHistory(ctx, req)
			return err
		}))
	}()

	secretCalls := 0
	denied := func(string, string) ([]byte, error) { secretCalls++; return nil, v1migration.ErrUnlock }
	if _, err = flow.Run(ctx, nil, denied, nil); !errors.Is(err, v1migration.ErrUnlock) {
		t.Fatalf("credential fallback: %v", err)
	}
	if secretCalls == 0 {
		t.Fatal("credential path not exercised")
	}
	if _, err = flow.Run(ctx, []byte("wrong-passphrase"), denied, nil); !errors.Is(err, v1migration.ErrUnlock) {
		t.Fatalf("wrong password: %v", err)
	}
	interrupted, err := setupflow.Open(target)
	must(t, err)
	if !interrupted.Required() || interrupted.State().Source != source {
		t.Fatal("database creation lost unfinished setup")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	report, err := flow.Run(cancelCtx, []byte(fixture.Passphrase), denied, func(p v1migration.Progress) {
		if p.Stage == "import" && p.Processed == 3 {
			cancel()
		}
	})
	cancel()
	if !errors.Is(err, context.Canceled) || report.Status != "cancelled" || report.Imported == 0 || report.TagsRepaired != 1 {
		t.Fatalf("cancel did not retain commits: %+v %v", report, err)
	}
	checks = append(checks, "credential denial, wrong password, pending state after database creation and safe cancellation")
	report, err = flow.Run(ctx, []byte(fixture.Passphrase), denied, nil)
	must(t, err)
	if report.Status != "partial" || report.Skipped == 0 || report.Failed != 1 || report.Verified != 4 {
		t.Fatalf("partial/resume: %+v", report)
	}
	if hash(t, dbpath) != initialSourceHash {
		t.Fatal("source database changed during import")
	}
	if report.ColorsImported != 5 || report.ColorsVerified != 5 || report.ColorFailures != 0 {
		t.Fatalf("desktop default colors: %+v", report)
	}
	if hash(t, layoutPath) != initialLayoutHash {
		t.Fatal("source color layout changed")
	}
	receipt["source_layout_sha256"] = initialLayoutHash
	checks = append(checks, "ordinary desktop migration automatically repairs an untouched old tag assignment and imports original colors without flags")
	gate, gateErr := climigration.Read(target)
	must(t, gateErr)
	if gate.Status != "pending" {
		t.Fatal("Desktop partial import did not block CLI no-source initialization")
	}
	checks = append(checks, "Desktop partial import persists the shared CLI pending gate")
	if report.ShortcutsImported != 4 || report.ShortcutsSkipped != 0 || hash(t, shortcutPath) != initialShortcutHash {
		t.Fatalf("shortcut import or read-only source check failed: %+v", report)
	}
	receipt["partial_report"] = report
	cliTarget := filepath.Join(base, "cli-import")
	output, err := runCLIWithInput(cliTarget, fixture.Passphrase+"\n", "migrate", "--source", source, "--passphrase-stdin", "--json")
	var partial *exec.ExitError
	if !errors.As(err, &partial) || partial.ExitCode() != 3 {
		t.Fatalf("CLI first import did not leave a partial result: %v: %s", err, output)
	}
	resumeDesktop, err := setupflow.Open(cliTarget)
	must(t, err)
	if !resumeDesktop.Required() || resumeDesktop.State().Source != source {
		t.Fatal("Desktop did not reopen the pending CLI import with its source")
	}
	if err := resumeDesktop.Complete(ctx, false); !errors.Is(err, setupflow.ErrMigrationPending) {
		t.Fatalf("Desktop start without a skip decision accepted a pending CLI migration: %v", err)
	}
	db, err := sql.Open("sqlite", dbpath)
	must(t, err)
	_, err = db.Exec("INSERT INTO clipboard_snapshot_representation VALUES('rep-bad','event-bad','text/plain','text/plain',?,NULL,9)", []byte(fixture.Repaired))
	must(t, err)
	must(t, db.Close())
	output, err = runCLIWithInput(target, fixture.Passphrase+"\n", "migrate", "--passphrase-stdin", "--json")
	if err != nil {
		t.Fatalf("CLI could not resume Desktop migration without source selection: %v: %s", err, output)
	}
	lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
	must(t, json.Unmarshal(lines[len(lines)-1], &report))
	if report.Status != "complete" || report.Imported != 1 || report.Skipped != 4 || report.Verified != 5 {
		t.Fatalf("repair retry: %+v", report)
	}
	reopened, err = setupflow.Open(target)
	must(t, err)
	if reopened.Required() {
		t.Fatal("CLI completion did not release Desktop setup")
	}
	report, err = resumeDesktop.Run(ctx, []byte(fixture.Passphrase), denied, nil)
	must(t, err)
	if report.Status != "complete" || report.Imported != 1 || report.Skipped != 4 || report.Verified != 5 {
		t.Fatalf("Desktop could not finish pending CLI migration: %+v", report)
	}
	if output, err = runCLI(cliTarget, "status", "--json"); err != nil {
		t.Fatalf("Desktop migration completion did not release CLI: %v: %s", err, output)
	}
	checks = append(checks, "both entries resume and complete the other entry's partial import without selecting the source again")
	report, err = flow.Run(ctx, []byte(fixture.Passphrase), denied, nil)
	must(t, err)
	if report.Imported != 0 || report.Skipped != 5 {
		t.Fatalf("duplicate import: %+v", report)
	}
	gate, gateErr = climigration.Read(target)
	must(t, gateErr)
	if gate.Status != "complete" || gate.Outcome != "imported" {
		t.Fatal("verified Desktop import did not complete the shared CLI gate")
	}
	receipt["retry_report"] = report
	checks = append(checks, "source database preserved, partial report, repair, resume and zero-new-record retry")
	must(t, flow.Complete(ctx, false))
	reopened, err = setupflow.Open(target)
	must(t, err)
	if reopened.Required() {
		t.Fatal("completed migration reopened setup")
	}
	// Starting the actual service proves imported records survive release of offline ownership.
	manager, err := config.Open(filepath.Join(target, "config.toml"), nil)
	must(t, err)
	cfg := manager.Current()
	cfg.Telemetry.Enabled = false
	cfg.Sync.Enabled = false
	cfg.History.AutoCleanup = false
	var settings bytes.Buffer
	must(t, toml.NewEncoder(&settings).Encode(cfg))
	_, err = manager.Replace(manager.State().Revision, settings.Bytes())
	must(t, err)
	executable := filepath.Join(base, "unicd")
	root, err := filepath.Abs("../../..")
	must(t, err)
	cmd := exec.Command("go", "build", "-race", "-o", executable, "./app/service/cmd/unicd")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build service: %v\n%s", err, out)
	}
	socket := filepath.Join(target, "unic.sock")
	service, err := lifecycle.Start(ctx, target, socket, executable, true)
	if err != nil {
		raw, _ := os.ReadFile(filepath.Join(target, "desktop-daemon.log"))
		t.Fatalf("service readiness: %v\n%s", err, raw)
	}
	defer func() {
		if err := service.Stop(); err != nil {
			t.Errorf("stop isolated setup service: %v", err)
		}
	}()
	client := api.NewClient(socket)
	deadline, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	page, err := client.QueryHistory(deadline, api.HistoryQuery{Limit: 50})
	must(t, err)
	if len(page.Items) != 5 {
		t.Fatalf("service history count: %d", len(page.Items))
	}
	state, err := client.Config(deadline)
	must(t, err)
	if state.Config.Desktop.TagColors[colorKey("标签")] != "#23ab45" || state.Config.Desktop.TagColors[colorKey("builtin:link")] != "orange" {
		t.Fatal("desktop migrated colors unavailable through service")
	}
	bindings := state.Config.Desktop.Shortcuts
	disabledSearch, searchPresent := bindings[desktopkeys.Search]
	disabledNewDefault, defaultPresent := bindings[desktopkeys.All]
	if !slices.Equal(bindings[desktopkeys.Settings], []string{"mod+1"}) ||
		!slices.Equal(bindings[desktopkeys.Favorite], []string{"f", "alt+f"}) ||
		!slices.Equal(bindings[desktopkeys.TogglePanel], []string{"ctrl+alt+j ctrl+alt+k"}) ||
		!searchPresent || len(disabledSearch) != 0 ||
		!defaultPresent || len(disabledNewDefault) != 0 ||
		state.Config.Desktop.QuickPanelDoubleTap != "alt" {
		t.Fatalf("service did not expose imported shortcuts or preserved default priority: %v", bindings)
	}
	checks = append(checks, "v1 shortcut alternatives, two-step chords, disabled actions and modifier taps persist; old bindings take priority over new defaults")
	tagged, err := client.QueryHistory(deadline, api.HistoryQuery{Tags: []string{"标签"}})
	must(t, err)
	if len(tagged.Items) != 1 {
		t.Fatal("desktop did not repair legacy assignment")
	}
	checks = append(checks, "production service exposes original colors and repaired tag filters after desktop migration")
	instance, err := client.Service(deadline)
	must(t, err)
	secretCalls = 0
	_, err = flow.Run(ctx, nil, denied, nil)
	if !errors.Is(err, setupflow.ErrTargetBusy) || secretCalls != 0 {
		t.Fatalf("target conflict before credentials: %v calls=%d", err, secretCalls)
	}
	after, err := client.Service(deadline)
	must(t, err)
	if instance.ID != after.ID {
		t.Fatal("migration changed service ownership")
	}
	checks = append(checks, "real service exposes five records; concurrent import rejects before credential access and preserves owner")
	must(t, service.Stop())
	restarted, err := lifecycle.Start(ctx, target, socket, executable, true)
	must(t, err)
	defer func() {
		if err := restarted.Stop(); err != nil {
			t.Error(err)
		}
	}()
	restartedClient := api.NewClient(socket)
	state, err = restartedClient.Config(ctx)
	must(t, err)
	if state.Config.Desktop.TagColors[colorKey("标签")] != "#23ab45" || state.Config.Desktop.TagColors[colorKey("builtin:link")] != "orange" {
		t.Fatal("desktop migrated colors lost after service restart")
	}
	visible := state.Config.Desktop.TagSidebar
	if state.Config.DeviceName != "Desktop Fixture" || state.Config.Desktop.ColorMode != "light" ||
		state.Config.Telemetry.Analytics.Enabled || !visible[colorKey("builtin:link")] {
		t.Fatal("desktop migrated preferences lost after service restart")
	}
	if value, exists := visible[colorKey("builtin:image")]; !exists || value {
		t.Fatal("desktop lost hidden tag preference")
	}
	if hash(t, settingsPath) != initialSettingsHash {
		t.Fatal("migration changed the source settings")
	}
	must(t, restarted.Stop())
	checks = append(checks, "desktop migrated colors and preferences survive service restart without changing the source settings")
	// Settings has stopped its owned service before entering a later migration.
	// Its explicit pending transition must survive cancellation and app restart.
	must(t, flow.BeginMigration(ctx))
	later, err := setupflow.Open(target)
	must(t, err)
	if !later.Required() || later.State().Source != source {
		t.Fatal("later migration did not persist pending source before restart")
	}
	stopCtx, stop := context.WithCancel(ctx)
	stop()
	_, err = later.Run(stopCtx, []byte(fixture.Passphrase), denied, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("later migration cancel: %v", err)
	}
	later, err = setupflow.Open(target)
	must(t, err)
	if !later.Required() {
		t.Fatal("cancelled later migration marked setup complete")
	}
	report, err = later.Run(ctx, []byte(fixture.Passphrase), denied, nil)
	must(t, err)
	if report.Status != "complete" || report.Imported != 0 || report.Skipped != 5 || report.Verified != 5 {
		t.Fatalf("later migration resume: %+v", report)
	}
	if !later.Required() {
		t.Fatal("import alone completed setup before explicit entry")
	}
	finalService, err := lifecycle.Start(ctx, target, socket, executable, true)
	must(t, err)
	defer func() { must(t, finalService.Stop()) }()
	must(t, later.Complete(ctx, false))
	finalState, err := setupflow.Open(target)
	must(t, err)
	if finalState.Required() {
		t.Fatal("later migration entry did not survive restart")
	}
	finalClient := api.NewClient(socket)
	finalPage, err := finalClient.QueryHistory(ctx, api.HistoryQuery{Limit: 50})
	must(t, err)
	if len(finalPage.Items) != 5 {
		t.Fatalf("later migration lost or duplicated history: %d", len(finalPage.Items))
	}
	for i := range page.Items {
		if page.Items[i].ID != finalPage.Items[i].ID {
			t.Fatal("later migration changed persisted history identity/order")
		}
	}
	checks = append(checks, "later migration persists pending state; cancellation and reopen retain source; resume verifies five existing records without duplicates; explicit entry persists and restarted service retains history identities")
	// The cleanup above is idempotent and also runs if a preceding assertion fails.
}
