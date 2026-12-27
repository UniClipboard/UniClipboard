package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"

	"github.com/godbus/dbus/v5"

	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	"github.com/uniclipboard/unic/app/desktop/internal/xdgportal"
)

func resolvePortalDesktopAppID(getenv func(string) string) string {
	id := display.LinuxDesktopID
	for _, variable := range []string{"GIO_LAUNCHED_DESKTOP_FILE", "BAMF_DESKTOP_FILE_HINT"} {
		if name, ok := strings.CutSuffix(filepath.Base(getenv(variable)), ".desktop"); ok && name != "" {
			id = name
			break
		}
	}
	return id
}

func alignPortalDesktopEntryEnv(id string, getenv func(string) string, setenv func(string, string) error) {
	if id == "" || getenv("GIO_LAUNCHED_DESKTOP_FILE") != "" || getenv("BAMF_DESKTOP_FILE_HINT") != "" {
		return
	}
	_ = setenv("GIO_LAUNCHED_DESKTOP_FILE", id+".desktop")
}

func waylandDisplay() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

const shortcutInterface = "org.freedesktop.portal.GlobalShortcuts"

// The portal authenticates the D-Bus connection. Keep registration, creation,
// binding and signal delivery on this same connection for its whole lifetime.
func prepareShortcutPortal() func() {
	if !waylandDisplay() {
		return nil
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	obj := conn.Object(xdgportal.Name, xdgportal.Path)
	if os.Getenv("SNAP_NAME") == "" && os.Getenv("FLATPAK_ID") == "" {
		id := resolvePortalDesktopAppID(os.Getenv)
		alignPortalDesktopEntryEnv(id, os.Getenv, os.Setenv)
		_ = obj.CallWithContext(ctx, "org.freedesktop.host.portal.Registry.Register", 0, id, map[string]dbus.Variant{}).Err
	}
	var version dbus.Variant
	err = obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, shortcutInterface, "version").Store(&version)
	if err != nil || conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(xdgportal.Name), dbus.WithMatchInterface(shortcutInterface), dbus.WithMatchObjectPath(xdgportal.Path)) != nil {
		_ = conn.Close()
		return nil
	}
	p := &portalBindings{bus: conn}
	portal = p
	sigs := make(chan *dbus.Signal, 32)
	conn.Signal(sigs)
	go func() {
		for sig := range sigs {
			if sig != nil {
				resident.Post(func() { p.signal(sig) })
			}
		}
	}()
	return func() {
		p.endSession()
		_ = conn.Close()
		portal = nil
	}
}

type portalItem struct {
	ID      string
	Options map[string]dbus.Variant
}
type portalKey struct {
	item  portalItem
	press func()
	bound func(string)
}
type portalBindings struct {
	bus        *dbus.Conn
	keys       []*portalKey
	queued     bool
	generation uint64
	session    dbus.ObjectPath
	cancel     context.CancelFunc
}

var portal *portalBindings

func registerPortal(key string, spec shortcuts.Spec, press func(), bound func(string)) (func(), error) {
	p := portal
	if p == nil {
		return nil, errors.New("global shortcut portal unavailable")
	}
	v := &portalKey{portalItem{spec.ID, map[string]dbus.Variant{
		"description":       dbus.MakeVariant(spec.Description),
		"preferred_trigger": dbus.MakeVariant(portalTrigger(key)),
	}}, press, bound}
	p.keys = append(p.keys, v)
	p.schedule()
	return func() {
		if i := slices.Index(p.keys, v); i >= 0 {
			p.keys = slices.Delete(p.keys, i, i+1)
			p.schedule()
		}
	}, nil
}

func portalTrigger(key string) string {
	parts := strings.Split(key, "+")
	last := len(parts) - 1
	for i, name := range parts[:last] {
		if name == "super" {
			name = "logo"
		}
		parts[i] = strings.ToUpper(name)
	}
	names := map[string]string{
		"enter": "Return", "escape": "Escape", "backspace": "BackSpace", "tab": "Tab", "delete": "Delete", "insert": "Insert",
		"home": "Home", "end": "End", "pageup": "Page_Up", "pagedown": "Page_Down", "arrowleft": "Left", "arrowright": "Right",
		"arrowup": "Up", "arrowdown": "Down", "backquote": "grave", "quote": "apostrophe",
	}
	if name := names[parts[last]]; name != "" {
		parts[last] = name
	} else if strings.HasPrefix(parts[last], "f") && len(parts[last]) > 1 {
		parts[last] = strings.ToUpper(parts[last])
	}
	return strings.Join(parts, "+")
}

// A portal session accepts one binding set. Coalesce changes from one
// shortcut reconciliation before taking the immutable list to the worker.
func (p *portalBindings) schedule() {
	if p.queued {
		return
	}
	p.queued = true
	p.endSession()
	resident.Post(func() {
		p.queued = false
		if len(p.keys) == 0 {
			return
		}
		items := make([]portalItem, 0, len(p.keys))
		for _, key := range p.keys {
			items = append(items, key.item)
		}
		ctx, cancel := context.WithCancel(context.Background())
		p.cancel = cancel
		go p.bind(ctx, p.generation, items)
	})
}

func (p *portalBindings) close(session dbus.ObjectPath) {
	if session.IsValid() {
		_ = p.bus.Object(xdgportal.Name, session).Call("org.freedesktop.portal.Session.Close", dbus.FlagNoReplyExpected).Err
	}
}
func (p *portalBindings) endSession() {
	p.generation++
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.close(p.session)
	p.session = ""
}

func (p *portalBindings) bind(ctx context.Context, generation uint64, items []portalItem) {
	token := xdgportal.Token()
	code, result, err := xdgportal.Request(ctx, p.bus, func(obj dbus.BusObject) *dbus.Call {
		return obj.CallWithContext(ctx, shortcutInterface+".CreateSession", 0, map[string]dbus.Variant{
			"handle_token":         dbus.MakeVariant(token),
			"session_handle_token": dbus.MakeVariant(xdgportal.Token()),
			"shortcuts":            dbus.MakeVariant(items),
		})
	}, token)
	path, _ := result["session_handle"].Value().(string)
	session := dbus.ObjectPath(path)
	var granted []portalItem
	if code == 0 && err == nil && session.IsValid() {
		token = xdgportal.Token()
		code, result, err = xdgportal.Request(ctx, p.bus, func(obj dbus.BusObject) *dbus.Call {
			return obj.CallWithContext(ctx, shortcutInterface+".BindShortcuts", 0, session, items, "", map[string]dbus.Variant{"handle_token": dbus.MakeVariant(token)})
		}, token)
		shortcuts, ok := result["shortcuts"]
		if err != nil || code != 0 || !ok || shortcuts.Store(&granted) != nil {
			p.close(session)
			session = ""
			granted = nil
		}
	} else {
		session = ""
	}
	resident.Post(func() {
		if ctx.Err() != nil || generation != p.generation {
			p.close(session)
			return
		}
		p.session = session
		p.report(granted, true)
	})
}
func (p *portalBindings) report(keys []portalItem, all bool) {
	for _, k := range p.keys {
		found := false
		for _, value := range keys {
			if value.ID == k.item.ID {
				desc, _ := value.Options["trigger_description"].Value().(string)
				k.bound(desc)
				found = true
				break
			}
		}
		if !found && all {
			k.bound("")
		}
	}
}
func (p *portalBindings) signal(sig *dbus.Signal) {
	if p.session == "" || len(sig.Body) < 2 || sig.Body[0] != p.session {
		return
	}
	switch sig.Name {
	case shortcutInterface + ".Activated":
		for _, key := range p.keys {
			if sig.Body[1] == key.item.ID {
				key.press()
				return
			}
		}
	case shortcutInterface + ".ShortcutsChanged":
		var values []portalItem
		if dbus.Store(sig.Body[1:2], &values) == nil {
			p.report(values, false)
		}
	}
}
