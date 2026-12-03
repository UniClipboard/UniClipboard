package observability

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxCrashFileReadBytes = 64 << 10 // 64 KiB
	maxCrashFilesRetained = 8
	crashFilePrefix       = "crash-"
	pendingJSONPrefix     = "crash-pending-"
)

// InstallCrashOutput binds Go's runtime/debug.SetCrashOutput to a private file
// under <profileDir>/logs/ so unrecovered panics and runtime fatal crashes are
// persisted without needing IPC or network at crash time.
// Call the returned cleanup function on normal exit to remove the empty file.
func InstallCrashOutput(profileDir, role string) (func(), error) {
	if profileDir == "" {
		return func() {}, errors.New("empty profile directory")
	}
	if !ValidProcessRole(role) || role == "" {
		role = "unicd"
	}
	logsDir := filepath.Join(profileDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return func() {}, err
	}
	root, err := os.OpenRoot(logsDir)
	if err != nil {
		return func() {}, err
	}
	defer func() { _ = root.Close() }()

	if countCrashFiles(logsDir) >= maxCrashFilesRetained {
		return func() {}, nil
	}
	name := fmt.Sprintf("%s%s-%d-%d.txt", crashFilePrefix, role, os.Getpid(), time.Now().UTC().UnixNano())
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return func() {}, err
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		_ = f.Close()
		_ = root.Remove(name)
		return func() {}, err
	}
	cleanup := func() {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		_ = f.Close()
		r, err := os.OpenRoot(logsDir)
		if err != nil {
			return
		}
		defer func() { _ = r.Close() }()
		if info, err := r.Lstat(name); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
			_ = r.Remove(name)
		}
	}
	return cleanup, nil
}

// WritePendingException persists a sanitized ExceptionReport under
// <profileDir>/logs/ for pickup on next startup (used when unicd is unreachable
// or before a fatal JS/host exit).
func WritePendingException(profileDir string, report ExceptionReport) error {
	if profileDir == "" {
		return errors.New("empty profile directory")
	}
	sanitized := SanitizeExceptionReport(report)
	if sanitized.Timestamp.IsZero() {
		sanitized.Timestamp = time.Now().UTC()
	}
	data, err := json.Marshal(sanitized)
	if err != nil || len(data) > MaxExceptionPayloadBytes {
		return errors.New("oversize exception report")
	}
	logsDir := filepath.Join(profileDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return err
	}
	if countCrashFiles(logsDir) >= maxCrashFilesRetained {
		return nil
	}
	root, err := os.OpenRoot(logsDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	role := sanitized.ProcessRole
	if role == "" {
		role = "unicd"
	}
	finalName := fmt.Sprintf("%s%s-%d-%d.json", pendingJSONPrefix, role, os.Getpid(), time.Now().UTC().UnixNano())
	tmpName := "." + finalName
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmpName) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmpName, finalName)
}

// ClearPendingCrashes removes unsent crash and pending exception files when
// telemetry is disabled so records from before disable are never uploaded later.
func ClearPendingCrashes(profileDir string) {
	if profileDir == "" {
		return
	}
	logsDir := filepath.Join(profileDir, "logs")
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
	for _, entry := range entries {
		name := entry.Name()
		if !isCrashArtifactName(name) {
			continue
		}
		if strings.HasSuffix(name, ".txt") && crashFilePID(name) == selfPID {
			continue
		}
		_ = root.Remove(name)
	}
}

func countCrashFiles(logsDir string) int {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if isCrashArtifactName(e.Name()) {
			n++
		}
	}
	return n
}

func isCrashArtifactName(name string) bool {
	return strings.HasPrefix(name, crashFilePrefix) && (strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".json"))
}

// crashFilePID extracts the PID from crash-<role>-<pid>-<ts>.txt (or crash-pending-...).
func crashFilePID(name string) int {
	base := strings.TrimSuffix(strings.TrimSuffix(name, ".txt"), ".json")
	parts := strings.Split(base, "-")
	if len(parts) < 4 {
		return 0
	}
	pid, err := strconv.Atoi(parts[len(parts)-2])
	if err != nil {
		return 0
	}
	return pid
}

func crashFileRole(name string) string {
	trimmed := strings.TrimPrefix(name, pendingJSONPrefix)
	if trimmed == name {
		trimmed = strings.TrimPrefix(name, crashFilePrefix)
	}
	trimmed = strings.TrimSuffix(strings.TrimSuffix(trimmed, ".txt"), ".json")
	parts := strings.Split(trimmed, "-")
	if len(parts) < 3 {
		return "unicd"
	}
	role := strings.Join(parts[:len(parts)-2], "-")
	if ValidProcessRole(role) && role != "" {
		return role
	}
	return "unicd"
}

func productForRole(role, fallback string) string {
	switch role {
	case "gui", "tray", "quick_panel", "update":
		return "desktop"
	case "mobile", "mobile_js", "ios_metrickit":
		return "mobile"
	default:
		if fallback != "" {
			return normalizeProduct(fallback)
		}
		return "cli"
	}
}

// ParseGoCrashReport parses a Go runtime crash output file produced by
// debug.SetCrashOutput into a sanitized ExceptionReport.
func ParseGoCrashReport(raw []byte, defaultProduct, role string, ts time.Time) (ExceptionReport, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ExceptionReport{}, false
	}
	lines := strings.Split(text, "\n")
	excType := "runtime.FatalCrash"
	rawValue := ""
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "panic:"):
			excType = "runtime.Panic"
			rawValue = strings.TrimSpace(strings.TrimPrefix(l, "panic:"))
		case strings.HasPrefix(l, "fatal error:"):
			excType = "runtime.FatalError"
			rawValue = l
		case strings.HasPrefix(l, "SIGSEGV:"), strings.HasPrefix(l, "SIGBUS:"), strings.HasPrefix(l, "SIGABRT:"):
			excType = "runtime.Signal"
			rawValue = l
		}
		if rawValue != "" {
			break
		}
	}
	// Parse only the first (crashing) goroutine stack to stay bounded and accurate.
	var topDown []ExceptionFrame
	inGoroutine := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "goroutine ") && strings.HasSuffix(trimmed, ":") {
			if inGoroutine {
				break
			}
			inGoroutine = true
			continue
		}
		if !inGoroutine {
			continue
		}
		if trimmed == "" {
			break
		}
		if strings.HasPrefix(trimmed, "created by ") {
			break
		}
		if !strings.HasPrefix(l, "\t") && !strings.HasPrefix(l, " ") {
			fn := trimmed
			if idx := strings.LastIndex(fn, "("); idx > 0 {
				fn = fn[:idx]
			}
			if i+1 < len(lines) && (strings.HasPrefix(lines[i+1], "\t") || strings.HasPrefix(lines[i+1], " ")) {
				loc := strings.TrimSpace(lines[i+1])
				if sp := strings.IndexByte(loc, ' '); sp > 0 {
					loc = loc[:sp]
				}
				file := loc
				lineNo := 0
				if colon := strings.LastIndexByte(loc, ':'); colon > 0 {
					file = loc[:colon]
					if n, err := strconv.Atoi(loc[colon+1:]); err == nil {
						lineNo = n
					}
				}
				file = SanitizeExceptionFilename(file)
				fn = SanitizeExceptionFunction(fn)
				inApp := strings.HasPrefix(file, "github.com/uniclipboard/unic/") || strings.HasPrefix(fn, "github.com/uniclipboard/unic/")
				topDown = append(topDown, ExceptionFrame{
					Function: fn,
					Filename: file,
					LineNo:   lineNo,
					InApp:    inApp,
					Platform: "go",
					Lang:     "go",
				})
				i++
				if len(topDown) >= MaxExceptionFrames {
					break
				}
			}
		}
	}
	if rawValue == "" && len(topDown) == 0 {
		return ExceptionReport{}, false
	}
	for i, j := 0, len(topDown)-1; i < j; i, j = i+1, j-1 {
		topDown[i], topDown[j] = topDown[j], topDown[i]
	}
	return SanitizeExceptionReport(ExceptionReport{
		Product:     productForRole(role, defaultProduct),
		ProcessRole: role,
		Type:        excType,
		Value:       rawValue,
		Handled:     false,
		Frames:      topDown,
		Timestamp:   ts,
	}), true
}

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

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if isCrashArtifactName(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	selfPID := os.Getpid()
	processed := 0
	for _, name := range names {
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
		if info.Size() == 0 {
			// Empty leftover file from a previous non-crashing process.
			_ = root.Remove(name)
			continue
		}
		if processed >= maxCrashFilesRetained {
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
		var report ExceptionReport
		var ok bool
		if strings.HasSuffix(name, ".json") {
			if json.Unmarshal(raw, &report) == nil {
				report = SanitizeExceptionReport(report)
				if report.ProcessRole == "" {
					report.ProcessRole = crashFileRole(name)
				}
				if report.Product == "" {
					report.Product = productForRole(report.ProcessRole, g.defaultProduct)
				}
				ok = true
			}
		} else {
			role := crashFileRole(name)
			report, ok = ParseGoCrashReport(raw, g.defaultProduct, role, info.ModTime().UTC())
		}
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
