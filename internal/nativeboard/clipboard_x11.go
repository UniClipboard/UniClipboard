//go:build linux || freebsd

package nativeboard

import (
	"bytes"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

// x11Clipboard owns an unmapped requestor or selection owner for CLIPBOARD.
type x11Clipboard struct {
	conn                      *xgb.Conn
	window                    xproto.Window
	selection, incr, property xproto.Atom
	chunkSize                 int
}

func openX11Clipboard() (*x11Clipboard, error) {
	conn := localX11()
	if conn == nil {
		return nil, ErrDesktopClipboardUnsupported
	}
	setup := xproto.Setup(conn)
	if conn.DefaultScreen < 0 || conn.DefaultScreen >= len(setup.Roots) {
		conn.Close()
		return nil, ErrDesktopClipboardUnsupported
	}
	window, err := xproto.NewWindowId(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	err = xproto.CreateWindowChecked(conn, 0, window, setup.DefaultScreen(conn).Root, 0, 0, 1, 1, 0,
		xproto.WindowClassInputOnly, 0, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check()
	if err != nil {
		conn.Close()
		return nil, err
	}
	c := &x11Clipboard{conn: conn, window: window, chunkSize: int(setup.MaximumRequestLength)*4 - 32}
	c.selection, c.incr, c.property = c.atom("CLIPBOARD"), c.atom("INCR"), c.atom("_UNIC_CLIPBOARD")
	if c.selection == 0 || c.incr == 0 || c.property == 0 || c.chunkSize <= 0 {
		conn.Close()
		return nil, errors.New("X11 clipboard protocol is unavailable")
	}
	return c, nil
}

func (c *x11Clipboard) atom(name string) xproto.Atom {
	reply, err := xproto.InternAtom(c.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	return reply.Atom
}

func (c *x11Clipboard) read(target xproto.Atom, format uint8) ([]byte, error) {
	return c.readLimited(target, format, maxRepresentation)
}

func (c *x11Clipboard) readLimited(target xproto.Atom, format uint8, limit int64) ([]byte, error) {
	err := xproto.ConvertSelectionChecked(c.conn, c.window, c.selection, target, c.property, xproto.TimeCurrentTime).Check()
	if err != nil {
		return nil, err
	}
	for {
		event, err := c.conn.WaitForEvent()
		if err != nil || event == nil {
			return nil, errors.New("X11 clipboard selection was interrupted")
		}
		notice, ok := event.(xproto.SelectionNotifyEvent)
		if ok && notice.Requestor == c.window && notice.Target == target {
			if notice.Property == 0 {
				return nil, nil
			}
			break
		}
	}
	reply, err := c.readProperty(limit)
	if err != nil {
		return nil, err
	}
	if reply.Type != c.incr {
		if reply.Format != format {
			return nil, nil
		}
		return reply.Value, nil
	}
	return c.readIncremental(format, limit, reply.Value)
}

func (c *x11Clipboard) readIncremental(format uint8, limit int64, hint []byte) ([]byte, error) {
	if len(hint) >= 4 && int64(xgb.Get32(hint)) > limit {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	// ICCCM INCR transfers start with a size hint. Deleting each property
	// acknowledges it and lets the owner publish the next chunk.
	var data []byte
	for {
		event, err := c.conn.WaitForEvent()
		if err != nil || event == nil {
			return nil, errors.New("X11 incremental selection was interrupted")
		}
		change, ok := event.(xproto.PropertyNotifyEvent)
		if !ok || change.Atom != c.property || change.Window != c.window || change.State != xproto.PropertyNewValue {
			continue
		}
		reply, readErr := c.readProperty(limit)
		if readErr != nil {
			return nil, readErr
		}
		if reply.Format != format {
			return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
		}
		if int64(len(reply.Value)) > limit-int64(len(data)) {
			return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
		}
		if len(reply.Value) == 0 {
			return data, nil
		}
		data = append(data, reply.Value...)
	}
}

func (c *x11Clipboard) readProperty(limit int64) (*xproto.GetPropertyReply, error) {
	reply, err := xproto.GetProperty(c.conn, true, c.window, c.property, xproto.AtomAny, 0, uint32((limit+3)/4)).Reply()
	if err == nil && reply.BytesAfter != 0 {
		err = &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	return reply, err
}

var x11Formats = []struct {
	mime    string
	targets []string
}{
	{clip.Text, []string{"UTF8_STRING", "text/plain;charset=utf-8", "text/plain"}},
	{clip.HTML, []string{clip.HTML}},
	{clip.PNG, []string{clip.PNG}},
}

func readX11Clipboard() (clip.Snapshot, error) {
	c, err := openX11Clipboard()
	if err != nil {
		return clip.Snapshot{}, err
	}
	defer c.conn.Close()
	timeout := time.AfterFunc(2*time.Second, c.conn.Close)
	defer timeout.Stop()
	owner := selectionOwner(c.conn)
	if owner == 0 {
		return clip.Snapshot{}, nil
	}
	var out clip.Snapshot
	if !isWaylandSession() {
		out.SourceApplication = x11Source(c.conn, owner)
	}
	offered, imageOffers, imageAtoms, err := c.offers()
	if err != nil {
		return clip.Snapshot{}, err
	}
	out.Files, err = c.readFiles(offered)
	if err != nil {
		return clip.Snapshot{}, err
	}
	if len(out.Files) == 0 {
		out.Parts, err = c.readText(offered)
		if err != nil {
			return clip.Snapshot{}, err
		}
		image, imageErr := c.readImage(imageOffers, imageAtoms)
		if imageErr != nil {
			return clip.Snapshot{}, imageErr
		}
		if image != nil {
			out.Parts = append(out.Parts, *image)
		}
	}
	if out.ImageCandidate() {
		if target := c.atom(writeMarkerFormat); offered[target] {
			if data, err := c.readLimited(target, 8, clip.WriteMarkerSize); err == nil && len(data) == clip.WriteMarkerSize {
				out.WriteMarker = string(data)
			}
		}
	}
	if owner != selectionOwner(c.conn) {
		return clip.Snapshot{}, errors.New("X11 clipboard changed during read")
	}
	return out, nil
}

func (c *x11Clipboard) offers() (map[xproto.Atom]bool, []imagecapture.Offer, []xproto.Atom, error) {
	targets, err := c.read(c.atom("TARGETS"), 32)
	if err != nil {
		return nil, nil, nil, err
	}
	offered := make(map[xproto.Atom]bool)
	var imageOffers []imagecapture.Offer
	var imageAtoms []xproto.Atom
	for len(targets) >= 4 {
		atom := xproto.Atom(xgb.Get32(targets))
		offered[atom] = true
		name, nameErr := xproto.GetAtomName(c.conn, atom).Reply()
		if nameErr != nil {
			return nil, nil, nil, nameErr
		}
		imageOffers = append(imageOffers, imagecapture.Offer{Token: name.Name})
		imageAtoms = append(imageAtoms, atom)
		targets = targets[4:]
	}
	return offered, imageOffers, imageAtoms, nil
}

func (c *x11Clipboard) readTarget(name string, offered map[xproto.Atom]bool) ([]byte, error) {
	atom := c.atom(name)
	if len(offered) > 0 && !offered[atom] {
		return nil, nil
	}
	return c.read(atom, 8)
}

func (c *x11Clipboard) readFiles(offered map[xproto.Atom]bool) ([]clip.File, error) {
	for _, target := range []string{"text/uri-list", "x-special/gnome-copied-files"} {
		data, err := c.readTarget(target, offered)
		if err != nil {
			return nil, err
		}
		var paths []string
		for line := range strings.Lines(string(data)) {
			u, err := url.Parse(strings.TrimSpace(line))
			if err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") && filepath.IsAbs(u.Path) {
				paths = append(paths, u.Path)
			}
		}
		if files := clipboardFiles(paths); len(files) != 0 {
			return files, nil
		}
	}
	return nil, nil
}

func (c *x11Clipboard) readText(offered map[xproto.Atom]bool) ([]clip.Part, error) {
	var parts []clip.Part
	for _, spec := range x11Formats {
		if spec.mime == clip.PNG {
			continue
		}
		for _, name := range spec.targets {
			data, err := c.readTarget(name, offered)
			if err != nil {
				return nil, err
			}
			if len(data) != 0 {
				parts = append(parts, clip.Part{Format: spec.mime, Data: data})
				break
			}
		}
	}
	return parts, nil
}

func (c *x11Clipboard) readImage(offers []imagecapture.Offer, atoms []xproto.Atom) (*clip.Part, error) {
	// TARGETS exposes offered atoms but does not establish preference order.
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: offers, Supported: []string{clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF},
	})
	if decision.Action == imagecapture.Reject {
		return nil, &imagecapture.Error{Code: decision.Code}
	}
	if decision.Action == imagecapture.None {
		return nil, nil
	}
	data, err := c.readLimited(atoms[decision.Rank], 8, decision.MaxBytes)
	if err != nil {
		return nil, err
	}
	if code := imagecapture.ValidateComplete(decision.MIME, bytes.NewReader(data), int64(len(data))); code != "" {
		return nil, &imagecapture.Error{Code: code}
	}
	return &clip.Part{Format: decision.MIME, Data: data}, nil
}

func writeX11Clipboard(s clip.Snapshot) error {
	c, err := openX11Clipboard()
	if err != nil {
		return err
	}
	data := make(map[xproto.Atom][]byte)
	targets := c.atom("TARGETS")
	var offered []byte
	add := func(atom xproto.Atom, value []byte) {
		offset := len(offered)
		offered = append(offered, 0, 0, 0, 0)
		xgb.Put32(offered[offset:], uint32(atom))
		data[atom] = value
	}
	add(targets, nil)
	if len(s.Files) != 0 {
		var lines []string
		for _, f := range s.Files {
			u := url.URL{Scheme: "file", Path: f.Path}
			lines = append(lines, u.String())
		}
		add(c.atom("text/uri-list"), []byte(strings.Join(lines, "\r\n")+"\r\n"))
		add(c.atom("x-special/gnome-copied-files"), []byte("copy\n"+strings.Join(lines, "\n")))
	} else {
		for _, part := range s.Parts {
			matched := false
			for _, spec := range x11Formats {
				if spec.mime == part.Format {
					matched = true
					for _, target := range spec.targets {
						add(c.atom(target), part.Data)
					}
				}
			}
			if !matched {
				c.conn.Close()
				return &imagecapture.Error{Code: imagecapture.Unsupported}
			}
		}
	}
	if s.WriteMarker != "" {
		add(c.atom(writeMarkerFormat), []byte(s.WriteMarker))
	}
	data[targets] = offered
	err = xproto.SetSelectionOwnerChecked(c.conn, c.window, c.selection, xproto.TimeCurrentTime).Check()
	if err == nil && selectionOwner(c.conn) != c.window {
		err = errors.New("X11 clipboard ownership was lost")
	}
	if err != nil {
		c.conn.Close()
		return err
	}
	go c.serve(targets, data)
	return nil
}

type x11TransferKey struct {
	window   xproto.Window
	property xproto.Atom
}

type x11Transfer struct {
	target xproto.Atom
	data   []byte
	until  time.Time
}

func (c *x11Clipboard) serve(targets xproto.Atom, data map[xproto.Atom][]byte) {
	defer c.conn.Close()
	pending := make(map[x11TransferKey]x11Transfer)
	for {
		e, err := c.conn.WaitForEvent()
		if err != nil || e == nil {
			return
		}
		now := time.Now()
		for key, transfer := range pending {
			if now.After(transfer.until) {
				delete(pending, key)
			}
		}
		switch e := e.(type) {
		case xproto.SelectionClearEvent:
			return
		case xproto.SelectionRequestEvent:
			property := e.Property
			if property == 0 {
				property = e.Target
			}
			key := x11TransferKey{e.Requestor, property}
			payload, ok := data[e.Target]
			if !ok || c.publish(key, e.Target, targets, payload, pending) != nil {
				property = 0
			}
			reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: property}
			_ = xproto.SendEventChecked(c.conn, false, e.Requestor, 0, string(reply.Bytes())).Check()
		case xproto.PropertyNotifyEvent:
			key := x11TransferKey{e.Window, e.Atom}
			if transfer, ok := pending[key]; ok && e.State == xproto.PropertyDelete {
				n := min(c.chunkSize, len(transfer.data))
				err := c.setProperty(key, transfer.target, 8, transfer.data[:n])
				if n == 0 || err != nil {
					delete(pending, key)
				} else {
					transfer.data = transfer.data[n:]
					transfer.until = now.Add(5 * time.Second)
					pending[key] = transfer
				}
			}
		}
	}
}

func (c *x11Clipboard) publish(key x11TransferKey, target, targets xproto.Atom, payload []byte, pending map[x11TransferKey]x11Transfer) error {
	if target == targets {
		return c.setProperty(key, xproto.AtomAtom, 32, payload)
	}
	if len(payload) <= c.chunkSize {
		return c.setProperty(key, target, 8, payload)
	}
	if len(pending) >= 16 {
		return errors.New("too many X11 clipboard transfers")
	}
	err := xproto.ChangeWindowAttributesChecked(c.conn, key.window, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check()
	if err != nil {
		return err
	}
	hint := make([]byte, 4)
	xgb.Put32(hint, uint32(len(payload)))
	if err := c.setProperty(key, c.incr, 32, hint); err != nil {
		return err
	}
	pending[key] = x11Transfer{target: target, data: payload, until: time.Now().Add(5 * time.Second)}
	return nil
}

func (c *x11Clipboard) setProperty(key x11TransferKey, kind xproto.Atom, format uint8, payload []byte) error {
	return xproto.ChangePropertyChecked(c.conn, xproto.PropModeReplace, key.window, key.property, kind,
		format, uint32(len(payload))/(uint32(format)/8), payload).Check()
}
