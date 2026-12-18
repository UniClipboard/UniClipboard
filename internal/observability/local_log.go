package observability

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
)

// Options is host-only. Test hosts can shorten intervals without adding
// production TOML switches. The production zero values enforce the contract.
type Options struct {
	Now func() time.Time
	// LocalOutput mirrors already-sanitized JSON on the local worker only.
	LocalOutput        func([]byte)
	Dir                string
	Config             Config
	ServiceName        string
	Version            string
	Changed            func()
	Token              func(context.Context) (string, error)
	MetricsInterval    time.Duration
	LogInterval        time.Duration
	AnalyticsInterval  time.Duration
	TraceInterval      time.Duration
	ExceptionCooldown  time.Duration
	ExceptionHourlyCap int
	CLITemporary       bool
}

// localLog owns the bounded writer and its synchronization. Startup logging
// uses it before the host can construct a remote telemetry controller.
type localLog struct {
	mu         sync.Mutex
	opts       Options
	closed     bool
	local      chan []byte
	localFlush chan chan struct{}
	localStop  chan struct{}
	localDone  chan struct{}
	states     [5]SignalState
	drops      [5][5]uint64
}

func openLocalLog(o Options) *localLog {
	c := &localLog{opts: o, local: make(chan []byte, 1024), localFlush: make(chan chan struct{}), localStop: make(chan struct{}), localDone: make(chan struct{})}
	for i := range c.states {
		c.states[i].State = "disabled"
	}
	go c.localWorker()
	return c
}

func (c *localLog) stopStartupLog() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.localStop)
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	select {
	case <-c.localDone:
	case <-ctx.Done():
	}
}

func (c *localLog) drop(i, reason int, n uint64) {
	c.mu.Lock()
	c.states[i].Dropped += n
	c.drops[i][reason] += n
	c.mu.Unlock()
}

func (c *localLog) enqueueLocalLogLocked(encoded []byte) {
	if len(encoded) > 8192 {
		c.states[0].Dropped++
		c.drops[0][1]++
		return
	}
	select {
	case c.local <- encoded:
	default:
		c.states[0].Dropped++
		c.drops[0][0]++
	}
}

// openLogRoot confines the writer to the profile. A nil root leaves the
// local queue operational for mirrors, flush acknowledgements and drop counts.
func openLogRoot(dir string) *os.Root {
	base, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = base.Close() }()
	if err = base.Mkdir("logs", 0o700); err != nil && !os.IsExist(err) {
		return nil
	}
	st, err := base.Lstat("logs")
	if err != nil || !st.IsDir() {
		return nil
	}
	if runtime.GOOS != "android" {
		if err := base.Chmod("logs", 0o700); err != nil {
			return nil
		}
	}
	root, err := base.OpenRoot("logs")
	if err != nil {
		return nil
	}
	if runtime.GOOS == "android" {
		if err := chmodAndroidLogDirectory(root, st); err != nil {
			_ = root.Close()
			return nil
		}
	}
	return root
}

type logSegment struct {
	file   *os.File
	size   int64
	opened time.Time
}

func (s *logSegment) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
	*s = logSegment{}
}

// Engine and Desktop startup writers share a retained segment budget. Serialize
// rotation, retention and append across the local writer processes.
func (s *logSegment) append(root *os.Root, retention *lockedfile.Mutex, b []byte) error {
	unlock, err := retention.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if s.file != nil && (s.size+int64(len(b)) > 4<<20 || time.Since(s.opened) >= 7*24*time.Hour) {
		s.close()
	}
	if err := pruneLogs(root, int64(len(b))); err != nil {
		return err
	}
	if s.file != nil {
		// A retention pass in this or another process may have unlinked the file.
		current, currentErr := root.Lstat(filepath.Base(s.file.Name()))
		original, originalErr := s.file.Stat()
		if currentErr != nil || originalErr != nil || !os.SameFile(current, original) {
			s.close()
		}
	}
	if s.file == nil {
		s.opened = time.Now()
		s.file, err = root.OpenFile(fmt.Sprintf("segment-%d.jsonl", s.opened.UnixNano()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
	}
	n, err := s.file.Write(b)
	s.size += int64(n)
	return err
}

func (c *localLog) localWorker() {
	defer close(c.localDone)
	root := openLogRoot(c.opts.Dir)
	var prune <-chan time.Time
	if root != nil {
		defer func() { _ = root.Close() }()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		prune = ticker.C
	}
	retention := lockedfile.MutexAt(filepath.Join(c.opts.Dir, "logs", "retention.lock"))
	var segment logSegment
	defer segment.close()
	write := func(b []byte) {
		c.mirrorLocal(b)
		if root == nil || segment.append(root, retention, b) != nil {
			c.drop(0, 3, 1)
		}
	}
	drainQueued := func() {
		for {
			select {
			case b := <-c.local:
				write(b)
			default:
				return
			}
		}
	}
	for {
		select {
		case b := <-c.local:
			write(b)
		case ack := <-c.localFlush:
			drainQueued()
			if segment.file != nil {
				_ = segment.file.Sync()
			}
			close(ack)
		case <-prune:
			if unlock, err := retention.Lock(); err == nil {
				_ = pruneLogs(root, 0)
				unlock()
			}
		case <-c.localStop:
			drainQueued()
			return
		}
	}
}

func chmodAndroidLogDirectory(root *os.Root, expected fs.FileInfo) error {
	// Android blocks the fchmodat2 syscall used by Root.Chmod.
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	current, err := dir.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(expected, current) {
		return os.ErrInvalid
	}
	return dir.Chmod(0o700)
}

func (c *localLog) mirrorLocal(b []byte) {
	if c.opts.LocalOutput != nil {
		func() { defer func() { _ = recover() }(); c.opts.LocalOutput(b) }()
	}
}

// FlushLocal waits until already-enqueued local log records are processed by
// the local worker, up to ctx cancellation. It is reserved for explicit local
// diagnostic export and must never be called from Engine business callbacks.
func (c *localLog) FlushLocal(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan struct{})
	select {
	case c.localFlush <- ack:
	case <-c.localDone:
		return true
	case <-ctx.Done():
		return false
	}
	select {
	case <-ack:
		return true
	case <-c.localDone:
		return true
	case <-ctx.Done():
		return false
	}
}

func pruneLogs(root *os.Root, incoming int64) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	type segment struct {
		name    string
		created time.Time
		size    int64
	}
	var files []segment
	var total int64
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "segment-") || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 || e.IsDir() {
			return errors.New("unsafe log entry")
		}
		ns, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(e.Name(), "segment-"), ".jsonl"), 10, 64)
		if err != nil {
			continue
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		files = append(files, segment{e.Name(), time.Unix(0, ns), st.Size()})
		total += st.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].created.Before(files[j].created) })
	for _, f := range files {
		if total+incoming <= 20<<20 && time.Since(f.created) <= 7*24*time.Hour {
			continue
		}
		if err := root.Remove(f.name); err != nil {
			return err
		}
		total -= f.size
	}
	return nil
}
