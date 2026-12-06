package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"

	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/fsnotify/fsnotify"

	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/tcnet"
)

const debounce = 150 * time.Millisecond

// State is a snapshot of the manager, for `unic config` and the API.
type State struct {
	CacheScope string `json:"scope"`
	Revision   string `json:"revision"`
	ApplyError string `json:"apply_error,omitempty"`
	Path       string `json:"path"`
	Config     Config `json:"config"`
	// Error is why the last reload was rejected; Config is then the last
	// good one. Empty when the file on disk is what is in effect.
	Error string `json:"error,omitempty"`
	// RestartRequired lists keys whose new value waits for a restart.
	RestartRequired []string `json:"restart_required,omitempty"`
	// DERP is the running service's content-free state, populated by the host.
	DERP *tcnet.DERPStatus `json:"derp,omitempty"`
}

// Manager holds the current configuration and reloads it when the file changes.
type Manager struct {
	path string
	logf func(string, ...any)

	ioMu       sync.Mutex
	raw        []byte
	applyError string
	mu         sync.RWMutex
	cur        Config
	started    Config // as of startup, for keys that need a restart
	err        error
	marked     map[string]bool // keys the host found to need a restart

	// OnChange, if set before Watch, is called after each reload attempt
	// (good or bad) with the state after it.
	OnChange func(old, cur Config, err error)
	// ValidateUpdate checks host-owned runtime constraints before publishing a save.
	ValidateUpdate func(old, next Config) error
}

// Open reads path, creating it from the template first if absent. A file
// that is present but invalid is an error: at startup there is no previous
// configuration to fall back to.
func Open(path string, logf func(string, ...any)) (*Manager, error) {
	if err := WriteTemplate(path); err != nil {
		return nil, err
	}
	m := &Manager{path: path, logf: logf}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	m.cur, m.started, m.raw = c, c, raw
	return m, nil
}

// Static returns a manager that holds c and never changes (tests).
func Static(c Config) *Manager { return &Manager{cur: c, started: c} }

// Current is the configuration in effect now.
func (m *Manager) Current() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cur
}

// State describes the manager.
func (m *Manager) State() State {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sum := sha256.Sum256(m.raw)
	cfg := m.cur
	cfg.Sync.Relay.AccessKeySet = m.cur.Sync.Relay.AccessKey != ""
	cfg.Sync.Relay.AccessKey = ""
	s := State{CacheScope: "default_directory_only", Path: m.path, Config: cfg, Revision: hex.EncodeToString(sum[:]), ApplyError: m.applyError}
	if m.err != nil {
		s.Error = m.err.Error()
	}
	if m.cur.Telemetry.Endpoint != m.started.Telemetry.Endpoint {
		s.RestartRequired = append(s.RestartRequired, "telemetry.endpoint")
	}
	if m.cur.Inbox != m.started.Inbox {
		s.RestartRequired = append(s.RestartRequired, "inbox")
	}
	if m.cur.Sync.DERPMapURL != m.started.Sync.DERPMapURL {
		s.RestartRequired = append(s.RestartRequired, "sync.derp_map_url")
	}
	if managedDERPChanged(m.cur.Sync.Relay, m.started.Sync.Relay) {
		s.RestartRequired = append(s.RestartRequired, "sync.relay.managed_derp")
	}
	if m.cur.History.MaxBytes != m.started.History.MaxBytes {
		s.RestartRequired = append(s.RestartRequired, "history")
	}
	if m.cur.PluginEnabled("builtin.tailcat") != m.started.PluginEnabled("builtin.tailcat") ||
		m.cur.PluginEnabled(builtinsecurity.ID) != m.started.PluginEnabled(builtinsecurity.ID) ||
		m.cur.PluginEnabled(builtinclassify.ID) != m.started.PluginEnabled(builtinclassify.ID) ||
		m.cur.PluginEnabled(builtinpreview.ID) != m.started.PluginEnabled(builtinpreview.ID) ||
		m.cur.PluginEnabled(builtinexport.ID) != m.started.PluginEnabled(builtinexport.ID) {
		s.RestartRequired = append(s.RestartRequired, "plugins")
	}
	if !reflect.DeepEqual(m.cur.processorSettingsKey(), m.started.processorSettingsKey()) {
		s.RestartRequired = append(s.RestartRequired, "plugins.settings")
	}
	if !slices.Equal(m.cur.Plugins.Lua, m.started.Plugins.Lua) || !slices.Equal(m.cur.Plugins.Order, m.started.Plugins.Order) {
		s.RestartRequired = append(s.RestartRequired, "plugins.lua")
	}
	for k := range m.marked {
		if !slices.Contains(s.RestartRequired, k) {
			s.RestartRequired = append(s.RestartRequired, k)
		}
	}
	slices.Sort(s.RestartRequired)
	return s
}

func managedDERPChanged(current, started RelaySync) bool {
	return current.ManagedDERP != started.ManagedDERP ||
		(current.ManagedDERP && (current.URL != started.URL || current.AccessKey != started.AccessKey))
}

// RecordPluginStart accounts for one live enablement in restart reporting.
// Unrelated plugin ordering, other settings and pending disables stay intact.
func (m *Manager) RecordPluginStart(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.cur.Plugins.Order, id) {
		return
	}
	if !slices.Contains(m.started.Plugins.Order, id) {
		m.started.Plugins.Order = append(slices.Clone(m.started.Plugins.Order), id)
	}
	m.started.Plugins.Instances = maps.Clone(m.started.Plugins.Instances)
	if in, ok := m.cur.Plugins.Instances[id]; ok {
		if m.started.Plugins.Instances == nil {
			m.started.Plugins.Instances = make(map[string]Instance)
		}
		m.started.Plugins.Instances[id] = in
	} else {
		delete(m.started.Plugins.Instances, id)
	}
}

// MarkRestart records that a change the host cannot apply live is waiting
// for a restart.
func (m *Manager) MarkRestart(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.marked == nil {
		m.marked = map[string]bool{}
	}
	m.marked[key] = true
}

// Reload re-reads the file now. A bad file leaves the current configuration
// in place and returns the error.
// ErrConflict means that the caller must read the configuration again.
var ErrConflict = errors.New("configuration changed; read it again")

// ErrManagedDERPInUse means a staged or published endpoint needs its settings.
var ErrManagedDERPInUse = errors.New("finish or roll back the DERP endpoint transition before changing its configuration")

// WithCurrentState serializes a runtime change with configuration writes.
func (m *Manager) WithCurrentState(action func(State) error) error {
	m.ioMu.Lock()
	defer m.ioMu.Unlock()
	return action(m.State())
}

func (m *Manager) ApplyFailed(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyError = ""
	if err != nil {
		m.applyError = "saved settings could not be applied"
	}
}

func (m *Manager) Reload() error {
	m.ioMu.Lock()
	defer m.ioMu.Unlock()
	raw, err := os.ReadFile(m.path)
	var c Config
	if err == nil {
		c, err = Parse(raw)
	}
	if err == nil && m.ValidateUpdate != nil {
		err = m.ValidateUpdate(m.Current(), c)
	}
	m.publish(raw, c, err)
	return err
}

// publish calls OnChange without holding the state lock. ioMu serializes writes.
func (m *Manager) publish(raw []byte, c Config, err error) {
	m.mu.Lock()
	old := m.cur
	m.err = err
	if raw != nil {
		m.raw = bytes.Clone(raw)
	}
	if err == nil {
		m.cur = c
	}
	cur := m.cur
	m.mu.Unlock()
	if m.OnChange != nil {
		m.OnChange(old, cur, err)
	}
}

// Replace validates a complete TOML document and atomically replaces the file.
// External editors do not honor ioMu; the watcher imports later external saves.
func (m *Manager) Replace(revision string, raw []byte) (State, error) {
	c, hasRelayKey, err := parseWithMeta(raw)
	if err != nil {
		return State{}, err
	}
	m.ioMu.Lock()
	defer m.ioMu.Unlock()
	unlock, err := configWriteLock(m.path)
	if err != nil {
		return State{}, errors.New("cannot lock configuration file")
	}
	defer unlock()
	if revision != m.State().Revision {
		return State{}, ErrConflict
	}
	disk, err := os.ReadFile(m.path)
	if err != nil {
		return State{}, errors.New("cannot read configuration file")
	}
	m.mu.RLock()
	same := bytes.Equal(disk, m.raw)
	existingRelayURL := m.cur.Sync.Relay.URL
	existingRelayKey := m.cur.Sync.Relay.AccessKey
	m.mu.RUnlock()
	if !same {
		return State{}, ErrConflict
	}
	// Preserve existing secret relay access_key when omitted by callers that
	// round-trip redacted GET /v1/config snapshots (e.g. Desktop settings UI),
	// ONLY when sync.relay.url remained unchanged. Switching relay origins
	// clears an omitted access_key so an old server's key is never sent to
	// the new origin. Explicit `access_key = ""` in TOML also clears it.
	if !hasRelayKey && existingRelayKey != "" && relayURLUnchanged(existingRelayURL, c.Sync.Relay.URL) {
		c.Sync.Relay.AccessKey = existingRelayKey
		var buf bytes.Buffer
		if encErr := toml.NewEncoder(&buf).Encode(c); encErr != nil {
			return State{}, errors.New("cannot encode configuration file")
		}
		raw = buf.Bytes()
	}
	if m.ValidateUpdate != nil {
		if err := m.ValidateUpdate(m.Current(), c); err != nil {
			return State{}, err
		}
	}
	f, err := os.CreateTemp(filepath.Dir(m.path), ".unic-config-*")
	if err != nil {
		return State{}, errors.New("cannot stage configuration file")
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), m.path)
	}
	if err != nil {
		return State{}, errors.New("cannot save configuration file")
	}
	m.publish(raw, c, nil)
	return m.State(), nil
}

// Set updates one dotted key using TOML value syntax and preserves other values.
func Set(c Config, key, value string) ([]byte, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return nil, err
	}
	var fields map[string]any
	if _, err := toml.Decode(buf.String(), &fields); err != nil {
		return nil, err
	}
	var input struct{ Value any }
	if _, err := toml.Decode("value = "+value, &input); err != nil {
		return nil, errors.New("value must use TOML syntax; quote strings")
	}
	// Let the TOML parser handle quoted instance IDs containing dots.
	var probe map[string]any
	md, err := toml.Decode(key+" = true", &probe)
	if err != nil || len(md.Keys()) != 1 {
		return nil, errors.New("unknown configuration key")
	}
	parts := []string(md.Keys()[len(md.Keys())-1])
	if len(parts) == 0 {
		return nil, errors.New("unknown configuration key")
	}
	m := fields
	for _, k := range parts[:len(parts)-1] {
		next, ok := m[k].(map[string]any)
		if !ok {
			if _, exists := m[k]; exists {
				return nil, errors.New("unknown configuration key")
			}
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
	k := parts[len(parts)-1]
	m[k] = input.Value
	buf.Reset()
	if err := toml.NewEncoder(&buf).Encode(fields); err != nil {
		return nil, err
	}
	if _, err := Parse(buf.Bytes()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Watch reloads the file whenever it changes, until ctx is done. It watches
// the directory because editors often save by renaming a temporary file over
// the original, which a watch on the file itself would lose.
func (m *Manager) Watch(ctx context.Context) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	if err := w.Add(filepath.Dir(m.path)); err != nil {
		return err
	}
	var timer *time.Timer
	var fire <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if filepath.Clean(ev.Name) != filepath.Clean(m.path) {
				continue
			}
			if timer == nil {
				timer = time.NewTimer(debounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			}
			fire = timer.C
		case <-fire:
			fire = nil
			_ = m.Reload()
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			m.logf("config: watch: %v", err)
		}
	}
}

func relayURLUnchanged(prevURL, nextURL string) bool {
	return canonicalRelayConfigURL(prevURL) == canonicalRelayConfigURL(nextURL)
}

func canonicalRelayConfigURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if norm, err := relaycrypto.NormalizeRelayOrigin(s); err == nil {
		return norm
	}
	return strings.TrimRight(strings.ToLower(s), "/")
}
