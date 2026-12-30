package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/sqldb"
)

// Signal entry from SQLite itself, then leave the driver executing a long
// recursive statement. Blocking inside a Go callback would prevent SQLite
// from observing an interrupt.
func verifyBlockedSnapshots() {
	var armed atomic.Bool
	entered := make(chan struct{}, 1)
	require(sqlite.RegisterScalarFunction("snapshot_probe", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		if armed.CompareAndSwap(true, false) {
			entered <- struct{}{}
			return int64(1), nil
		}
		return int64(0), nil
	}) == nil, "register snapshot probe")
	for _, kind := range []string{"overflow", "overflow-http", "replace", "state", "diagnostic", "sdk-close", "sdk-cancel", "sdk-deadline"} {
		for _, table := range []string{"history_state", "devices", "device_bindings"} {
			verifyBlockedClose(kind, table, &armed, entered)
		}
	}
}

func verifyBlockedClose(kind, table string, armed *atomic.Bool, entered chan struct{}) {
	dir := must(os.MkdirTemp("", "blocked-mobile"))
	defer func() { require(os.RemoveAll(dir) == nil, "remove private profile") }()
	dir = must(filepath.EvalSymlinks(dir))
	cfg := fmt.Sprintf(`{"data_dir":%q,"foreground":true}`, dir)
	var m *mobile.Engine
	var core *engine.Engine
	host := &board{pause: make(chan func(), 1), reset: make(chan bool, 1)}
	if strings.HasPrefix(kind, "sdk-") {
		core = must(engine.New(context.Background(), engine.Options{DataDir: dir}))
	} else {
		m = must(mobile.NewEngine(cfg))
		must(m.SubscribeHost(host))
		if kind == "overflow-http" {
			require(m.Start(nil) == nil, "start HTTP host")
			l := must(net.Listen("tcp", "127.0.0.1:0"))
			addr := l.Addr().String()
			require(l.Close() == nil, "release port")
			raw := must(m.ExternalAccess(fmt.Sprintf(`{"enabled":true,"listen":%q,"allow_read":true,"allow_write":true}`, addr)))
			require(strings.Contains(raw, `"listening":true`), "listener not started")
		}
	}
	db := must(sql.Open(sqldb.Driver, filepath.Join(dir, "unic.db")))
	defer func() { require(db.Close() == nil, "close fixture database") }()
	if table == "device_bindings" {
		// The bindings cursor is skipped when there are no visible devices.
		must(db.Exec("INSERT INTO devices(id,public_key,trust,revision,created_ms,updated_ms) VALUES('fixture',zeroblob(32),'pending',1,0,0)"))
	}
	// A view's LIMIT is evaluated even when this fresh profile has no devices.
	must(db.Exec("ALTER TABLE " + table + " RENAME TO saved_snapshot_rows"))
	must(db.Exec("CREATE VIEW " + table + ` AS SELECT * FROM saved_snapshot_rows LIMIT
 CASE WHEN snapshot_probe() THEN (
 WITH RECURSIVE work(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM work WHERE n<100000000)
 SELECT MAX(n) FROM work) ELSE -1 END`))
	elapsed := interruptSnapshot(kind, table, m, core, host, armed, entered)
	if m != nil {
		checkClosed := func(_ string, err error) {
			var result struct {
				Code string `json:"code"`
			}
			require(err != nil && json.Unmarshal([]byte(err.Error()), &result) == nil && result.Code == "closed", "wrong post-close error")
		}
		checkClosed(m.GetState())
		checkClosed(m.SubscribeHost(host))
	}
	must(db.Exec("DROP VIEW " + table))
	must(db.Exec("ALTER TABLE saved_snapshot_rows RENAME TO " + table))
	reopened := must(mobile.NewEngine(cfg))
	must(reopened.GetState())
	require(reopened.Close(nil) == nil, "close reopened profile")
	fmt.Printf("PASS blocked-%s %s close_us=%d reopened=true\n", kind, table, elapsed.Microseconds())
}

func interruptSnapshot(kind, table string, m *mobile.Engine, core *engine.Engine, host *board, armed *atomic.Bool, entered chan struct{}) time.Duration {
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	switch kind {
	case "sdk-close", "sdk-cancel", "sdk-deadline":
		armed.Store(true)
		switch kind {
		case "sdk-close":
			ctx = context.Background()
		case "sdk-deadline":
			var timeout context.CancelFunc
			ctx, timeout = context.WithTimeout(ctx, 250*time.Millisecond)
			defer timeout()
		}
		go func() { _, err := core.SubscribeEvents(ctx); done <- err }()
	case "overflow", "overflow-http":
		paused, release := make(chan struct{}), make(chan struct{})
		host.pause <- func() { close(paused); <-release }
		notify := func() { require(m.UpdateHostCapabilities(`{"foreground":true}`) == nil, "enqueue capability") }
		notify()
		select {
		case <-paused:
		case <-time.After(2 * time.Second):
			panic("missing pause")
		}
		for range 160 {
			notify()
		}
		armed.Store(true)
		close(release)
	case "replace":
		armed.Store(true)
		go func() { _, err := m.SubscribeHost(host); done <- err }()
	case "diagnostic":
		armed.Store(true)
		go func() { _, err := m.ExportDiagnosticArchive("{}"); done <- err }()
	case "state":
		armed.Store(true)
		go func() { _, err := m.GetState(); done <- err }()
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		panic("snapshot query did not start")
	}
	if kind == "sdk-close" {
		// A second snapshot must be able to time out without the first returning.
		queued, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer stop()
		wait := make(chan error, 1)
		go func() { _, err := core.GetState(queued); wait <- err }()
		select {
		case err := <-wait:
			require(errors.Is(err, context.DeadlineExceeded), "queued query deadline")
		case <-time.After(time.Second):
			panic("queued query ignored deadline")
		}
	}
	var replacement chan error
	if kind == "diagnostic" {
		replacement = make(chan error, 1)
		go func() { _, err := m.SubscribeHost(host); replacement <- err }()
		select {
		case err := <-replacement:
			require(err == nil, "replacement failed before diagnostic finished")
			panic("replacement did not wait for diagnostic")
		case <-time.After(50 * time.Millisecond):
		}
	}
	start := time.Now()
	cancelOrClose(kind, table, cancel, m, core)
	if !strings.HasPrefix(kind, "overflow") {
		select {
		case err := <-done:
			if kind != "diagnostic" {
				require(err != nil, "cancelled snapshot succeeded")
			}
			if kind == "sdk-deadline" {
				require(errors.Is(err, context.DeadlineExceeded), "deadline not propagated")
			}
			if kind == "sdk-cancel" {
				require(errors.Is(err, context.Canceled), "cancellation not propagated")
			}
		case <-time.After(time.Second):
			panic("snapshot did not exit")
		}
	}
	select {
	case <-host.reset:
		panic("late reset after close")
	default:
	}
	if replacement != nil {
		require(<-replacement != nil, "replacement survived shutdown")
	}
	if kind == "sdk-cancel" || kind == "sdk-deadline" {
		must(core.GetState(context.Background()))
		require(core.Close(context.Background()) == nil, "close after caller cancellation")
	}
	return time.Since(start)
}

func cancelOrClose(kind, table string, cancel context.CancelFunc, m *mobile.Engine, core *engine.Engine) {
	closed := make(chan error, 1)
	go func() {
		if kind == "sdk-deadline" {
			closed <- nil
			return
		}
		if kind == "sdk-cancel" {
			cancel()
			closed <- nil
			return
		}
		if core != nil {
			closed <- core.Close(context.Background())
			return
		}
		closed <- m.Close(nil)
	}()
	select {
	case err := <-closed:
		require(err == nil, "close error")
	case <-time.After(time.Second):
		panic("close blocked in " + kind + " " + table)
	}
}
