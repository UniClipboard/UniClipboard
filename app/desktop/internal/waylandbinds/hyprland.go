package waylandbinds

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

// HyprlandStack owns temporary Lua bindings on the Helper main thread.
// The compositor sends events directly, without a shell or a Desktop launch.
type HyprlandStack struct {
	dir      string
	post     func(func())
	reset    func()
	events   net.Conn
	keys     map[string]hyprKey
	occupied []hyprBind
}

type hyprBind struct {
	Key, Submap string
	Modmask     int
}

type hyprKey struct {
	id   string
	fire func()
}

var errHyprBind = errors.New("shortcut unavailable on Hyprland")

func hyprDir() string {
	root, id := os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if !filepath.IsAbs(root) || !filepath.IsLocal(id) || id == "." || filepath.Base(id) != id {
		return ""
	}
	return filepath.Join(root, "hypr", id)
}

func NewHyprlandStack(post func(func()), reset func()) *HyprlandStack {
	dir := hyprDir()
	if dir == "" {
		return nil
	}
	return &HyprlandStack{dir: dir, post: post, reset: reset, keys: make(map[string]hyprKey)}
}

func hyprRequest(dir, request string) ([]byte, error) {
	const timeout = 150 * time.Millisecond
	deadline := time.Now().Add(timeout)
	c, err := net.DialTimeout("unix", filepath.Join(dir, ".socket.sock"), timeout)
	if err != nil {
		return nil, errHyprBind
	}
	defer func() { _ = c.Close() }()
	if c.SetDeadline(deadline) != nil {
		return nil, errHyprBind
	}
	if _, err = io.WriteString(c, request); err != nil {
		return nil, errHyprBind
	}
	data, err := io.ReadAll(io.LimitReader(c, 1<<20))
	if err != nil {
		return nil, errHyprBind
	}
	return data, nil
}

func hyprEval(dir, code string) bool {
	data, err := hyprRequest(dir, "/eval "+code)
	return err == nil && strings.TrimSpace(string(data)) == "ok"
}

func hyprChord(acc string) (string, int, error) {
	i := strings.LastIndexByte(acc, '+') + 1
	switch acc[i:] {
	case "left", "right", "up", "down":
		acc = acc[:i] + "arrow" + acc[i:]
	}
	chord, err := desktopkeys.Normalize(acc)
	if err != nil || strings.Contains(chord, " ") {
		return "", 0, errHyprBind
	}
	mods, key, ok := formatHyprlandCombo(chord)
	if !ok {
		return "", 0, errHyprBind
	}
	mask := 0
	parts := strings.Fields(mods)
	for _, m := range parts {
		mask |= map[string]int{"SHIFT": 1, "CTRL": 4, "ALT": 8, "SUPER": 64}[m]
	}
	return strings.Join(append(parts, key), " + "), mask, nil
}

func (h *HyprlandStack) Register(acc string, fire func()) error {
	chord, mask, err := hyprChord(acc)
	if err != nil {
		return err
	}
	if _, exists := h.keys[acc]; exists {
		return errHyprBind
	}
	// The coordinator unregisters the whole group before replacing it. Read
	// the compositor's bindings once per group, retaining no command strings.
	if h.events == nil {
		data, err := hyprRequest(h.dir, "j/binds")
		if err != nil || json.Unmarshal(data, &h.occupied) != nil {
			return errHyprBind
		}
	}
	key := chord[strings.LastIndexByte(chord, ' ')+1:]
	for _, b := range h.occupied {
		if b.Submap == "" && b.Modmask == mask && strings.EqualFold(b.Key, key) {
			return errHyprBind
		}
	}
	if h.events == nil {
		conn, err := net.DialTimeout("unix", filepath.Join(h.dir, ".socket2.sock"), 150*time.Millisecond)
		if err != nil {
			return errHyprBind
		}
		h.events = conn
		go h.listen(conn)
	}
	id := "unic_stack_" + rand.Text()
	h.keys[acc] = hyprKey{id, fire}
	if !hyprEval(h.dir, fmt.Sprintf(`%s=hl.bind(%q,hl.dsp.event(%q),{description="UniClipboard Floating Stack"});assert(%s and %s:is_enabled())`, id, chord, id, id, id)) {
		h.Unregister(acc)
		return errHyprBind
	}
	return nil
}

func (h *HyprlandStack) Unregister(acc string) {
	k, ok := h.keys[acc]
	if !ok {
		return
	}
	delete(h.keys, acc)
	if len(h.keys) == 0 {
		_ = h.events.Close()
		h.events = nil
		h.occupied = nil
	}
	// Remove by object identity. A chord-wide unbind could delete user bindings.
	hyprEval(h.dir, fmt.Sprintf("if %s then %s:remove(); %s=nil end", k.id, k.id, k.id))
}

func (h *HyprlandStack) listen(conn net.Conn) {
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "configreloaded>>") {
			break
		}
		id, ok := strings.CutPrefix(line, "custom>>unic_stack_")
		if !ok {
			continue
		}
		h.post(func() {
			if h.events != conn {
				return
			}
			for _, k := range h.keys {
				if k.id == "unic_stack_"+id {
					k.fire()
					return
				}
			}
		})
	}
	h.post(func() {
		if h.events == conn {
			h.reset()
		}
	})
}
