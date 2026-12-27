package resident

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	watcher       = "org.kde.StatusNotifierWatcher"
	sni           = "org.kde.StatusNotifierItem"
	sniPath       = dbus.ObjectPath("/StatusNotifierItem")
	menuPath      = dbus.ObjectPath("/MenuBar")
	menuInterface = "com.canonical.dbusmenu"
)

type platformTray struct {
	bus    *dbus.Conn
	props  *prop.Properties
	layout dbusMenu
}

type statusItem struct{ tray *Tray }
type pixmap struct {
	Width, Height int32
	Data          []byte
}
type tooltip struct {
	Icon               string
	Pixmaps            []pixmap
	Title, Description string
}

func iconPixmaps(raw []byte) ([]pixmap, error) {
	im, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	r := im.Bounds()
	p := pixmap{Width: int32(r.Dx()), Height: int32(r.Dy()), Data: make([]byte, 0, 4*r.Dx()*r.Dy())}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
			p.Data = append(p.Data, c.A, c.R, c.G, c.B)
		}
	}
	return []pixmap{p}, nil
}

func NewTray(opts TrayOptions) (*Tray, error) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	t := &Tray{}
	t.bus = bus
	if err = t.export(opts); err != nil {
		t.Destroy()
		return nil, err
	}
	return t, nil
}

func (t *Tray) export(opts TrayOptions) error {
	icons, err := iconPixmaps(opts.Icon)
	if err != nil {
		return err
	}
	t.layout.replace(opts.Menu)
	t.props, err = t.publish(sniPath, sni, &statusItem{t}, map[string]*prop.Prop{
		"Id": {Value: opts.ID}, "Category": {Value: "ApplicationStatus"}, "Status": {Value: "Active"},
		"Title": {Value: opts.ToolTip}, "WindowId": {Value: uint32(0)}, "IconName": {Value: ""},
		"IconPixmap": {Value: icons}, "ToolTip": {Value: tooltip{Title: opts.ToolTip}},
		"Menu": {Value: menuPath}, "ItemIsMenu": {Value: false},
	}, []introspect.Signal{{Name: "NewIcon"}, {Name: "NewTitle"}, {Name: "NewToolTip"}})
	if err != nil {
		return err
	}
	_, err = t.publish(menuPath, menuInterface, &t.layout, map[string]*prop.Prop{
		"Version": {Value: uint32(4)}, "TextDirection": {Value: "ltr"}, "Status": {Value: "normal"}, "IconThemePath": {Value: []string{}},
	}, []introspect.Signal{{Name: "LayoutUpdated", Args: []introspect.Arg{{Type: "u"}, {Type: "i"}}}})
	if err != nil {
		return err
	}
	return t.watchPanel()
}

func (t *Tray) publish(path dbus.ObjectPath, iface string, object any, items map[string]*prop.Prop, signals []introspect.Signal) (*prop.Properties, error) {
	if err := t.bus.Export(object, path, iface); err != nil {
		return nil, err
	}
	props, err := prop.Export(t.bus, path, prop.Map{iface: items})
	if err != nil {
		return nil, err
	}
	node := introspect.Node{Name: string(path), Interfaces: []introspect.Interface{
		prop.IntrospectData,
		{Name: iface, Properties: props.Introspection(iface), Methods: introspect.Methods(object), Signals: signals},
	}}
	return props, t.bus.Export(introspect.NewIntrospectable(&node), path, "org.freedesktop.DBus.Introspectable")
}

// A missing panel is normal at login. Watch before registering so a shell
// restart in between cannot permanently lose the icon.
func (t *Tray) watchPanel() error {
	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	if _, err := t.bus.RequestName(name, dbus.NameFlagDoNotQueue); err != nil {
		return err
	}
	changes := make(chan *dbus.Signal, 8)
	t.bus.Signal(changes)
	err := t.bus.AddMatchSignal(dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watcher))
	if err != nil {
		return err
	}
	go func() {
		register := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = t.bus.Object(watcher, "/StatusNotifierWatcher").CallWithContext(ctx, watcher+".RegisterStatusNotifierItem", 0, name).Err
		}
		register()
		for sig := range changes {
			if sig != nil && sig.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(sig.Body) == 3 && sig.Body[0] == watcher && sig.Body[2] != "" {
				register()
			}
		}
	}()
	return nil
}

func (s *statusItem) Activate(_, _ int32) *dbus.Error {
	Post(func() {
		if s.tray.click != nil {
			s.tray.click()
		}
	})
	return nil
}

// The panel presents the menu exported at Menu. Secondary activation and
// scrolling have no separate Desktop command.
func (*statusItem) ContextMenu(_, _ int32) *dbus.Error       { return nil }
func (*statusItem) SecondaryActivate(_, _ int32) *dbus.Error { return nil }
func (*statusItem) Scroll(_ int32, _ string) *dbus.Error     { return nil }

func (t *Tray) SetIcon(raw []byte, _ bool) error {
	p, err := iconPixmaps(raw)
	if err != nil {
		return err
	}
	t.props.SetMust(sni, "IconPixmap", p)
	return t.bus.Emit(sniPath, sni+".NewIcon")
}
func (t *Tray) SetToolTip(text string) {
	t.props.SetMust(sni, "Title", text)
	t.props.SetMust(sni, "ToolTip", tooltip{Title: text})
	_ = t.bus.Emit(sniPath, sni+".NewTitle")
	_ = t.bus.Emit(sniPath, sni+".NewToolTip")
}
func (t *Tray) SetMenu(m Menu) {
	rev := t.layout.replace(m)
	_ = t.bus.Emit(menuPath, menuInterface+".LayoutUpdated", rev, int32(0))
}
func (*Tray) PopUpMenu() {} // The shell owns menu placement.
func (t *Tray) Destroy() { _ = t.bus.Close() }
