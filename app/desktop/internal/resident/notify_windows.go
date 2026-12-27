package resident

import (
	"context"
	"errors"
	"time"
	"unsafe"

	policy "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
)

type Notifier struct{}

func (Notifier) Supported() bool { return true }

// Each outstanding toast owns its callback ID so a late click can never
// approve or open a different request. Additional IDs are temporary.
type balloon struct {
	route   string
	timeout *time.Timer
}

var balloons = map[uint32]*balloon{}
var nextBalloon uint32 = trayID

func removeBalloon(id uint32) {
	if b := balloons[id]; b != nil {
		delete(balloons, id)
		if b.timeout != nil {
			b.timeout.Stop()
		}
		if id != trayID {
			(&iconData{id: id}).send(nimDelete)
		}
	}
}

func (Notifier) Deliver(ctx context.Context, in policy.Message) error {
	msg, err := notifications.Localize(in)
	if err != nil {
		return err
	}
	err = context.Canceled
	OnMain(func() {
		if ctx.Err() != nil {
			err = ctx.Err()
			return
		}
		err = showNotification(msg)
	})
	return err
}

func showNotification(msg notifications.Message) error {
	for id, b := range balloons {
		if b.route == msg.ID {
			removeBalloon(id)
		}
	}
	d := iconData{id: trayID, flags: 0x10, infoFlags: 4}
	if activeTray == nil || !activeTray.added || balloons[trayID] != nil {
		nextBalloon++
		d.id = nextBalloon
		temp := iconData{id: d.id, flags: 1 | 2, message: wmTray}
		if activeTray != nil {
			temp.icon = activeTray.data.icon
		} else {
			h, _, _ := user32.NewProc("LoadIconW").Call(0, 32512)
			temp.icon = windows.Handle(h)
		}
		if !temp.send(nimAdd) {
			return errors.New("notification area unavailable")
		}
	}
	body := msg.Body
	setString(d.title[:], msg.Title)
	setString(d.info[:], body)
	b := &balloon{route: msg.ID}
	balloons[d.id] = b
	if !d.send(nimModify) {
		removeBalloon(d.id)
		return errors.New("notification delivery failed on Windows")
	}
	// Never recycle the primary callback while the shell can still deliver
	// a click. Only temporary icons need a fallback timer for missing dismissals.
	if d.id == trayID {
		return nil
	}
	b.timeout = time.AfterFunc(6*time.Minute, func() {
		Post(func() {
			if balloons[d.id] == b {
				removeBalloon(d.id)
			}
		})
	})
	return nil
}

func PlayReceiveChime() {
	go func() {
		// Play the existing embedded WAV synchronously on a worker. Never
		// retain a Go pointer after PlaySoundW returns.
		wav := notifications.ReceiveChime
		_, _, _ = windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW").Call(uintptr(unsafe.Pointer(&wav[0])), 0, 6)
	}()
}
