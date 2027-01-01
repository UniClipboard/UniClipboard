package mobile

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/idleheap"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/privateinbox"
	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/tcnet"
	"github.com/uniclipboard/unic/internal/wire"
)

// EventSink receives asynchronous Engine state change notifications.
type EventSink interface {
	OnEvent(eventJSON string)
	OnResyncRequired(reason string)
}

// Engine wraps *engine.Engine behind a gomobile-safe, JSON-typed boundary.
type Engine struct {
	external             mobileExternal
	e                    *engine.Engine
	dataDir              string
	settingsPath         string
	relaySecretPath      string
	cacheDir             string
	files                mobileFileSources
	collectInbox         func() error
	extensionMode        bool
	settingsMu           sync.Mutex
	storedSettings       engine.Settings
	relayURL             string
	relayAccessKey       string
	relayAccessKeyTarget string
	relayAccessKeyBound  bool
	cloudRelay           *mobileCloudRelay
	previewMu            sync.Mutex
	diagnostics          *mobileDiagnostics
	resourceMu           sync.RWMutex
	resourceProvider     HostResourceProvider
	fallbackSamplerMu    sync.Mutex
	fallbackSampler      *procmetrics.Sampler
	fallbackEpoch        uint64

	// Close interrupts snapshots even when a pending replacement holds subMu.
	snapshots CancelToken

	// subMu serializes explicit replacements and shutdown. The forwarding
	// goroutine replaces an exhausted reader without taking the lock its owner
	// holds while waiting for it to exit.
	subMu     sync.Mutex
	sub       atomic.Pointer[engine.Subscription]
	subCancel context.CancelFunc
	subWG     sync.WaitGroup
}

type engineConfigDTO struct {
	Foreground       bool `json:"foreground"`
	external         **config.ExternalAPI
	DataDir          string                      `json:"data_dir"`
	CacheDir         string                      `json:"cache_dir,omitempty"`
	DeviceName       string                      `json:"device_name,omitempty"`
	DeviceInfo       *engineapi.DeviceInfo       `json:"device_info,omitempty"`
	RendezvousURL    string                      `json:"rendezvous_url,omitempty"`
	RelayEnabled     *bool                       `json:"relay_enabled,omitempty"`
	RelayURL         string                      `json:"relay_url,omitempty"`
	RelayAccessKey   string                      `json:"relay_access_key,omitempty"`
	RelayMaxBytes    int64                       `json:"relay_max_bytes,omitempty"`
	HostCapabilities *engineapi.HostCapabilities `json:"host_capabilities,omitempty"`
	ExtensionMode    bool                        `json:"extension_mode,omitempty"`
	DERPMapURL       string                      `json:"derp_map_url,omitempty"`
}

func defaultMobileDeviceOS() engineapi.DeviceOS {
	switch runtime.GOOS {
	case "ios":
		return engineapi.DeviceOS("ios")
	case "android":
		return engineapi.DeviceOS("android")
	default:
		return engineapi.DeviceOS("unknown")
	}
}

func resolveMobileDeviceInfo(in *engineapi.DeviceInfo) engineapi.DeviceInfo {
	out := engineapi.DeviceInfo{
		Kind: engineapi.DeviceKind("unknown"),
		OS:   defaultMobileDeviceOS(),
	}
	if in == nil {
		return out
	}
	if kind := strings.TrimSpace(string(in.Kind)); kind != "" {
		out.Kind = engineapi.DeviceKind(kind)
	}
	if osName := strings.TrimSpace(string(in.OS)); osName != "" {
		out.OS = engineapi.DeviceOS(osName)
	}
	return out
}

var defaultGC sync.Once

// ConfigureRuntimeMemory tunes the Go GC target and soft memory limit for
// memory-constrained host processes such as the iOS Keyboard Extension.
// Non-positive values leave the corresponding runtime setting unchanged.
func ConfigureRuntimeMemory(gcPercent int, memLimitMB int) {
	if gcPercent > 0 {
		// An explicit host policy takes precedence even before Subscribe.
		defaultGC.Do(func() {})
		debug.SetGCPercent(gcPercent)
	}
	if memLimitMB > 0 {
		debug.SetMemoryLimit(int64(memLimitMB) * 1024 * 1024)
	}
}

// FreeOSMemory forces a garbage collection and returns unused memory to the OS.
func FreeOSMemory() {
	debug.FreeOSMemory()
}

func resolveDirPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var tail []string
	cur := abs
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return abs, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

const mobileSettingsFilename = "mobile-settings.json"

func loadSettingsOrDefault(path string, cfg engineConfigDTO) (engine.Settings, error) {
	def := engine.DefaultSettings()
	raw, err := os.ReadFile(path)
	if err == nil {
		if saved, uerr := decodeSavedSettings(raw, def, cfg.external); uerr == nil {
			if saved.DeviceName == "" && strings.TrimSpace(cfg.DeviceName) != "" {
				saved.DeviceName = strings.TrimSpace(cfg.DeviceName)
			}
			if saved.RendezvousURL == "" && strings.TrimSpace(cfg.RendezvousURL) != "" {
				saved.RendezvousURL = strings.TrimSpace(cfg.RendezvousURL)
			}
			applyRelayConfigDefaults(&saved, cfg)
			return saved, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return def, err
	}
	if name := strings.TrimSpace(cfg.DeviceName); name != "" {
		def.DeviceName = name
	}
	if u := strings.TrimSpace(cfg.RendezvousURL); u != "" {
		def.RendezvousURL = u
	}
	applyRelayConfigDefaults(&def, cfg)
	return def, nil
}

func decodeSavedSettings(raw []byte, defaults engine.Settings, external **config.ExternalAPI) (engine.Settings, error) {
	saved := defaults
	if err := json.Unmarshal(raw, &saved); err != nil {
		return engine.Settings{}, err
	}
	var settingsKeys struct {
		External *config.ExternalAPI `json:"external_api"`
		Sync     struct {
			CrossNetworkFileMaxBytes *int64 `json:"cross_network_file_max_bytes"`
		} `json:"sync"`
		Storage struct {
			MaxBytes *int64 `json:"max_bytes"`
		} `json:"storage"`
	}
	if err := json.Unmarshal(raw, &settingsKeys); err != nil {
		return engine.Settings{}, err
	}
	if external != nil {
		*external = settingsKeys.External
	}
	tailcatPolicy, hasTailcatPolicy := saved.BackendPolicies[engineapi.BackendTailcat]
	if settingsKeys.Sync.CrossNetworkFileMaxBytes == nil {
		saved.Sync.CrossNetworkFileMaxBytes = int64(config.LegacyCrossNetworkFileLimit(
			config.Size(saved.Limits.MaxFileBytes), config.Size(saved.Limits.MaxTotalBytes), config.Size(tailcatPolicy.AutoFileMaxBytes),
		))
	}
	if hasTailcatPolicy {
		tailcatPolicy.AutoFileMaxBytes = 0
		saved.BackendPolicies[engineapi.BackendTailcat] = tailcatPolicy
	}
	if settingsKeys.Storage.MaxBytes == nil {
		saved.Storage.MaxBytes = int64(config.LegacyStorageBudget(0, config.Size(saved.FileCache.MaxBytes)))
	}
	if saved.Storage.MaxBytes == 0 {
		saved.Storage.MaxBytes = defaults.Storage.MaxBytes
	}
	saved.Limits = defaults.Limits
	saved.FileCache = defaults.FileCache
	saved.Sync.Relay.MaxBytes = min(saved.Sync.Relay.MaxBytes, wire.HardRelayMaxBytes)
	return saved, nil
}

func applyRelayConfigDefaults(s *engine.Settings, cfg engineConfigDTO) {
	if s.Sync.Relay.URL == "" {
		if u := strings.TrimSpace(cfg.RelayURL); u != "" {
			s.Sync.Relay.URL = u
		}
	}
	if s.Sync.Relay.AccessKey == "" {
		if k := strings.TrimSpace(cfg.RelayAccessKey); k != "" {
			sTarget, sOK := canonicalRelayTarget(s.Sync.Relay.URL)
			cfgTarget, cfgOK := canonicalRelayTarget(cfg.RelayURL)
			if sOK && cfgOK && sTarget == cfgTarget {
				s.Sync.Relay.AccessKey = k
			}
		}
	}
	if s.Sync.Relay.MaxBytes == 0 && cfg.RelayMaxBytes > 0 {
		s.Sync.Relay.MaxBytes = min(cfg.RelayMaxBytes, wire.HardRelayMaxBytes)
	}
	if cfg.RelayEnabled != nil && !s.Sync.Relay.Enabled && s.Sync.Relay.URL != "" {
		s.Sync.Relay.Enabled = *cfg.RelayEnabled
	}
}

type mobileRelaySecretRecord struct {
	Target    *string `json:"target"`
	AccessKey string  `json:"access_key"`
}

func canonicalRelayTarget(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	norm, err := relaycrypto.NormalizeRelayOrigin(trimmed)
	if err != nil {
		return "", false
	}
	return norm, true
}

func loadRelaySecretForTarget(path, expectedURL string) (string, bool, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, false
		}
		return "", false, true
	}
	wantTarget, ok := canonicalRelayTarget(expectedURL)
	if !ok {
		return "", false, true
	}
	var rec mobileRelaySecretRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "", false, true
	}
	if rec.Target == nil {
		return "", false, true
	}
	recTarget, ok := canonicalRelayTarget(*rec.Target)
	if !ok || recTarget != wantTarget {
		return "", false, true
	}
	key := strings.TrimSpace(rec.AccessKey)
	if key == "" {
		return "", false, true
	}
	return key, true, true
}

func saveRelaySecretAtomic(path, targetURL, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	normTarget, ok := canonicalRelayTarget(targetURL)
	if !ok {
		return errors.New("invalid relay secret target")
	}
	raw, err := json.Marshal(mobileRelaySecretRecord{
		Target:    &normTarget,
		AccessKey: key,
	})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mobile-relay-secret-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func saveSettingsAtomic(path string, s any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mobile-settings-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", wrapErr(err)
	}
	return string(b), nil
}

func parseUint64Flexible(raw json.RawMessage) (uint64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, nil
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			return 0, nil
		}
		return strconv.ParseUint(str, 10, 64)
	}
	return strconv.ParseUint(s, 10, 64)
}

// NewEngine creates and initializes an in-process Engine instance without starting networking.
func NewEngine(configJSON string) (*Engine, error) {
	return newEngineWithBackend(configJSON, nil)
}

// NewEngineWithFileResolver additionally resolves durable files selected by the native host.
func NewEngineWithFileResolver(configJSON string, resolver FileDescriptorResolver) (*Engine, error) {
	return newEngineWithHostFiles(configJSON, nil, nil, nil, resolver)
}

func newEngineWithBackend(configJSON string, peer *tailcat.Plugin) (*Engine, error) {
	return newEngineWithOptions(configJSON, peer, nil, nil)
}

func newEngineWithOptions(configJSON string, peer *tailcat.Plugin, cloudHTTP *http.Client, nowFn func() time.Time) (*Engine, error) {
	return newEngineWithHostFiles(configJSON, peer, cloudHTTP, nowFn, nil)
}

func newEngineWithHostFiles(configJSON string, peer *tailcat.Plugin, cloudHTTP *http.Client, nowFn func() time.Time, resolver FileDescriptorResolver) (*Engine, error) {
	var cfg engineConfigDTO
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, wrapErr(errors.New("invalid engine config json"))
	}
	dataDir, err := resolveDirPath(cfg.DataDir)
	if err != nil {
		return nil, wrapErr(err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, wrapErr(err)
	}
	// Resolve again after creation so DataDir/CacheDir never fail openFileCache's symlink guard.
	dataDir, _ = resolveDirPath(dataDir)

	cacheDir := cfg.CacheDir
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(dataDir, "inbox", "file-cache")
	}
	if strings.TrimSpace(cacheDir) != "" {
		if resolved, rerr := resolveDirPath(cacheDir); rerr == nil {
			cacheDir = resolved
		}
	}

	settingsPath := filepath.Join(dataDir, mobileSettingsFilename)
	relaySecretPath := filepath.Join(dataDir, "mobile-relay-secret")
	var external *config.ExternalAPI
	cfg.external = &external
	storedSettings, err := loadSettingsOrDefault(settingsPath, cfg)
	if err != nil {
		return nil, wrapErr(err)
	}
	loadedSettings := storedSettings
	inlineKey := strings.TrimSpace(storedSettings.Sync.Relay.AccessKey)
	storedSettings.Sync.Relay.AccessKey = ""

	var manualKey string
	var manualKeyTarget string
	var manualKeyBound bool
	persistedKey, proven, secretFilePresent := loadRelaySecretForTarget(relaySecretPath, storedSettings.Sync.Relay.URL)
	if proven {
		manualKey = persistedKey
		manualKeyTarget, manualKeyBound = canonicalRelayTarget(storedSettings.Sync.Relay.URL)
	} else if inlineKey != "" {
		if normTarget, ok := canonicalRelayTarget(storedSettings.Sync.Relay.URL); ok {
			manualKey = inlineKey
			manualKeyTarget = normTarget
			manualKeyBound = true
		}
	}
	storedSettings.Sync.Relay.HasAccessKey = manualKey != "" && manualKeyBound

	caps := engineapi.HostCapabilities{
		Observe: engineapi.AbilityUnavailable,
		Apply:   engineapi.AbilityUnavailable,
	}
	if cfg.HostCapabilities != nil {
		caps = clipboardCapabilities(*cfg.HostCapabilities)
	}

	if peer == nil {
		if _, err := tcnet.ValidateDERPMapURL(cfg.DERPMapURL); err != nil {
			return nil, wrapErr(err)
		}
		peer = tailcat.NewWithOptions(tcnet.Options{DERPMapURL: cfg.DERPMapURL})
	}

	classifier, err := builtinclassify.New(nil, nil)
	if err != nil {
		return nil, wrapErr(err)
	}
	plugins := []engineapi.PluginInstance{
		{Plugin: peer, Builtin: true},
		{Plugin: classifier},
	}
	if !cfg.ExtensionMode {
		previewer, err := builtinpreview.New(builtinpreview.Settings{})
		if err != nil {
			return nil, wrapErr(err)
		}
		plugins = append(plugins, engineapi.PluginInstance{Plugin: previewer, Builtin: true})
	}

	m := &Engine{
		dataDir:              dataDir,
		settingsPath:         settingsPath,
		relaySecretPath:      relaySecretPath,
		cacheDir:             cacheDir,
		files:                mobileFileSources{inbox: filepath.Join(dataDir, "received"), resolver: resolver},
		extensionMode:        cfg.ExtensionMode,
		storedSettings:       storedSettings,
		relayURL:             storedSettings.Sync.Relay.URL,
		relayAccessKey:       manualKey,
		relayAccessKeyTarget: manualKeyTarget,
		relayAccessKeyBound:  manualKeyBound,
		fallbackSampler:      procmetrics.NewSampler(),
	}
	m.cloudRelay = newMobileCloudRelay(m, dataDir, cloudHTTP, nowFn)
	_, _, _ = m.cloudRelay.mgr.Reload()
	needStartupSave := loadedSettings.Sync.Relay.HasAccessKey != storedSettings.Sync.Relay.HasAccessKey
	if m.cloudRelay.shouldDisableOfficialRelay(m.storedSettings, m.relayAccessKey) {
		m.storedSettings.Sync.Relay.Enabled = false
		needStartupSave = true
	}
	m.cloudRelay.setStoredConfig(m.storedSettings, m.relayAccessKey, m.relayAccessKeyTarget, m.relayAccessKeyBound)
	guardedSettings := m.cloudRelay.applyRelayGuard(m.storedSettings, m.relayAccessKey)

	diagnostics := newMobileDiagnostics(dataDir)
	peer.Observe(diagnostics.controller)
	opts := engine.Options{
		DataDir:  dataDir,
		CacheDir: cacheDir,
		// An extension can race the previous owner's settings update.
		// Defer reclamation until its snapshot has passed the ownership check.
		DeferFileCleanup: cfg.ExtensionMode,
		Settings:         guardedSettings,
		LocalDeviceInfo:  resolveMobileDeviceInfo(cfg.DeviceInfo),
		HostCapabilities: caps,
		Logger:           diagnostics.controller.Logger(),
		Diagnostics:      diagnostics.controller.Record,
		ProductEvents:    diagnostics.controller.ProductEvent,
		Tracer:           diagnostics.controller,
		Plugins:          plugins,
		RelayAuth:        m.cloudRelay,
	}
	m.external.cfg = external
	m.external.foreground = cfg.Foreground
	m.files.configure(&opts, cfg.ExtensionMode)

	ctx := context.Background()
	if !cfg.ExtensionMode {
		ctx = privateinbox.With(ctx, m.files.inbox, mobileReceivedRef, &m.collectInbox)
	}
	eng, err := engine.New(ctx, opts)
	if err != nil {
		diagnostics.close(context.Background())
		return nil, wrapErr(err)
	}
	diagnostics.controller.SetSyncCollector(peer.Collect)
	m.e = eng
	m.diagnostics = diagnostics
	if !cfg.ExtensionMode {
		_ = pruneExports(filepath.Join(cacheDir, "exports"), true)
	}
	// Only the profile owner may repair a mismatched pair. The previous owner
	// can finish replacing both files between our first read and engine.New.
	if cfg.ExtensionMode || needStartupSave || (secretFilePresent && !proven) || (external != nil && external.Enabled) {
		var currentExternal *config.ExternalAPI
		cfg.external = &currentExternal
		current, readErr := loadSettingsOrDefault(settingsPath, cfg)
		key, valid, present := loadRelaySecretForTarget(relaySecretPath, current.Sync.Relay.URL)
		if readErr != nil || !reflect.DeepEqual(currentExternal, external) || !reflect.DeepEqual(current, loadedSettings) ||
			key != persistedKey || valid != proven || present != secretFilePresent {
			_ = m.Close(nil)
			return nil, wrapErr(errTargetBusy)
		}
		if present && !valid {
			_ = saveRelaySecretAtomic(relaySecretPath, "", "")
		}
		if needStartupSave {
			_ = m.saveProfile(m.redactedStoredSettingsLocked())
		}
	}
	diagnostics.controller.SetResourceCollector(m.collectResources)
	return m, nil
}

// Start brings up local services and networking (if runtime state is active).
func (m *Engine) Start(token *CancelToken) error {
	x := &m.external
	x.mu.Lock()
	defer x.mu.Unlock()
	ctx, cancel := withToken(token)
	defer cancel()
	if err := m.e.Start(ctx); err != nil {
		return wrapErr(err)
	}
	if m.cloudRelay != nil {
		m.cloudRelay.start()
	}
	if m.extensionMode {
		m.diagnostics.controller.EnableProduct("mobile")
	} else {
		m.diagnostics.controller.StartProduct("mobile")
	}
	if !x.started {
		x.started = true
		if x.host != nil {
			m.applyExternal()
		}
	}
	return nil
}

// Stop shuts down networking and waits for active sessions to exit.
func (m *Engine) Stop(token *CancelToken) error {
	m.stopExternal(false)
	if m.cloudRelay != nil {
		m.cloudRelay.stop()
	}
	ctx, cancel := withToken(token)
	defer cancel()
	return wrapErr(m.e.Stop(ctx))
}

func (m *Engine) stopSubscriptionLocked() {
	sub := m.sub.Swap(nil)
	if m.subCancel != nil {
		m.subCancel()
		m.subCancel = nil
	}
	if sub != nil {
		_ = sub.Close()
	}
	m.subWG.Wait()
}

// Close stops event subscriptions, shuts down Engine, and releases all storage locks.
func (m *Engine) Close(token *CancelToken) error {
	// Explicit subscription preparation holds subMu, and an in-flight
	// recovery may own the Engine publication lock. Cancel before either drain.
	m.snapshots.Cancel()
	m.subMu.Lock()
	defer m.subMu.Unlock()
	m.stopExternal(true)
	m.stopSubscriptionLocked()
	if m.cloudRelay != nil {
		m.cloudRelay.stop()
	}
	ctx, cancel := withToken(token)
	defer cancel()
	err := m.e.Close(ctx)
	m.diagnostics.close(ctx)
	return wrapErr(err)
}

// SetRuntimeState sets Engine runtime networking permission ("active" or "suspended").
func (m *Engine) SetRuntimeState(state string) error {
	return wrapErr(m.e.SetRuntimeState(context.Background(), engineapi.RuntimeState(state)))
}

// NotifyNetworkChanged asks the network backend to re-evaluate interfaces and reset backoff.
func (m *Engine) NotifyNetworkChanged() error {
	if m.cloudRelay != nil {
		m.cloudRelay.notify()
	}
	return wrapErr(m.e.NotifyNetworkChanged(context.Background()))
}

// RefreshRelay requests a mailbox scan and wakes a disconnected Relay stream.
func (m *Engine) RefreshRelay() error {
	return wrapErr(m.e.RefreshRelay(context.Background()))
}

// UpdateHostCapabilities updates platform clipboard read/write capabilities.
func (m *Engine) UpdateHostCapabilities(capsJSON string) error {
	var caps struct {
		engineapi.HostCapabilities
		Foreground bool `json:"foreground"`
	}
	if err := json.Unmarshal([]byte(capsJSON), &caps); err != nil {
		return wrapErr(errors.New("invalid capabilities json"))
	}
	m.setForeground(caps.Foreground)
	return wrapErr(m.e.UpdateHostCapabilities(context.Background(), clipboardCapabilities(caps.HostCapabilities)))
}

func (m *Engine) effectiveManualKeyForLocked(relayURL string) (string, bool) {
	k := strings.TrimSpace(m.relayAccessKey)
	if k == "" || !m.relayAccessKeyBound {
		return "", false
	}
	target, ok := canonicalRelayTarget(relayURL)
	if !ok || target != m.relayAccessKeyTarget {
		return "", false
	}
	return k, true
}

func (m *Engine) redactedStoredSettingsLocked() engine.Settings {
	out := m.storedSettings
	out.Sync.Relay.AccessKey = ""
	_, hasKey := m.effectiveManualKeyForLocked(out.Sync.Relay.URL)
	out.Sync.Relay.HasAccessKey = hasKey
	return out
}

func (m *Engine) projectSettingsState(st engine.SettingsState) engine.SettingsState {
	m.settingsMu.Lock()
	relay := m.storedSettings.Sync.Relay
	relay.AccessKey = ""
	_, hasKey := m.effectiveManualKeyForLocked(relay.URL)
	relay.HasAccessKey = hasKey
	m.settingsMu.Unlock()
	st.Value.Sync.Relay = relay
	return st
}

func (m *Engine) projectState(st engine.State) engine.State {
	st.Settings = m.projectSettingsState(st.Settings)
	return st
}

// GetState returns the current secret-free State snapshot as JSON.
func (m *Engine) GetState() (string, error) {
	st, err := m.e.GetState(m.snapshots.context())
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(m.projectState(st))
}

// GetCapabilities returns the declared, core, and effective capabilities as JSON.
func (m *Engine) GetCapabilities() (string, error) {
	caps, err := m.e.GetCapabilities(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(caps)
}

type updateSettingsDTO struct {
	ExpectedRevision json.RawMessage `json:"expected_revision"`
	Value            engine.Settings `json:"value"`
	// RelayAccessKey is write-only: nil preserves existing key, "" clears it, non-empty updates it.
	RelayAccessKey *string `json:"relay_access_key,omitempty"`
}

func normalizedRelayTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if norm, err := relaycrypto.NormalizeRelayOrigin(trimmed); err == nil {
		return norm
	}
	return trimmed
}

func (m *Engine) rollbackSettingsLocked(currentRev uint64, prevStored engine.Settings, prevManualKey, prevManualTarget string, prevManualBound bool) {
	prevGuarded := prevStored
	if m.cloudRelay != nil {
		m.cloudRelay.setStoredConfig(prevStored, prevManualKey, prevManualTarget, prevManualBound)
		prevGuarded = m.cloudRelay.applyRelayGuard(prevStored, prevManualKey)
	} else {
		prevGuarded.Sync.Relay.AccessKey = prevManualKey
	}
	_, _ = m.e.UpdateSettings(context.Background(), engine.UpdateSettingsRequest{
		ExpectedRevision: currentRev,
		Value:            prevGuarded,
	})
}

// UpdateSettings validates, updates, and persists Engine settings.
func (m *Engine) UpdateSettings(reqJSON string) (string, error) {
	m.settingsMu.Lock()
	prevStored := m.storedSettings
	// Older bridge clients omit these new fields. Preserve the active values
	// while accepting explicit zero for the cross-network limit.
	req := updateSettingsDTO{Value: engine.Settings{
		Sync: engineapi.SyncSettings{
			CrossNetworkFileMaxBytes: prevStored.Sync.CrossNetworkFileMaxBytes,
			LanDirect:                prevStored.Sync.LanDirect,
			TransportPolicy:          prevStored.Sync.TransportPolicy,
		},
		Storage: prevStored.Storage,
	}}
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		m.settingsMu.Unlock()
		return "", wrapErr(errors.New("invalid update settings json"))
	}
	rev, err := parseUint64Flexible(req.ExpectedRevision)
	if err != nil {
		m.settingsMu.Unlock()
		return "", wrapErr(errors.New("invalid expected_revision"))
	}

	prevManualTarget := m.relayAccessKeyTarget
	prevManualKey, prevManualBound := m.effectiveManualKeyForLocked(prevStored.Sync.Relay.URL)
	prevTarget := normalizedRelayTarget(prevStored.Sync.Relay.URL)
	nextTarget := normalizedRelayTarget(req.Value.Sync.Relay.URL)
	urlChanged := prevTarget != nextTarget

	var nextManualKey string
	switch {
	case req.RelayAccessKey != nil:
		nextManualKey = strings.TrimSpace(*req.RelayAccessKey)
	case strings.TrimSpace(req.Value.Sync.Relay.AccessKey) != "":
		nextManualKey = strings.TrimSpace(req.Value.Sync.Relay.AccessKey)
	case urlChanged:
		// Clear old manual credential before the new relay URL can issue requests.
		nextManualKey = ""
	default:
		nextManualKey = prevManualKey
	}
	nextManualTarget, nextValidTarget := canonicalRelayTarget(req.Value.Sync.Relay.URL)
	nextManualBound := nextManualKey != "" && nextValidTarget

	nextStored := req.Value
	nextStored.Sync.Relay.URL = strings.TrimSpace(nextStored.Sync.Relay.URL)
	nextStored.Sync.Relay.AccessKey = ""
	nextStored.Sync.Relay.HasAccessKey = nextManualBound

	if m.cloudRelay != nil && m.cloudRelay.shouldDisableOfficialRelay(nextStored, nextManualKey) {
		nextStored.Sync.Relay.Enabled = false
	}

	guarded := nextStored
	if m.cloudRelay != nil {
		guarded = m.cloudRelay.applyRelayGuard(nextStored, nextManualKey)
		// Publish updated target/key decision to RelayAuth before Engine reconciles
		// control-plane and SSE loops inside m.e.UpdateSettings.
		m.cloudRelay.setStoredConfig(nextStored, nextManualKey, nextManualTarget, nextManualBound)
	} else {
		guarded.Sync.Relay.AccessKey = nextManualKey
	}

	st, err := m.e.UpdateSettings(context.Background(), engine.UpdateSettingsRequest{
		ExpectedRevision: rev,
		Value:            guarded,
	})
	if err != nil {
		if m.cloudRelay != nil {
			m.cloudRelay.setStoredConfig(prevStored, prevManualKey, prevManualTarget, prevManualBound)
			_ = m.cloudRelay.applyRelayGuard(prevStored, prevManualKey)
		}
		m.settingsMu.Unlock()
		return "", wrapErr(err)
	}

	storedSnapshot := st.Value
	storedSnapshot.Sync.Relay = nextStored.Sync.Relay
	storedSnapshot.Sync.Relay.AccessKey = ""
	storedSnapshot.Sync.Relay.HasAccessKey = nextManualBound

	needSecretSave := req.RelayAccessKey != nil || nextManualKey != prevManualKey || (nextManualBound && prevManualTarget != nextManualTarget)
	if needSecretSave {
		if kerr := saveRelaySecretAtomic(m.relaySecretPath, nextStored.Sync.Relay.URL, nextManualKey); kerr != nil {
			m.rollbackSettingsLocked(st.Revision, prevStored, prevManualKey, prevManualTarget, prevManualBound)
			m.settingsMu.Unlock()
			return "", wrapErr(kerr)
		}
	}
	if serr := m.saveProfile(storedSnapshot); serr != nil {
		if needSecretSave {
			_ = saveRelaySecretAtomic(m.relaySecretPath, prevStored.Sync.Relay.URL, prevManualKey)
		}
		m.rollbackSettingsLocked(st.Revision, prevStored, prevManualKey, prevManualTarget, prevManualBound)
		m.settingsMu.Unlock()
		return "", wrapErr(serr)
	}

	m.storedSettings = storedSnapshot
	m.relayURL = storedSnapshot.Sync.Relay.URL
	m.relayAccessKey = nextManualKey
	m.relayAccessKeyTarget = nextManualTarget
	m.relayAccessKeyBound = nextManualBound
	if m.cloudRelay != nil {
		m.cloudRelay.setStoredConfig(m.storedSettings, m.relayAccessKey, m.relayAccessKeyTarget, m.relayAccessKeyBound)
	}

	projected := st
	projected.Value = m.redactedStoredSettingsLocked()
	m.settingsMu.Unlock()

	if m.cloudRelay != nil {
		m.cloudRelay.notify()
	}
	m.e.NotifyRelayAuthChanged()
	return marshalJSON(projected)
}

// ActiveSendCount returns the number of in-flight send operations so native
// iOS/Android hosts can grant a short background drain window before suspending.
func (m *Engine) ActiveSendCount() int {
	ops, err := m.e.ListOperations(context.Background())
	if err != nil {
		return 0
	}
	n := 0
	for _, op := range ops {
		if op.Kind == engineapi.OperationSend && !op.Done() {
			n++
		}
	}
	return n
}

// HasActiveSends reports whether any send operation is currently in flight.
func (m *Engine) HasActiveSends() bool { return m.ActiveSendCount() > 0 }

// Subscribe registers an EventSink and returns the initial State snapshot as JSON.
func (m *Engine) Subscribe(sink EventSink) (string, error) {
	return m.subscribe(sink, nil)
}

func (m *Engine) subscribe(sink EventSink, host HostSink) (string, error) {
	// Prepare the new snapshot before retiring the current reader. A failed
	// explicit replacement must not cancel an in-progress recovery.
	m.subMu.Lock()
	defer m.subMu.Unlock()
	sub, err := m.e.SubscribeEvents(m.snapshots.context())
	if err != nil {
		return "", wrapErr(err)
	}
	snap := m.projectState(sub.Snapshot())
	snapJSON, jerr := marshalJSON(snap)
	if jerr != nil {
		_ = sub.Close()
		return "", jerr
	}
	// Drain any in-flight callback before taking the listener lock. It may
	// itself be querying the listener.
	m.stopSubscriptionLocked()
	x := &m.external
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.host != nil || host != nil {
		x.host = host
		if x.started {
			m.applyExternal()
		}
	}
	ctx, cancel := context.WithCancel(m.snapshots.context())
	m.sub.Store(sub)
	m.subCancel = cancel
	m.subWG.Add(1)

	go m.forwardEvents(ctx, cancel, sub, sink, host)
	return snapJSON, nil
}

func (m *Engine) forwardEvents(ctx context.Context, cancel context.CancelFunc, sub *engine.Subscription, sink EventSink, host HostSink) {
	defer m.subWG.Done()
	defer cancel()
	var activity idleheap.Activity
	if !m.extensionMode {
		defaultGC.Do(idleheap.ConfigureGC)
		activity = make(idleheap.Activity, 1)
		m.subWG.Go(func() {
			activity.Run(ctx, retainedHeapBytes, m.canReleaseHeap, nil)
		})
	}
	for {
		ev, err := sub.Next(ctx)
		if err != nil {
			ee, ok := errors.AsType[*engine.Error](err)
			if !ok || ee.Code != engineapi.CodeResyncRequired {
				return
			}
			if host == nil {
				if sink != nil {
					sink.OnResyncRequired("events_overflow")
				}
				return
			}
			sub = m.resumeHostEvents(ctx, sub)
			if sub == nil {
				return
			}
			host.OnResyncRequired("events_overflow")
			continue
		}
		activity.Note(ev.Kind)
		if ev.Kind == engineapi.EventReceived && m.external.active.Load() != nil {
			m.publishReceived(ctx, ev.Objects)
		}
		if sink != nil {
			if b, merr := json.Marshal(ev); merr == nil {
				sink.OnEvent(string(b))
			}
		}
	}
}

// Only the shared host reader retries. There is no background retry task or
// steady-state timer. SubscribeEvents captures a fresh snapshot, so notify
// consumers only after registration succeeds and subsequent events are queued.
func (m *Engine) resumeHostEvents(ctx context.Context, old *engine.Subscription) *engine.Subscription {
	for delay := 100 * time.Millisecond; ctx.Err() == nil; delay = min(2*delay, 5*time.Second) {
		next, err := m.e.SubscribeEvents(ctx)
		if err != nil {
			if ee, ok := errors.AsType[*engine.Error](err); ok && ee.Code == engineapi.CodeClosed {
				return nil
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
				continue
			}
		}
		if !m.sub.CompareAndSwap(old, next) {
			_ = next.Close()
			return nil
		}
		if a := m.external.active.Load(); a != nil {
			a.service.Resync()
		}
		return next
	}
	return nil
}

// ---- Content & Streaming ----

// ImportText imports UTF-8 plain text (and optional HTML) into Engine and returns a ContentHandle JSON.
func (m *Engine) ImportText(text string, html string, obsKey string) (string, error) {
	var reps []engineapi.RepresentationInput
	if text != "" {
		b := []byte(text)
		reps = append(reps, engineapi.RepresentationInput{
			MIME:   engine.MimeText,
			Size:   int64(len(b)),
			Reader: bytes.NewReader(b),
		})
	}
	if html != "" {
		b := []byte(html)
		reps = append(reps, engineapi.RepresentationInput{
			MIME:   engine.MimeHTML,
			Size:   int64(len(b)),
			Reader: bytes.NewReader(b),
		})
	}
	h, err := m.e.ImportContent(context.Background(), engineapi.ContentInput{
		ObservationKey:  obsKey,
		Representations: reps,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	m.trackExternal(h)
	return marshalJSON(h)
}

// ImportBytes imports either a representation (when fileName is empty) or an owned file (when fileName is non-empty).
func (m *Engine) ImportBytes(mime string, fileName string, data []byte) (string, error) {
	in := engineapi.ContentInput{}
	if strings.TrimSpace(fileName) == "" {
		in.Representations = []engineapi.RepresentationInput{{
			MIME:   mime,
			Size:   int64(len(data)),
			Reader: bytes.NewReader(data),
		}}
	} else {
		in.Files = []engineapi.FileInput{{
			Name:   fileName,
			MIME:   mime,
			Size:   int64(len(data)),
			Reader: bytes.NewReader(data),
		}}
	}
	h, err := m.e.ImportContent(context.Background(), in)
	if err != nil {
		return "", wrapErr(err)
	}
	m.trackExternal(h)
	return marshalJSON(h)
}

// ImportFileSource imports a file from a host FileOpener, copying into Engine storage or keeping by reference.
func (m *Engine) ImportFileSource(displayName string, mime string, copyIntoEngine bool, opener FileOpener) (string, error) {
	if opener == nil {
		return "", wrapErr(errors.New("file opener is nil"))
	}
	fi := engineapi.FileInput{
		Name: displayName,
		MIME: mime,
		Size: opener.Size(),
	}
	var opened io.ReadCloser
	if copyIntoEngine {
		stream, err := opener.Open()
		if err != nil {
			return "", wrapErr(err)
		}
		opened = &bridgedStreamReader{stream: stream}
		defer func() { _ = opened.Close() }()
		fi.Reader = opened
	} else {
		fi.Source = &bridgedFileSource{opener: opener}
	}
	h, err := m.e.ImportContent(context.Background(), engineapi.ContentInput{
		Files: []engineapi.FileInput{fi},
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(h)
}

// RetainContent creates a new lease for live content ID.
func (m *Engine) RetainContent(contentID string) (string, error) {
	h, err := m.e.RetainContent(context.Background(), engineapi.ContentID(contentID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(h)
}

// RetainHistoryContent opens a persisted history item for reading and returns a ContentHandle JSON.
func (m *Engine) RetainHistoryContent(historyID string) (string, error) {
	h, err := m.e.RetainHistoryContent(context.Background(), engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(h)
}

// RetainHistoryForSend opens a persisted history item for explicit resending while enforcing processor sync policies.
func (m *Engine) RetainHistoryForSend(historyID string) (string, error) {
	h, err := m.e.RetainHistoryForSend(context.Background(), engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(h)
}

// OpenPart opens a leased part for chunked streaming.
func (m *Engine) OpenPart(leaseID string, partID string) (*ContentStream, error) {
	r, err := m.e.ReadContent(context.Background(), engineapi.LeaseID(leaseID), engineapi.PartID(partID))
	if err != nil {
		return nil, wrapErr(err)
	}
	return &ContentStream{reader: r}, nil
}

// ExportPartToFile streams a leased part directly into destPath.
func (m *Engine) ExportPartToFile(leaseID string, partID string, destPath string) (int64, error) {
	st, err := m.OpenPart(leaseID, partID)
	if err != nil {
		return 0, err
	}
	return st.WriteToFile(destPath)
}

// ReadLeasedText reads bounded UTF-8 text from an already-leased part without releasing the caller's lease.
func (m *Engine) ReadLeasedText(leaseID string, partID string, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		maxBytes = 2 << 20
	}
	if maxBytes > 16<<20 {
		maxBytes = 16 << 20
	}
	rd, err := m.e.ReadContent(context.Background(), engineapi.LeaseID(leaseID), engineapi.PartID(partID))
	if err != nil {
		return "", wrapErr(err)
	}
	text, trunc, readErr := readBoundedUTF8(rd, maxBytes)
	_ = rd.Close()
	if readErr != nil {
		return "", wrapErr(readErr)
	}
	return marshalJSON(textPreviewDTO{
		Text:      text,
		Truncated: trunc,
	})
}

type textPreviewDTO struct {
	Text      string `json:"text"`
	HTML      string `json:"html,omitempty"`
	Truncated bool   `json:"truncated"`
}

func readBoundedUTF8(r io.Reader, maxBytes int) (string, bool, error) {
	if maxBytes <= 0 {
		maxBytes = 8192
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(maxBytes)+1))
	if err != nil {
		return "", false, err
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
		for len(data) > 0 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
	}
	return string(data), truncated, nil
}

// ReadHistoryTextPreview reads bounded text/plain and optional text/html previews and immediately releases its lease.
func (m *Engine) ReadHistoryTextPreview(historyID string, maxBytes int) (string, error) {
	h, err := m.e.RetainHistoryContent(context.Background(), engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(context.Background(), h.LeaseID) }()

	out := textPreviewDTO{}
	for _, p := range h.Content.Parts {
		if p.Kind != engineapi.PartRepresentation {
			continue
		}
		if p.MIME != engine.MimeText && p.MIME != engine.MimeHTML {
			continue
		}
		rd, rerr := m.e.ReadContent(context.Background(), h.LeaseID, p.ID)
		if rerr != nil {
			return "", wrapErr(rerr)
		}
		text, trunc, readErr := readBoundedUTF8(rd, maxBytes)
		_ = rd.Close()
		if readErr != nil {
			return "", wrapErr(readErr)
		}
		if p.MIME == engine.MimeText {
			out.Text = text
			out.Truncated = out.Truncated || trunc
		} else if p.MIME == engine.MimeHTML {
			out.HTML = text
		}
	}
	return marshalJSON(out)
}

// ReadHistoryFullText reads on-demand full UTF-8 text (bounded by maxBytes, default 2 MiB, max 16 MiB) and immediately releases its lease.
func (m *Engine) ReadHistoryFullText(historyID string, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		maxBytes = 2 << 20
	}
	if maxBytes > 16<<20 {
		maxBytes = 16 << 20
	}
	return m.ReadHistoryTextPreview(historyID, maxBytes)
}

// ExportHistoryPartToFile exports the first matching part of a history record (by MIME prefix or exact MIME) to destPath and releases its lease.
func (m *Engine) ExportHistoryPartToFile(historyID string, mimePrefix string, destPath string) (string, error) {
	h, err := m.e.RetainHistoryContent(context.Background(), engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(context.Background(), h.LeaseID) }()

	var chosen *engineapi.PartDescriptor
	for i := range h.Content.Parts {
		p := &h.Content.Parts[i]
		if mimePrefix == "" || strings.HasPrefix(p.MIME, mimePrefix) || (mimePrefix == "file" && p.Kind == engineapi.PartFile) {
			chosen = p
			break
		}
	}
	if chosen == nil {
		return "", wrapErr(errors.New("matching part not found"))
	}
	rd, rerr := m.e.ReadContent(context.Background(), h.LeaseID, chosen.ID)
	if rerr != nil {
		return "", wrapErr(rerr)
	}
	cs := &ContentStream{reader: rd}
	written, werr := cs.WriteToFile(destPath)
	if werr != nil {
		return "", werr
	}
	return marshalJSON(map[string]any{
		"part":          chosen,
		"bytes_written": written,
		"path":          destPath,
	})
}

// ReleaseContent releases a LeaseID idempotently.
func (m *Engine) ReleaseContent(leaseID string) error {
	if a := m.external.active.Load(); a != nil {
		a.leases.Delete(engineapi.LeaseID(leaseID))
	}
	return wrapErr(m.e.ReleaseContent(context.Background(), engineapi.LeaseID(leaseID)))
}

// ---- Submission & History ----

type commitReqDTO struct {
	CancelOnContext bool                 `json:"cancel_on_context"`
	RequestID       engineapi.RequestID  `json:"request_id"`
	LeaseID         engineapi.LeaseID    `json:"lease_id"`
	BackendIDs      []engineapi.PluginID `json:"backend_ids,omitempty"`
	DeviceIDs       []engineapi.DeviceID `json:"device_ids,omitempty"`
	LocalOnly       bool                 `json:"local_only,omitempty"`
}

// CommitContent commits leased content through the pipeline and optionally syncs it.
func (m *Engine) CommitContent(token *CancelToken, reqJSON string) (string, error) {
	var dto commitReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid commit request json"))
	}
	ctx, cancel := withSubmissionToken(token, dto.CancelOnContext)
	defer cancel()
	var endTrace func(engineapi.DiagnosticResult, engineapi.Code)
	if _, existsErr := m.e.GetSubmission(ctx, dto.RequestID); existsErr != nil {
		ctx, endTrace = m.diagnostics.controller.StartSubmission(ctx)
	}
	res, err := m.e.CommitContent(ctx, engineapi.CommitRequest{
		CancelOnContext: dto.CancelOnContext,
		RequestID:       dto.RequestID,
		LeaseID:         dto.LeaseID,
		BackendIDs:      dto.BackendIDs,
		DeviceIDs:       dto.DeviceIDs,
		LocalOnly:       dto.LocalOnly,
	})
	if endTrace != nil {
		endTrace(traceOutcome(err))
	}
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(res)
}

// CommitAutomaticText submits a host capture under automatic synchronization policy.
func (m *Engine) CommitAutomaticText(token *CancelToken, reqJSON string) (string, error) {
	var dto struct {
		RequestID engineapi.RequestID `json:"request_id"`
		Text      string              `json:"text"`
	}
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid automatic text request json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	res, err := m.e.CommitAutomaticText(ctx, engineapi.AutomaticTextRequest{
		RequestID: dto.RequestID,
		Text:      dto.Text,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(res)
}

type resendHistoryReqDTO struct {
	SendIntent      string               `json:"send_intent,omitempty"`
	CancelOnContext bool                 `json:"cancel_on_context"`
	RequestID       engineapi.RequestID  `json:"request_id"`
	HistoryID       engineapi.HistoryID  `json:"history_id"`
	BackendIDs      []engineapi.PluginID `json:"backend_ids,omitempty"`
	DeviceIDs       []engineapi.DeviceID `json:"device_ids,omitempty"`
}

// History sends must opt in to each manual intent. New protocol values
// do not automatically become valid mobile requests.
func validHistorySendIntent(intent string) bool {
	switch intent {
	case "", clip.SendIntentExplicit, clip.SendIntentShare:
		return true
	default:
		return false
	}
}

// ResendHistoryItem sends the stored record to explicitly selected devices.
func (m *Engine) ResendHistoryItem(token *CancelToken, reqJSON string) (string, error) {
	var dto resendHistoryReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid resend history request json"))
	}
	if !validHistorySendIntent(dto.SendIntent) {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "invalid history send intent"})
	}
	ctx, cancel := withSubmissionToken(token, dto.CancelOnContext)
	defer cancel()
	var endTrace func(engineapi.DiagnosticResult, engineapi.Code)
	if _, existsErr := m.e.GetSubmission(ctx, dto.RequestID); existsErr != nil {
		ctx, endTrace = m.diagnostics.controller.StartSubmission(ctx)
	}
	if dto.SendIntent == clip.SendIntentShare {
		ctx = clip.WithSystemShare(ctx)
	}
	started := time.Now()
	res, err := m.e.SendHistory(ctx, engineapi.SendHistoryRequest{
		CancelOnContext: dto.CancelOnContext,
		RequestID:       dto.RequestID,
		HistoryID:       dto.HistoryID,
		BackendIDs:      dto.BackendIDs,
		DeviceIDs:       dto.DeviceIDs,
	})
	if endTrace != nil {
		endTrace(traceOutcome(err))
	}
	if m.extensionMode && endTrace != nil && (err != nil || res.SyncDisposition != engineapi.SyncQueued) {
		// No peer worker exists for a rejected submission. Never log request or device IDs.
		result, code := traceOutcome(err)
		if err == nil {
			result = engineapi.DiagnosticResult(res.SyncDisposition)
			if res.SyncError != nil {
				code = res.SyncError.Code
			}
		}
		m.diagnostics.controller.Logger().InfoContext(ctx, "sync.peer_send",
			"stage", "submission", "backend", "none", "content_kind", "unknown",
			"duration_ms", strconv.FormatInt(time.Since(started).Milliseconds(), 10),
			"result", string(result), "code", string(code))
	}
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(res)
}

// GetSubmission returns the retained submission result for a RequestID.
func (m *Engine) GetSubmission(requestID string) (string, error) {
	res, err := m.e.GetSubmission(context.Background(), engineapi.RequestID(requestID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(res)
}

type historyFilterDTO struct {
	Kinds           []engineapi.HistoryKind       `json:"kinds,omitempty"`
	Tags            []string                      `json:"tags,omitempty"`
	OriginKinds     []engineapi.HistoryOriginKind `json:"origin_kinds,omitempty"`
	DeviceID        engineapi.DeviceID            `json:"device_id,omitempty"`
	CreatedFromMs   int64                         `json:"created_from_ms,omitempty"`
	CreatedBeforeMs int64                         `json:"created_before_ms,omitempty"`
}

type listHistoryReqDTO struct {
	Limit  int              `json:"limit,omitempty"`
	Cursor string           `json:"cursor,omitempty"`
	Filter historyFilterDTO `json:"filter,omitempty"`
}

// ListHistory queries persisted local history with paging and filters.
func (m *Engine) ListHistory(reqJSON string) (string, error) {
	var dto listHistoryReqDTO
	if strings.TrimSpace(reqJSON) != "" {
		if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
			return "", wrapErr(errors.New("invalid list history json"))
		}
	}
	page, err := m.e.ListHistory(context.Background(), engineapi.ListHistoryRequest{
		Limit:  dto.Limit,
		Cursor: dto.Cursor,
		Filter: engineapi.HistoryFilter{
			Kinds:           dto.Filter.Kinds,
			Tags:            dto.Filter.Tags,
			OriginKinds:     dto.Filter.OriginKinds,
			DeviceID:        dto.Filter.DeviceID,
			CreatedFromMs:   dto.Filter.CreatedFromMs,
			CreatedBeforeMs: dto.Filter.CreatedBeforeMs,
		},
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(page)
}

// GetHistoryItem fetches a single history item's metadata.
func (m *Engine) GetHistoryItem(historyID string) (string, error) {
	item, err := m.e.GetItem(context.Background(), engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(item)
}

type updateItemReqDTO struct {
	ID               engineapi.HistoryID `json:"id"`
	ExpectedRevision json.RawMessage     `json:"expected_revision"`
	Tags             *[]string           `json:"tags,omitempty"`
	ExpiresAtMs      *int64              `json:"expires_at_ms,omitempty"`
}

// UpdateHistoryItem updates tags or expiry with optimistic revision checking.
func (m *Engine) UpdateHistoryItem(reqJSON string) (string, error) {
	var dto updateItemReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid update item json"))
	}
	rev, err := parseUint64Flexible(dto.ExpectedRevision)
	if err != nil {
		return "", wrapErr(errors.New("invalid expected_revision"))
	}
	item, err := m.e.UpdateItem(context.Background(), engineapi.UpdateItemRequest{
		ID:               dto.ID,
		ExpectedRevision: rev,
		Tags:             dto.Tags,
		ExpiresAtMs:      dto.ExpiresAtMs,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(item)
}

// DeleteHistoryItem removes a history record given its decimal string revision.
func (m *Engine) DeleteHistoryItem(historyID string, expectedRevision string) error {
	rev, err := strconv.ParseUint(strings.TrimSpace(expectedRevision), 10, 64)
	if err != nil {
		return wrapErr(errors.New("invalid expected_revision"))
	}
	return wrapErr(m.e.DeleteItem(context.Background(), engineapi.DeleteItemRequest{
		ID:               engineapi.HistoryID(historyID),
		ExpectedRevision: rev,
	}))
}

// ListHistoryTags lists all defined and attached history tags.
func (m *Engine) ListHistoryTags() (string, error) {
	tags, err := m.e.ListHistoryTags(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if tags == nil {
		tags = []string{}
	}
	return marshalJSON(tags)
}

// SearchHistory executes a bounded history search query.
func (m *Engine) SearchHistory(token *CancelToken, reqJSON string) (string, error) {
	var req engineapi.HistorySearchRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return "", wrapErr(errors.New("invalid search request json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	page, err := m.e.SearchHistory(ctx, req)
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(page)
}

// CountHistorySearches computes prospective counts for typed search queries.
func (m *Engine) CountHistorySearches(token *CancelToken, reqJSON string) (string, error) {
	var req engineapi.HistorySearchCountsRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return "", wrapErr(errors.New("invalid count request json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	counts, err := m.e.CountHistorySearches(ctx, req)
	if err != nil {
		return "", wrapErr(err)
	}
	out := struct {
		Counts          []string `json:"counts"`
		HistoryRevision string   `json:"history_revision"`
		EvaluatedAtMs   int64    `json:"evaluated_at_ms"`
	}{
		Counts:          make([]string, len(counts.Counts)),
		HistoryRevision: strconv.FormatUint(counts.HistoryRevision, 10),
		EvaluatedAtMs:   counts.EvaluatedAtMs,
	}
	for i, c := range counts.Counts {
		out.Counts[i] = strconv.FormatUint(c, 10)
	}
	return marshalJSON(out)
}

// ListActions returns available content transformation actions.
func (m *Engine) ListActions() (string, error) {
	acts, err := m.e.ListActions(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if acts == nil {
		acts = []engineapi.ActionInfo{}
	}
	return marshalJSON(acts)
}

type runActionReqDTO struct {
	CancelOnContext bool                `json:"cancel_on_context"`
	RequestID       engineapi.RequestID `json:"request_id"`
	Key             string              `json:"key"`
	HistoryID       engineapi.HistoryID `json:"history_id"`
}

// RunAction executes an action on a stored history item.
func (m *Engine) RunAction(token *CancelToken, reqJSON string) (string, error) {
	var dto runActionReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid run action json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	res, err := m.e.RunAction(ctx, engineapi.RunActionRequest{
		CancelOnContext: dto.CancelOnContext,
		RequestID:       dto.RequestID,
		Key:             dto.Key,
		HistoryID:       dto.HistoryID,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(res)
}

// ---- Clipboard Observe / Apply Anti-Loopback ----

type observeReqDTO struct {
	Epoch         string                `json:"epoch"`
	Sequence      json.RawMessage       `json:"sequence"`
	Mode          engineapi.ObserveMode `json:"mode"`
	LeaseID       engineapi.LeaseID     `json:"lease_id,omitempty"`
	AppliedToken  engineapi.ApplyToken  `json:"applied_token,omitempty"`
	CopyID        string                `json:"copy_id,omitempty"`
	LocalOnly     bool                  `json:"local_only,omitempty"`
	UserInitiated bool                  `json:"user_initiated,omitempty"`
}

// ObserveClipboard reports a baseline or change observation from the host clipboard.
func (m *Engine) ObserveClipboard(reqJSON string) (string, error) {
	return m.ObserveClipboardWithToken(nil, reqJSON)
}

// ObserveClipboardWithToken lets the host cancel work newly admitted by an
// observation. The token remains active after the binding call returns.
func (m *Engine) ObserveClipboardWithToken(token *CancelToken, reqJSON string) (string, error) {
	var dto observeReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid observe json"))
	}
	seq, err := parseUint64Flexible(dto.Sequence)
	if err != nil {
		return "", wrapErr(errors.New("invalid sequence"))
	}
	res, err := m.e.ObserveClipboard(token.context(), engineapi.Observation{
		Epoch:           dto.Epoch,
		Sequence:        seq,
		Mode:            dto.Mode,
		LeaseID:         dto.LeaseID,
		AppliedToken:    dto.AppliedToken,
		CopyID:          dto.CopyID,
		LocalOnly:       dto.LocalOnly,
		UserInitiated:   dto.UserInitiated,
		CancelOnContext: token != nil,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	if dto.Mode == engineapi.ObserveChange && res.Disposition != engineapi.DispUnchanged && res.Disposition != engineapi.DispEcho {
		m.publishObserved(dto.LeaseID, "clipboard")
	}
	return marshalJSON(map[string]string{
		"disposition":  string(res.Disposition),
		"operation_id": string(res.OperationID),
		"history_id":   string(res.HistoryID),
	})
}

type applyReqDTO struct {
	ReceiptID        engineapi.ReceiptID `json:"receipt_id"`
	ExpectedEpoch    string              `json:"expected_epoch"`
	ExpectedSequence json.RawMessage     `json:"expected_sequence"`
	Automatic        bool                `json:"automatic,omitempty"`
}

func marshalApplyTicket(t engineapi.ApplyTicket) (string, error) {
	return marshalJSON(map[string]any{
		"derive_png": t.DerivePNG,
		"token":      string(t.Token),
		"content_id": string(t.ContentID),
		"lease_id":   string(t.LeaseID),
	})
}

// BeginApply starts writing a received content entry to the system clipboard.
func (m *Engine) BeginApply(reqJSON string) (string, error) {
	var dto applyReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid apply request json"))
	}
	seq, err := parseUint64Flexible(dto.ExpectedSequence)
	if err != nil {
		return "", wrapErr(errors.New("invalid expected_sequence"))
	}
	t, err := m.e.BeginApply(context.Background(), engineapi.ApplyRequest{
		ReceiptID:        dto.ReceiptID,
		ExpectedEpoch:    dto.ExpectedEpoch,
		ExpectedSequence: seq,
		Automatic:        dto.Automatic,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalApplyTicket(t)
}

// BeginApplyHistory starts writing a persisted history item to the system clipboard.
func (m *Engine) BeginApplyHistory(historyID string, expectedEpoch string, expectedSequence string, userRestore bool) (string, error) {
	return m.beginHistoryApply(historyID, expectedEpoch, expectedSequence, engineapi.ApplyHistoryRequest{UserRestore: userRestore})
}

// BeginCopyFileImage requests a local PNG copy without authorizing restore sync.
func (m *Engine) BeginCopyFileImage(historyID, expectedEpoch, expectedSequence string) (string, error) {
	return m.beginHistoryApply(historyID, expectedEpoch, expectedSequence, engineapi.ApplyHistoryRequest{AsImage: true})
}

func (m *Engine) beginHistoryApply(historyID, expectedEpoch, expectedSequence string, req engineapi.ApplyHistoryRequest) (string, error) {
	var seq uint64
	if strings.TrimSpace(expectedSequence) != "" {
		var err error
		seq, err = strconv.ParseUint(strings.TrimSpace(expectedSequence), 10, 64)
		if err != nil {
			return "", wrapErr(errors.New("invalid expected_sequence"))
		}
	}
	req.HistoryID = engineapi.HistoryID(historyID)
	req.ExpectedEpoch = expectedEpoch
	req.ExpectedSequence = seq
	t, err := m.e.BeginApplyHistory(context.Background(), req)
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalApplyTicket(t)
}

type applyResultReqDTO struct {
	Token           engineapi.ApplyToken   `json:"token"`
	Outcome         engineapi.ApplyOutcome `json:"outcome"`
	BaselineLeaseID engineapi.LeaseID      `json:"baseline_lease_id,omitempty"`
	Epoch           string                 `json:"epoch,omitempty"`
	Sequence        json.RawMessage        `json:"sequence,omitempty"`
	CopyID          string                 `json:"copy_id,omitempty"`
	ErrorCode       string                 `json:"error_code,omitempty"`
}

// ReportApplyResult closes an active apply ticket and updates the observation baseline on success.
func (m *Engine) ReportApplyResult(reqJSON string) error {
	var dto applyResultReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return wrapErr(errors.New("invalid apply result json"))
	}
	seq, err := parseUint64Flexible(dto.Sequence)
	if err != nil {
		return wrapErr(errors.New("invalid sequence"))
	}
	err = m.e.ReportApplyResult(context.Background(), engineapi.ApplyResult{
		Token:           dto.Token,
		Outcome:         dto.Outcome,
		BaselineLeaseID: dto.BaselineLeaseID,
		Epoch:           dto.Epoch,
		Sequence:        seq,
		CopyID:          dto.CopyID,
		ErrorCode:       dto.ErrorCode,
	})
	if err == nil && dto.Outcome == "applied" {
		m.publishObserved(dto.BaselineLeaseID, "remote")
	}
	return wrapErr(err)
}

// ListReceived returns transient received entries awaiting application.
func (m *Engine) ListReceived() (string, error) {
	rs, err := m.e.ListReceived(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if rs == nil {
		rs = []engineapi.ReceivedContent{}
	}
	return marshalJSON(rs)
}

// DismissReceived removes an entry from the transient received list.
func (m *Engine) DismissReceived(receiptID string) error {
	return wrapErr(m.e.DismissReceived(context.Background(), engineapi.ReceiptID(receiptID)))
}

// ---- Devices & Pairing ----

// CreatePairingCode generates a temporary 6-digit pairing code.
func (m *Engine) CreatePairingCode(token *CancelToken) (string, error) {
	ctx, cancel := withToken(token)
	defer cancel()
	c, err := m.e.CreatePairingCode(ctx)
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(c)
}

// GetPairingCode returns the active pairing code if one exists and has not expired.
func (m *Engine) GetPairingCode() (string, error) {
	c, exists, err := m.e.GetPairingCode(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(map[string]any{
		"exists":        exists,
		"code":          c.Code,
		"expires_at_ms": c.ExpiresAtMs,
	})
}

// CancelPairingCode invalidates any active pairing code.
func (m *Engine) CancelPairingCode() error {
	return wrapErr(m.e.CancelPairingCode(context.Background()))
}

// ExportPairingTicket returns a sensitive full pairing ticket for offline/QR pairing.
func (m *Engine) ExportPairingTicket(token *CancelToken) (string, error) {
	ctx, cancel := withToken(token)
	defer cancel()
	t, err := m.e.ExportPairingTicket(ctx)
	if err != nil {
		return "", wrapErr(err)
	}
	result := struct {
		engineapi.SensitiveTicket
		QRPNG string `json:"qr_png,omitempty"`
	}{SensitiveTicket: t}
	if png, err := qrcode.Encode(t.Ticket, qrcode.Low, 512); err == nil {
		result.QRPNG = base64.StdEncoding.EncodeToString(png)
	}
	return marshalJSON(result)
}

type joinReqDTO struct {
	BackendID engineapi.PluginID  `json:"backend_id,omitempty"`
	RequestID engineapi.RequestID `json:"request_id"`
	Code      string              `json:"code"`
}

// JoinByCode pairs with another device using a 6-digit code and returns its OperationID.
func (m *Engine) JoinByCode(token *CancelToken, reqJSON string) (string, error) {
	var dto joinReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid join request json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	opID, err := m.e.JoinByCode(ctx, engineapi.JoinRequest{
		BackendID: dto.BackendID,
		RequestID: dto.RequestID,
		Code:      dto.Code,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return string(opID), nil
}

type joinTicketReqDTO struct {
	BackendID engineapi.PluginID  `json:"backend_id,omitempty"`
	RequestID engineapi.RequestID `json:"request_id"`
	Ticket    string              `json:"ticket"`
}

// JoinByTicket pairs with another device using an exported pairing ticket and returns its OperationID.
func (m *Engine) JoinByTicket(token *CancelToken, reqJSON string) (string, error) {
	var dto joinTicketReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid join ticket json"))
	}
	ctx, cancel := withToken(token)
	defer cancel()
	opID, err := m.e.JoinByTicket(ctx, engineapi.JoinTicketRequest{
		BackendID: dto.BackendID,
		RequestID: dto.RequestID,
		Ticket:    dto.Ticket,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return string(opID), nil
}

// GetOperation returns an operation's current state JSON.
func (m *Engine) GetOperation(opID string) (string, error) {
	op, err := m.e.GetOperation(context.Background(), engineapi.OperationID(opID))
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(op)
}

// ListOperations returns all operations currently retained by this instance as JSON.
func (m *Engine) ListOperations() (string, error) {
	ops, err := m.e.ListOperations(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if ops == nil {
		ops = []engine.Operation{}
	}
	return marshalJSON(ops)
}

// DiscardReceive cancels an in-flight inbound peer receive operation.
func (m *Engine) DiscardReceive(opID string) error {
	if err := m.e.DiscardReceive(context.Background(), engineapi.OperationID(opID)); err != nil {
		return wrapErr(err)
	}
	return nil
}

// ListDevices returns all non-revoked devices with their bindings.
func (m *Engine) ListDevices() (string, error) {
	ds, err := m.e.ListDevices(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if ds == nil {
		ds = []engineapi.Device{}
	}
	return marshalJSON(ds)
}

type bindingReqDTO struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
}

type approveDeviceReqDTO struct {
	PairingScope string `json:"pairing_scope"`
	LANRequestID string `json:"lan_request_id"`
	LANAction    string `json:"lan_action"`

	ID                  string          `json:"id"`
	ExpectedRevision    int64           `json:"expected_revision"`
	ExpectedFingerprint string          `json:"expected_fingerprint"`
	Bindings            []bindingReqDTO `json:"bindings"`
}

// ApproveDevice trusts a pending device and authorizes the reviewed bindings.
func (m *Engine) ApproveDevice(reqJSON string) (string, error) {
	var dto approveDeviceReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid approve device json"))
	}
	bindings := make([]engineapi.BindingRequest, len(dto.Bindings))
	for i, b := range dto.Bindings {
		bindings[i] = engineapi.BindingRequest{ID: b.ID, ExpectedRevision: b.ExpectedRevision}
	}
	req := engineapi.ApproveDeviceRequest{
		PairingScope:        dto.PairingScope,
		ID:                  dto.ID,
		ExpectedRevision:    dto.ExpectedRevision,
		ExpectedFingerprint: dto.ExpectedFingerprint,
		Bindings:            bindings,
	}
	if dto.LANRequestID != "" || dto.LANAction != "" {
		if err := m.e.DecideLAN(context.Background(), engineapi.LANDecision{RequestID: dto.LANRequestID, Action: dto.LANAction, Approval: req}); err != nil {
			return "", wrapErr(err)
		}
		return marshalJSON(engineapi.Device{ID: dto.ID, Revision: dto.ExpectedRevision})
	}
	d, err := m.e.ApproveDevice(context.Background(), req)
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(d)
}

type renameDeviceReqDTO struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	Name             string `json:"name"`
}

// RenameDevice updates the user-assigned name for a device.
func (m *Engine) RenameDevice(reqJSON string) (string, error) {
	var dto renameDeviceReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid rename device json"))
	}
	d, err := m.e.RenameDevice(context.Background(), engineapi.RenameDeviceRequest{
		ID:               dto.ID,
		ExpectedRevision: dto.ExpectedRevision,
		Name:             dto.Name,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(d)
}

type setBindingSyncReqDTO struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	Enabled          bool   `json:"enabled"`
}

// SetBindingSync pauses or resumes content sync on a single device binding.
func (m *Engine) SetBindingSync(reqJSON string) (string, error) {
	var dto setBindingSyncReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid set binding sync json"))
	}
	b, err := m.e.SetBindingSync(context.Background(), engineapi.SetBindingSyncRequest{
		ID:               dto.ID,
		ExpectedRevision: dto.ExpectedRevision,
		Enabled:          dto.Enabled,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(b)
}

// UnpairDevice revokes trust in a device and removes all paths to it.
func (m *Engine) UnpairDevice(deviceID string, expectedRevision int64) error {
	return wrapErr(m.e.UnpairDevice(context.Background(), engineapi.UnpairDeviceRequest{
		ID:               deviceID,
		ExpectedRevision: expectedRevision,
	}))
}

// ListCandidates returns device candidates introduced by trusted peers.
func (m *Engine) ListCandidates() (string, error) {
	cs, err := m.e.ListCandidates(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	if cs == nil {
		cs = []engineapi.Candidate{}
	}
	return marshalJSON(cs)
}

type pairCandidateReqDTO struct {
	RequestID engineapi.RequestID `json:"request_id"`
	DeviceID  string              `json:"device_id"`
	BackendID engineapi.PluginID  `json:"backend_id"`
}

// PairCandidate initiates pairing with a suggested candidate device.
func (m *Engine) PairCandidate(reqJSON string) (string, error) {
	var dto pairCandidateReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return "", wrapErr(errors.New("invalid pair candidate json"))
	}
	opID, err := m.e.PairCandidate(context.Background(), engineapi.PairCandidateRequest{
		RequestID: dto.RequestID,
		DeviceID:  dto.DeviceID,
		BackendID: dto.BackendID,
	})
	if err != nil {
		return "", wrapErr(err)
	}
	return string(opID), nil
}

// IgnoreCandidate hides or restores an introduced candidate device.
func (m *Engine) IgnoreCandidate(deviceID string, ignored bool) error {
	return wrapErr(m.e.IgnoreCandidate(context.Background(), deviceID, ignored))
}
