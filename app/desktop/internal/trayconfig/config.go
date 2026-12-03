// Package trayconfig reads the Desktop settings used by the private tray.
package trayconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/fsnotify/fsnotify"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/trayicon"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type Config struct {
	Desktop   Desktop   `toml:"desktop"`
	Telemetry Telemetry `toml:"telemetry"`
}

type Desktop struct {
	Mode                string              `toml:"mode"`
	ColorMode           string              `toml:"color_mode"`
	TrayIcon            string              `toml:"tray_icon"`
	Language            string              `toml:"language"`
	StartInBackground   bool                `toml:"start_in_background"`
	LaunchAtLogin       bool                `toml:"launch_at_login"`
	Shortcuts           map[string][]string `toml:"shortcuts"`
	QuickPanelShortcut  string              `toml:"quick_panel_shortcut"`
	QuickPanelDoubleTap string              `toml:"quick_panel_double_tap"`
	Notifications       Notifications       `toml:"notifications"`
	Cue                 Cue                 `toml:"cue"`
}

type Cue struct {
	Enabled    *bool  `toml:"enabled"`
	DurationMS int    `toml:"duration_ms"`
	Shortcut   string `toml:"shortcut"`
}

func (c Cue) EnabledOrDefault() bool {
	return c.Enabled == nil || *c.Enabled
}

func (c Cue) DurationOrDefault() int {
	if c.DurationMS < 2000 || c.DurationMS > 15000 {
		return 5000
	}
	return c.DurationMS
}

type Notifications struct {
	Enabled       *bool `toml:"enabled"`
	DevicePairing *bool `toml:"device_pairing"`
}

type Telemetry struct {
	Enabled bool `toml:"enabled"`
	Metrics struct {
		Enabled bool `toml:"enabled"`
	} `toml:"metrics"`
}

func defaultShortcut() string {
	if runtime.GOOS == "darwin" {
		return "Cmd+Ctrl+V"
	}
	return "Ctrl+Alt+V"
}

func defaults() Config {
	c := Config{Desktop: Desktop{
		Mode: "normal", ColorMode: "system", TrayIcon: trayicon.DefaultStyle,
		QuickPanelShortcut: defaultShortcut(),
		Cue:                Cue{DurationMS: 5000, Shortcut: "Space"},
	}}
	c.Telemetry.Enabled = true
	c.Telemetry.Metrics.Enabled = true
	return c
}

func parse(raw []byte) (Config, error) {
	c := defaults()
	// Other sections belong to unicd and the public Desktop executable.
	if _, err := toml.Decode(string(raw), &c); err != nil {
		return Config{}, errors.New("invalid tray configuration")
	}
	d := c.Desktop
	if d.Mode != "normal" && d.Mode != "lightweight" {
		return Config{}, errors.New("invalid desktop mode")
	}
	switch d.ColorMode {
	case "system", "light", "dark":
	default:
		return Config{}, errors.New("invalid desktop color mode")
	}
	if _, ok := appicons.TrayCatPNG(d.TrayIcon); !ok && d.TrayIcon != "glyph" {
		return Config{}, errors.New("invalid tray icon")
	}
	switch d.Language {
	case "", "zh-CN", "en", "ja", "pt-BR", "ru":
	default:
		return Config{}, errors.New("invalid desktop language")
	}
	switch d.QuickPanelDoubleTap {
	case "", "alt", "control", "meta":
	default:
		return Config{}, errors.New("invalid shortcut modifier")
	}
	switch d.QuickPanelShortcut {
	case "", "Ctrl+`", "CmdOrCtrl+Shift+Space", "Ctrl+Alt+V", "Cmd+Ctrl+V", "Win+V":
	default:
		return Config{}, errors.New("invalid Quick Panel shortcut")
	}
	shortcut := d.QuickPanelShortcut
	if shortcut == "Win+V" && runtime.GOOS != "windows" {
		shortcut = defaultShortcut()
	}
	if err := desktopkeys.Validate(d.Shortcuts, shortcut); err != nil {
		return Config{}, errors.New("invalid desktop shortcuts")
	}
	return c, nil
}

type Manager struct {
	path string
	mu   sync.Mutex
	cfg  Config
}

func Open(path string) (*Manager, error) {
	m := &Manager{path: filepath.Clean(path), cfg: defaults()}
	if _, err := m.Reload(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, nil
}

// Current returns the last valid snapshot. Callers treat it as immutable.
func (m *Manager) Current() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *Manager) Reload() (Config, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return m.cfg, err
	}
	next, err := parse(raw)
	if err != nil {
		return m.cfg, err
	}
	m.cfg = next
	return next, nil
}

// Watch follows directory events so atomic saves retain the watch. Invalid or
// missing configuration leaves the last valid snapshot in use.
func (m *Manager) Watch(ctx context.Context, changed func(Config)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	if err := w.Add(filepath.Dir(m.path)); err != nil {
		return err
	}
	reload := func() {
		if cfg, err := m.Reload(); err == nil && changed != nil {
			changed(cfg)
		}
	}
	reload()
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	var fire <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-w.Events:
			if !ok {
				return nil
			}
			if filepath.Clean(event.Name) == m.path {
				timer.Reset(150 * time.Millisecond)
				fire = timer.C
			}
		case <-fire:
			fire = nil
			reload()
		case _, ok := <-w.Errors:
			if !ok {
				return nil
			}
			reload()
		}
	}
}
