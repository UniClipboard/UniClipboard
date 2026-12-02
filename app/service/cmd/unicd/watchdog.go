package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const (
	defaultWatchdogInterval     = 30 * time.Second
	defaultWatchdogProbeTimeout = 5 * time.Second
	defaultWatchdogThreshold    = 2
	defaultWatchdogMinGap       = 15 * time.Minute
	maxHangSnapshots            = 4
	maxHangSnapshotBytes        = 512 << 10
)

type hangWatchdogOptions struct {
	Dir          string
	Interval     time.Duration
	ProbeTimeout time.Duration
	Threshold    int
	MinGap       time.Duration
	Logger       *slog.Logger
	ProbeStatus  func(context.Context) error
	ProbeService func(context.Context) error
	CaptureStack func() []byte
	Now          func() time.Time
}

func startHangWatchdog(ctx context.Context, dir, socket string, logger *slog.Logger) {
	client := api.NewClient(socket)
	go runHangWatchdog(ctx, hangWatchdogOptions{
		Dir:          dir,
		Interval:     defaultWatchdogInterval,
		ProbeTimeout: defaultWatchdogProbeTimeout,
		Threshold:    defaultWatchdogThreshold,
		MinGap:       defaultWatchdogMinGap,
		Logger:       logger,
		ProbeStatus: func(pctx context.Context) error {
			_, err := client.Status(pctx)
			return err
		},
		ProbeService: func(pctx context.Context) error {
			_, err := client.Service(pctx)
			return err
		},
	})
}

func runHangWatchdog(ctx context.Context, opts hangWatchdogOptions) {
	if opts.Interval <= 0 {
		opts.Interval = defaultWatchdogInterval
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = defaultWatchdogProbeTimeout
	}
	if opts.Threshold <= 0 {
		opts.Threshold = defaultWatchdogThreshold
	}
	if opts.MinGap <= 0 {
		opts.MinGap = defaultWatchdogMinGap
	}
	if opts.CaptureStack == nil {
		opts.CaptureStack = captureAllGoroutineStacks
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	consecutive := 0
	var lastSnapshot time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return
		}
		pctx, cancel := context.WithTimeout(ctx, opts.ProbeTimeout)
		statusErr := opts.ProbeStatus(pctx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if statusErr == nil {
			consecutive = 0
			continue
		}
		consecutive++
		if consecutive < opts.Threshold {
			continue
		}
		now := opts.Now().UTC()
		if !lastSnapshot.IsZero() && now.Sub(lastSnapshot) < opts.MinGap {
			continue
		}
		lastSnapshot = now

		svcState := "error"
		if opts.ProbeService != nil {
			sctx, scancel := context.WithTimeout(ctx, opts.ProbeTimeout)
			svcErr := opts.ProbeService(sctx)
			scancel()
			if ctx.Err() != nil {
				return
			}
			svcState = classifyProbeError(svcErr)
		}
		statusState := classifyProbeError(statusErr)
		goroutines := runtime.NumGoroutine()
		stack := opts.CaptureStack()
		_ = writeHangSnapshot(opts.Dir, now, svcState, statusState, goroutines, stack)
		if opts.Logger != nil {
			opts.Logger.Warn("service.hang_detected",
				"service_probe", svcState,
				"status_probe", statusState,
				"goroutines", strconv.Itoa(goroutines),
			)
		}
		logDaemonStderr("hang watchdog captured snapshot: service_probe=%s status_probe=%s goroutines=%d", svcState, statusState, goroutines)
	}
}

func classifyProbeError(err error) string {
	if err == nil {
		return "ok"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "error"
}

func captureAllGoroutineStacks() []byte {
	size := 64 << 10
	for {
		buf := make([]byte, size)
		n := runtime.Stack(buf, true)
		if n < len(buf) || size >= maxHangSnapshotBytes {
			return buf[:n]
		}
		size *= 2
		if size > maxHangSnapshotBytes {
			size = maxHangSnapshotBytes
		}
	}
}

func sanitizeHangStack(profileDir string, raw []byte) []byte {
	s := string(raw)
	if profileDir != "" {
		clean := filepath.Clean(profileDir)
		s = strings.ReplaceAll(s, clean, "<profile>")
		if slash := filepath.ToSlash(clean); slash != clean {
			s = strings.ReplaceAll(s, slash, "<profile>")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		clean := filepath.Clean(home)
		s = strings.ReplaceAll(s, clean, "<home>")
		if slash := filepath.ToSlash(clean); slash != clean {
			s = strings.ReplaceAll(s, slash, "<home>")
		}
	}
	return []byte(s)
}

func writeHangSnapshot(profileDir string, now time.Time, serviceProbe, statusProbe string, goroutines int, rawStack []byte) error {
	logsDir := filepath.Join(profileDir, "logs")
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		return err
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "time=%s\n", now.UTC().Format(time.RFC3339Nano))
	fmt.Fprintf(&out, "service=unicd version=%s build=%s os=%s arch=%s\n", releaseinfo.Version, releaseinfo.BuildNumber, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&out, "goroutines=%d\n", goroutines)
	fmt.Fprintf(&out, "service_probe=%s\n", serviceProbe)
	fmt.Fprintf(&out, "status_probe=%s\n", statusProbe)
	out.WriteString("---\n")
	sanitized := sanitizeHangStack(profileDir, rawStack)
	budget := maxHangSnapshotBytes - out.Len()
	if budget > 0 {
		if len(sanitized) > budget {
			sanitized = sanitized[:budget]
		}
		out.Write(sanitized)
	}

	name := fmt.Sprintf("hang-%d.txt", now.UTC().UnixNano())
	target := filepath.Join(logsDir, name)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	pruneHangSnapshots(logsDir, maxHangSnapshots)
	return nil
}

func pruneHangSnapshots(logsDir string, keep int) {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "hang-") && strings.HasSuffix(name, ".txt") {
			files = append(files, name)
		}
	}
	if len(files) <= keep {
		return
	}
	sort.Strings(files)
	for _, name := range files[:len(files)-keep] {
		_ = os.Remove(filepath.Join(logsDir, name))
	}
}
