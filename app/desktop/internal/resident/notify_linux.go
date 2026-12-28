package resident

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	policy "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"

	"github.com/godbus/dbus/v5"

	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
)

const (
	notifyInterface = "org.freedesktop.Notifications"
	notifyPath      = dbus.ObjectPath("/org/freedesktop/Notifications")
)

type Notifier struct{}

func (Notifier) Supported() bool {
	_, err := dbus.SessionBus()
	return err == nil
}

// Notification handles are namespaced to the notification server's current
// unique owner. A replacement server can reuse the same numeric handle.
var notices struct {
	sync.Mutex
	bus   *dbus.Conn
	ids   map[uint32]string
	owner string
}

func watchNotices(bus *dbus.Conn) error {
	if notices.bus == bus {
		return nil
	}
	if err := bus.AddMatchSignal(dbus.WithMatchSender(notifyInterface), dbus.WithMatchInterface(notifyInterface), dbus.WithMatchObjectPath(notifyPath)); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 16)
	bus.Signal(ch)
	notices.bus = bus
	notices.ids = make(map[uint32]string)
	go func() {
		for sig := range ch {
			if sig != nil {
				handleNotice(bus, sig)
			}
		}
	}()
	return nil
}

func handleNotice(bus *dbus.Conn, s *dbus.Signal) {
	if len(s.Body) < 2 {
		return
	}
	id, ok := s.Body[0].(uint32)
	if !ok {
		return
	}
	notices.Lock()
	defer notices.Unlock()
	if notices.bus != bus || s.Sender != notices.owner {
		return
	}
	switch s.Name {
	case notifyInterface + ".NotificationClosed":
		delete(notices.ids, id)
	case notifyInterface + ".ActionInvoked":
		if key := notices.ids[id]; key != "" && s.Body[1] == "default" {
			delete(notices.ids, id)
			Post(func() { loop.hooks.Notification(key) })
		}
	}
}

func (Notifier) Deliver(ctx context.Context, in policy.Message) error {
	msg, err := notifications.Localize(in)
	if err != nil {
		return err
	}
	bus, err := dbus.SessionBus()
	if err != nil {
		return errors.ErrUnsupported
	}
	notices.Lock()
	defer notices.Unlock()
	if err := watchNotices(bus); err != nil {
		return err
	}
	body := msg.Body
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant(display.LinuxDesktopID)}
	var id uint32
	err = bus.Object(notifyInterface, notifyPath).CallWithContext(ctx, notifyInterface+".Notify", 0,
		"Unic", uint32(0), display.LinuxDesktopID, msg.Title, html.EscapeString(body), []string{"default", "Open"}, hints, int32(-1)).Store(&id)
	if err != nil {
		return err
	}
	var owner string
	err = bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, notifyInterface).Store(&owner)
	if err != nil {
		return err
	}
	if notices.owner != owner || len(notices.ids) >= 128 {
		clear(notices.ids)
	}
	notices.owner = owner
	notices.ids[id] = msg.ID
	return nil
}

func SetBadge(count int) {
	bus, err := dbus.SessionBus()
	if err != nil {
		return
	}
	id := filepath.Base(os.Getenv("GIO_LAUNCHED_DESKTOP_FILE"))
	if id == "." {
		id = display.LinuxDesktopID + ".desktop"
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	path := dbus.ObjectPath(fmt.Sprintf("/com/canonical/unity/launcherentry/%d", h.Sum32()))
	_ = bus.Emit(path, "com.canonical.Unity.LauncherEntry.Update", "application://"+id, map[string]dbus.Variant{
		"count": dbus.MakeVariant(int64(count)), "count-visible": dbus.MakeVariant(count > 0),
	})
}

// The host supplies the bundled WAV over stdin only for enabled receive
// events. Do not start an audio server or hold a stream while idle.
func PlayReceiveChime() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		for _, player := range []string{"pw-play", "paplay", "aplay"} {
			if path, err := exec.LookPath(player); err == nil {
				cmd := exec.CommandContext(ctx, path, "-")
				cmd.Stdin = bytes.NewReader(notifications.ReceiveChime)
				if cmd.Run() == nil || ctx.Err() != nil {
					return
				}
			}
		}
	}()
}
