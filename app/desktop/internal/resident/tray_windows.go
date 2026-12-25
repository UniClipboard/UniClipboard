package resident

import (
	"errors"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NOTIFYICONDATAW. The callback uses the original wParam=id, lParam=event
// layout for mouse-up handling. The shell copies the icon on publication.
type iconData struct {
	size               uint32
	window             windows.Handle
	id, flags, message uint32
	icon               windows.Handle
	tip                [128]uint16
	state, mask        uint32
	info               [256]uint16
	timeout            uint32
	title              [64]uint16
	infoFlags          uint32
	guid               windows.GUID
	balloon            windows.Handle
}

const (
	nimAdd    = 0
	nimModify = 1
	nimDelete = 2
	trayID    = 1
)

var (
	notifyIcon  = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	destroyIcon = user32.NewProc("DestroyIcon")
	activeTray  *Tray
)

func (d *iconData) send(action uintptr) bool {
	d.size = uint32(unsafe.Sizeof(*d))
	d.window = messageWindow
	r, _, _ := notifyIcon.Call(action, uintptr(unsafe.Pointer(d)))
	return r != 0
}

func setString(buf []uint16, s string) {
	clear(buf)
	n := copy(buf[:len(buf)-1], utf16.Encode([]rune(s)))
	if n > 0 && utf16.IsSurrogate(rune(buf[n-1])) && buf[n-1] < 0xdc00 {
		buf[n-1] = 0
	}
}

type platformTray struct {
	menu  Menu
	data  iconData
	added bool
}

func NewTray(opts TrayOptions) (*Tray, error) {
	t := &Tray{}
	t.menu = opts.Menu
	t.data = iconData{id: trayID, flags: 1 | 2 | 4, message: wmTray}
	setString(t.data.tip[:], opts.ToolTip)
	if err := t.SetIcon(opts.Icon, opts.IconIsTemplate); err != nil {
		return nil, err
	}
	activeTray = t
	return t, nil
}

func (t *Tray) publish() {
	if t.added && t.data.send(nimModify) {
		return
	}
	// Explorer may not have started yet. Keep the handle for TaskbarCreated.
	t.added = t.data.send(nimAdd) || t.data.send(nimModify)
}

func restoreTray() {
	for id := range balloons {
		removeBalloon(id)
	}
	if activeTray != nil {
		activeTray.added = false
		activeTray.publish()
	}
}

func (t *Tray) SetIcon(data []byte, _ bool) error {
	if len(data) == 0 {
		return errors.New("empty tray image")
	}
	icon, _, err := user32.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, 0, 0, 0)
	if icon == 0 {
		return err
	}
	old := t.data.icon
	t.data.icon = windows.Handle(icon)
	t.publish()
	if old != 0 && !t.added {
		// Preserve the last working style. Explorer may have restarted
		// between the theme change and the modify request.
		t.data.icon = old
		_, _, _ = destroyIcon.Call(icon)
		return errors.New("tray icon update failed")
	}
	if old != 0 {
		_, _, _ = destroyIcon.Call(uintptr(old))
	}
	return nil
}
func (t *Tray) SetToolTip(tip string) { setString(t.data.tip[:], tip); t.publish() }
func (t *Tray) SetMenu(m Menu)        { t.menu = m }
func (t *Tray) Destroy() {
	if activeTray != t {
		return
	}
	activeTray = nil
	for id := range balloons {
		removeBalloon(id)
	}
	if t.added {
		t.data.send(nimDelete)
	}
	_, _, _ = destroyIcon.Call(uintptr(t.data.icon))
	t.data.icon = 0
}

func (t *Tray) PopUpMenu() {
	// Snapshot both the labels and their callbacks for this menu. Pending
	// approvals can change while TrackPopupMenuEx pumps native messages.
	items := t.menu
	h, _, _ := user32.NewProc("CreatePopupMenu").Call()
	if h == 0 {
		return
	}
	defer func() { _, _, _ = user32.NewProc("DestroyMenu").Call(h) }()
	add := user32.NewProc("AppendMenuW")
	for i, item := range items {
		if item.Click == nil {
			_, _, _ = add.Call(h, 0x800, 0, 0)
			continue
		}
		label, err := windows.UTF16PtrFromString(strings.ReplaceAll(item.Label, "&", "&&"))
		if err != nil {
			return
		}
		_, _, _ = add.Call(h, 0, uintptr(i+1), uintptr(unsafe.Pointer(label)))
	}
	var pt struct{ x, y int32 }
	if ok, _, _ := user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return
	}
	owner := uintptr(messageWindow)
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(owner)
	cmd, _, _ := user32.NewProc("TrackPopupMenuEx").Call(h, 0x0102, uintptr(pt.x), uintptr(pt.y), owner, 0)
	_, _, _ = postMessage.Call(owner, 0, 0, 0)
	if activeTray == t && cmd != 0 {
		items.selectItem(int(cmd) - 1)
	}
}

func trayMessage(id, event uint32) {
	switch event {
	case 0x202: // WM_LBUTTONUP
		if t := activeTray; id == trayID && t != nil && t.click != nil {
			t.click()
		}
	case 0x205: // WM_RBUTTONUP
		if t := activeTray; id == trayID && t != nil {
			t.PopUpMenu()
		}
	case 0x405, 0x406: // NIN_BALLOONTIMEOUT, NIN_BALLOONUSERCLICK
		b := balloons[id]
		removeBalloon(id)
		if b != nil && event == 0x406 {
			go loop.hooks.Notification(b.route)
		}
	}
}
