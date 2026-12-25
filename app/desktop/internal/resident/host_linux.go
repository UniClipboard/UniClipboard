package resident

import (
	"os"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

var (
	eventThread atomic.Int64
	wake        = make(chan struct{}, 1)
	ending      bool
)

// Tray and desktop portal events arrive over D-Bus. No GTK application or
// display connection is needed to serve the resident role on Wayland.
func runPlatform() error {
	eventThread.Store(int64(unix.Gettid()))
	defer eventThread.Store(0)
	// Release grabs on a live connection before closing the X event reader.
	defer func() {
		if keyboard != nil {
			keyboard.conn.Close()
			keyboard = nil
		}
	}()
	ready()
	for !ending {
		<-wake
		drain()
	}
	return nil
}

func wakePlatform() {
	select {
	case wake <- struct{}{}:
	default:
	}
}
func stopPlatform()      { ending = true }
func onMainThread() bool { return int64(unix.Gettid()) == eventThread.Load() }

func PreferredLanguages() []string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(name)
		if v == "" {
			continue
		}
		if v == "POSIX" || v == "C" || strings.HasPrefix(v, "C.") {
			return nil
		}
		var tags []string
		for tag := range strings.SplitSeq(os.Getenv("LANGUAGE"), ":") {
			if tag != "" {
				tags = append(tags, tag)
			}
		}
		return append(tags, v)
	}
	return nil
}

// The desktop shell styles the menu. The tray icon observes the panel palette.
func SetAppearance(string) {}
