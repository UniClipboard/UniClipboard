package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/uniclipboard/unic/internal/climigration"
	"github.com/uniclipboard/unic/internal/historyimport"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

const historyImportUsage = `Import external clipboard history offline.

Usage:
  unic history import --source FILE [flags]

Flags:
  --plugin ID                    Installed importer (default: unic.importer)
  --source FILE                  Source database selected by the user
  --copy-files                   Copy referenced files into UniClipboard history
  --retention preserve|current   Preserve imported history or keep current cleanup (default: preserve)
  --preview                      Show counts without importing records
  --yes                          Confirm the preview without an interactive prompt
  --json                         Print machine-readable preview and report

Stop the background service before importing. Repeating the command resumes
the import without overwriting an imported or deleted target record.
`

func runHistoryImport(ctx context.Context, args []string, in *os.File, out, errOut io.Writer) (exitCode int) {
	jsonErrors := jsonRequested(args)
	fs := flag.NewFlagSet("unic history import", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pluginID := fs.String("plugin", "unic.importer", "installed importer ID")
	source := fs.String("source", "", "source database")
	copyFiles := fs.Bool("copy-files", false, "copy referenced files")
	retention := fs.String("retention", historyimport.PolicyPreserve, "history retention policy")
	previewOnly := fs.Bool("preview", false, "preview only")
	yes := fs.Bool("yes", false, "confirm")
	asJSON := fs.Bool("json", globalJSON, "JSON output")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprint(out, historyImportUsage)
			return 0
		}
		historyImportFailure(jsonErrors, errOut, "invalid_argument", "invalid history import flags; run 'unic history import --help'")
		return 2
	}
	jsonErrors = jsonErrors || *asJSON
	if fs.NArg() != 0 || *source == "" || *pluginID == "" || (*retention != historyimport.PolicyPreserve && *retention != historyimport.PolicyCurrent) {
		historyImportFailure(jsonErrors, errOut, "invalid_argument", "specify --source and a valid --retention choice; run 'unic history import --help'")
		return 2
	}
	dir, err := paths.CanonicalDir()
	if err != nil {
		historyImportFailure(jsonErrors, errOut, "target_unavailable", "cannot locate target profile")
		return 1
	}
	if code := historyImportProfileReady(dir, jsonErrors, errOut); code != 0 {
		return code
	}
	session, err := historyimport.Open(ctx, historyimport.Selection{TargetDir: dir, PluginID: *pluginID, SourcePath: *source})
	if err != nil {
		historyImportFailure(jsonErrors, errOut, "import_unavailable", err.Error())
		return 1
	}
	defer func() {
		if closeErr := session.Close(); closeErr != nil {
			historyImportFailure(jsonErrors, errOut, "cleanup_failed", closeErr.Error())
			exitCode = 1
		}
	}()
	preview, err := session.Preview(ctx, *copyFiles)
	if err != nil {
		historyImportFailure(jsonErrors, errOut, "preview_failed", err.Error())
		return 1
	}
	if *asJSON {
		_ = json.NewEncoder(out).Encode(struct {
			Type string `json:"type"`
			historyimport.Preview
		}{Type: "preview", Preview: preview})
	} else {
		_, _ = fmt.Fprintf(out, "Source records: %d; new: %d; already imported: %d; unsupported: %d; missing: %d; changed: %d; oversized: %d\n",
			preview.Total, preview.Ready, preview.AlreadyImported, preview.Unsupported, preview.Missing, preview.Changed, preview.Oversized)
		_, _ = fmt.Fprintf(out, "Content: %d bytes, %d files; cleanup age risk: %d; count risk: %d; estimated capacity increase: %d bytes\n",
			preview.Bytes, preview.Files, preview.AgeRemoval, preview.CountRemoval, preview.CapacityIncrease)
	}
	if *previewOnly {
		return 0
	}
	if !*yes {
		code, confirmed := confirmHistoryImport(in, errOut, *retention, jsonErrors)
		if !confirmed {
			return code
		}
	}
	report, err := session.Import(ctx, *retention, *copyFiles, func(progress historyimport.Progress) {
		writeHistoryImportProgress(errOut, progress, *asJSON)
	})
	if *asJSON {
		_ = json.NewEncoder(out).Encode(struct {
			Type string `json:"type"`
			historyimport.Report
		}{Type: "report", Report: report})
	} else {
		_, _ = fmt.Fprintf(out, "Import %s: imported %d, already imported %d, verified %d, removed by policy %d, unsupported %d, missing %d, changed %d, oversized %d, failed %d\n",
			report.Status, report.Imported, report.AlreadyImported, report.Verified, report.RemovedByPolicy,
			report.Unsupported, report.Missing, report.Changed, report.Oversized, report.Failed)
	}
	if err != nil {
		historyImportFailure(jsonErrors, errOut, "import_failed", err.Error())
		return 1
	}
	if report.Status == "partial" {
		return 3
	}
	if report.Status != "complete" {
		if report.Status == "cancelled" {
			historyImportFailure(jsonErrors, errOut, "cancelled", "history import cancelled")
		} else {
			historyImportFailure(jsonErrors, errOut, "import_failed", "history import did not complete")
		}
		return 1
	}
	return 0
}

func writeHistoryImportProgress(out io.Writer, progress historyimport.Progress, jsonMode bool) {
	if jsonMode {
		_ = json.NewEncoder(out).Encode(struct {
			Type string `json:"type"`
			historyimport.Progress
		}{Type: "progress", Progress: progress})
	} else if progress.Verifying {
		_, _ = fmt.Fprintln(out, "Verifying imported history...")
	} else {
		_, _ = fmt.Fprintf(out, "Processed %d/%d; imported %d; skipped %d\n",
			progress.Processed, progress.Total, progress.Imported, progress.Skipped)
	}
}

func confirmHistoryImport(in *os.File, errOut io.Writer, retention string, jsonMode bool) (code int, confirmed bool) {
	if in == nil || !term.IsTerminal(int(in.Fd())) {
		historyImportFailure(jsonMode, errOut, "confirmation_required", "confirmation required; rerun with --yes after reviewing the preview")
		return 2, false
	}
	_, _ = fmt.Fprintf(errOut, "Import these records with retention=%s? Type yes: ", retention)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		historyImportFailure(jsonMode, errOut, "confirmation_unavailable", "cannot read confirmation")
		return 1, false
	}
	if strings.TrimSpace(line) != "yes" {
		_, _ = fmt.Fprintln(errOut, "Import cancelled.")
		return 0, false
	}
	return 0, true
}

func historyImportFailure(jsonMode bool, out io.Writer, reason, message string) {
	if jsonMode {
		_ = json.NewEncoder(out).Encode(map[string]string{"error": message, "reason": reason})
		return
	}
	_, _ = fmt.Fprintln(out, errorLine(message))
}

func historyImportProfileReady(dir string, jsonMode bool, out io.Writer) int {
	err := climigration.Required(dir)
	if err == nil {
		return 0
	}
	if required, ok := errors.AsType[*climigration.RequiredError](err); ok {
		if jsonMode {
			_ = json.NewEncoder(out).Encode(map[string]string{
				"error": required.Error(), "reason": "migration_required", "next_command": "unic init",
			})
		} else {
			_, _ = fmt.Fprintln(out, errorLine(required.Error()))
		}
		return exitMigrationRequired
	}
	historyImportFailure(jsonMode, out, "target_unavailable", "cannot inspect target profile")
	return 1
}
