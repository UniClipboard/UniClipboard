//go:build !unic_client

package observability

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (g *analyticsGeneration) scanPendingCrashes() {
	dir := g.c.opts.Dir
	if dir == "" {
		return
	}
	logsDir := filepath.Join(dir, "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return
	}
	root, err := os.OpenRoot(logsDir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()

	selfPID := os.Getpid()
	processed := 0
	// os.ReadDir returns entries in filename order.
	for _, entry := range entries {
		name := entry.Name()
		if !isCrashArtifactName(name) {
			continue
		}
		if g.ctx.Err() != nil {
			return
		}
		if strings.HasSuffix(name, ".txt") && crashFilePID(name) == selfPID {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.Size() == 0 || processed >= maxCrashFilesRetained {
			// Discard empty files from clean exits and enforce the retention limit.
			_ = root.Remove(name)
			continue
		}
		f, err := root.Open(name)
		if err != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, maxCrashFileReadBytes))
		_ = f.Close()
		_ = root.Remove(name)
		if rerr != nil || len(raw) == 0 {
			continue
		}
		processed++
		now := time.Now().UTC()
		if g.c.opts.Now != nil {
			now = g.c.opts.Now().UTC()
		}
		report, ok := g.parseCrash(name, raw, info.ModTime().UTC())
		if !ok {
			continue
		}
		fp := computeExceptionFingerprint(report)
		if !g.excLimiter.allow(fp, now) {
			g.c.drop(3, 0, 1)
			continue
		}
		g.enqueueException(report, now)
	}
}

func (g *analyticsGeneration) parseCrash(name string, raw []byte, modified time.Time) (ExceptionReport, bool) {
	if !strings.HasSuffix(name, ".json") {
		return ParseGoCrashReport(raw, g.defaultProduct, crashFileRole(name), modified)
	}
	var report ExceptionReport
	if json.Unmarshal(raw, &report) != nil {
		return ExceptionReport{}, false
	}
	report = SanitizeExceptionReport(report)
	if report.ProcessRole == "" {
		report.ProcessRole = crashFileRole(name)
	}
	if report.Product == "" {
		report.Product = productForRole(report.ProcessRole, g.defaultProduct)
	}
	return report, true
}
