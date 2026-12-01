package observability

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const startupJournalLimit = 32

func startupDirectory(product string) string { return filepath.Join("startup-metrics", product) }

func openStartupDirectory(profile, product string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(profile)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	path := startupDirectory(product)
	if create {
		if err := root.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	return root.OpenRoot(path)
}

func clearStartupJournal(profile, product string) {
	if profile == "" {
		return
	}
	root, err := openStartupDirectory(profile, product, false)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	// Invalidate the entire generation first. An active lease may keep an
	// individual slot alive until its owner next updates or exits.
	_ = root.Remove("epoch")
	for _, entry := range startupEntries(root) {
		if startupEntry(entry) {
			_ = root.Remove(filepath.Join(entry.Name(), "admitted"))
			_ = root.RemoveAll(entry.Name())
		}
	}
}

func startupEntries(root *os.Root) []os.DirEntry {
	f, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	entries, _ := f.ReadDir(startupJournalLimit + 3)
	return entries
}

func startupEntry(entry os.DirEntry) bool {
	name, found := strings.CutPrefix(entry.Name(), "attempt-")
	return entry.IsDir() && found && validStartupToken(name)
}

func validStartupToken(s string) bool {
	if len(s) != 16 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func newStartupToken() string {
	var id [8]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func readStartupToken(root *os.Root, path string) string {
	f, err := root.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 17))
	if err != nil || !validStartupToken(string(data)) {
		return ""
	}
	return string(data)
}

func startupAdmitted(root *os.Root, name, epoch string) bool {
	return epoch != "" && readStartupToken(root, filepath.Join(name, "admitted")) == epoch
}

func openStartupLock(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryStartupLock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readStartup(root *os.Root, name, product string) (startupMeasurement, bool) {
	var record startupMeasurement
	f, err := root.Open(name)
	if err != nil {
		return record, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 2049))
	if err != nil || len(data) > 2048 || json.Unmarshal(data, &record) != nil {
		return record, false
	}
	return record, validStartup(record, product)
}

func writeStartup(root *os.Root, name string, record startupMeasurement) bool {
	data, err := json.Marshal(record)
	if err != nil {
		return false
	}
	path := name + ".tmp"
	if err := root.WriteFile(path, data, 0o600); err != nil {
		return false
	}
	defer func() { _ = root.Remove(path) }()
	return root.Rename(path, name) == nil
}

// Recover only on a subsequent client launch. A service restart must not
// turn a still-running foreground launch into an interruption.
func recoverStartup(root *os.Root, product, epoch string, entries []os.DirEntry) {
	for _, entry := range entries {
		if !startupEntry(entry) {
			continue
		}
		name := entry.Name()
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > startupMaxAge {
			_ = root.RemoveAll(name)
			continue
		}
		state := filepath.Join(name, "state")
		lock, err := openStartupLock(root, filepath.Join(name, "lock"))
		if err != nil {
			continue
		}
		record, ok := readStartup(root, state, product)
		if !startupAdmitted(root, name, epoch) || !ok {
			_ = lock.Close()
			_ = root.RemoveAll(name)
			continue
		}
		if record.Result == "running" {
			record.Result, record.DurationMS, record.Stages = "interrupted", 0, nil
			writeStartup(root, state, record)
		}
		_ = lock.Close()
	}
}

func (a *StartupAttempt) journal(profile, product string, enabled func() bool) {
	if !enabled() {
		return
	}
	root, err := openStartupDirectory(profile, product, true)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	gate, err := openStartupLock(root, "lock")
	if err != nil {
		return
	}
	epoch := readStartupToken(root, "epoch")
	if epoch == "" {
		epoch = newStartupToken()
		if !enabled() || root.WriteFile("epoch", []byte(epoch), 0o600) != nil {
			_ = gate.Close()
			return
		}
	}
	recoverStartup(root, product, epoch, startupEntries(root))
	var slots int
	for _, entry := range startupEntries(root) {
		if startupEntry(entry) {
			slots++
		}
	}
	if slots >= startupJournalLimit {
		_ = gate.Close()
		return
	}
	name := "attempt-" + newStartupToken()
	if err := root.Mkdir(name, 0o700); err != nil {
		_ = gate.Close()
		return
	}
	lease, err := openStartupLock(root, filepath.Join(name, "lock"))
	if err != nil {
		_ = gate.Close()
		_ = root.RemoveAll(name)
		return
	}
	defer func() { _ = lease.Close() }()
	admit := enabled() && readStartupToken(root, "epoch") == epoch && root.WriteFile(filepath.Join(name, "admitted"), []byte(epoch), 0o600) == nil
	_ = gate.Close()
	if !admit {
		_ = lease.Close()
		_ = root.RemoveAll(name)
		return
	}
	state := filepath.Join(name, "state")
	slowPath := filepath.Join(name, "slow")
	slowTimer := time.NewTimer(max(0, startupSlowAfter-time.Since(a.started)))
	defer slowTimer.Stop()
	expiry := time.NewTimer(max(0, startupMaxAge-time.Since(a.started)))
	defer expiry.Stop()
	wroteSlow := false
	for {
		a.mu.Lock()
		record := a.current
		slow := a.slow
		a.mu.Unlock()
		if readStartupToken(root, "epoch") != epoch || !startupAdmitted(root, name, epoch) || !enabled() || record.Result == "discarded" {
			_ = lease.Close()
			_ = root.RemoveAll(name)
			return
		}
		if slow != nil && !wroteSlow {
			wroteSlow = writeStartup(root, slowPath, *slow)
		}
		if !writeStartup(root, state, record) || record.Result != "running" {
			return
		}
		select {
		case <-a.wake:
		case <-slowTimer.C:
			a.mu.Lock()
			if a.current.Result == "running" {
				a.markSlow(time.Now())
			}
			a.mu.Unlock()
		case <-expiry.C:
			_ = lease.Close()
			_ = root.RemoveAll(name)
			return
		}
	}
}

func (c *Controller) startupProduct() string {
	if c.opts.ServiceName == "unic-mobile" {
		return "mobile"
	}
	return "desktop"
}

func (g *generation) collectStartup() {
	if g.c.opts.Dir == "" || g.ctx.Err() != nil {
		return
	}
	product := g.c.startupProduct()
	root, err := openStartupDirectory(g.c.opts.Dir, product, false)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	epoch := readStartupToken(root, "epoch")
	if epoch == "" {
		return
	}
	for _, entry := range startupEntries(root) {
		if !startupEntry(entry) || g.ctx.Err() != nil {
			continue
		}
		name := entry.Name()
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > startupMaxAge {
			_ = root.RemoveAll(name)
			continue
		}
		if !startupAdmitted(root, name, epoch) {
			continue
		}
		slowPath := filepath.Join(name, "slow")
		if slow, ok := readStartup(root, slowPath, product); ok && slow.Result == "slow" && root.Remove(slowPath) == nil {
			g.inst.startup.record(g.ctx, slow)
		}
		state := filepath.Join(name, "state")
		record, ok := readStartup(root, state, product)
		if !ok || record.Result == "running" || record.Result == "slow" {
			continue
		}
		// The producer writes the slow record before the terminal record.
		// The terminal may have landed just after the first slow check.
		if slow, ok := readStartup(root, slowPath, product); ok && slow.Result == "slow" && root.Remove(slowPath) == nil {
			g.inst.startup.record(g.ctx, slow)
		}
		if root.Remove(state) == nil {
			g.inst.startup.record(g.ctx, record)
			_ = root.RemoveAll(name)
		}
	}
}
