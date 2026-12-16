package profilewatch

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/unix"
)

// FileWatcher watches one profile file. fsnotify's kqueue directory backend
// opens every sibling, including inactive SQLite catalogues, on every rescan.
// Watch the directory vnode for replacements and the file for in-place writes.
type FileWatcher struct {
	Events    chan fsnotify.Event
	Errors    chan error
	queue     int
	dir       int
	file      int
	done      chan struct{}
	closeOnce sync.Once
}

func WatchFile(name string) (*FileWatcher, error) {
	q, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(q)
	w := &FileWatcher{queue: q, dir: -1, file: -1, Events: make(chan fsnotify.Event, 1), Errors: make(chan error, 1), done: make(chan struct{})}
	w.dir, err = w.watch(filepath.Dir(name), unix.NOTE_WRITE|unix.NOTE_RENAME|unix.NOTE_DELETE)
	if err == nil {
		err = w.change(unix.Kevent_t{Filter: unix.EVFILT_USER, Flags: unix.EV_ADD | unix.EV_CLEAR})
	}
	if err == nil {
		_, err = w.rebind(name)
	}
	if err != nil {
		w.release()
		return nil, err
	}
	go w.run(name)
	return w, nil
}

func (w *FileWatcher) change(e unix.Kevent_t) error {
	for {
		_, err := unix.Kevent(w.queue, []unix.Kevent_t{e}, nil, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func (w *FileWatcher) watch(path string, flags uint32) (int, error) {
	fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if err = w.change(unix.Kevent_t{Ident: uint64(fd), Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: flags}); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func (w *FileWatcher) rebind(name string) (bool, error) {
	var current, prev unix.Stat_t
	err := unix.Stat(name, &current)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return false, err
	}
	if w.file >= 0 {
		if !missing && unix.Fstat(w.file, &prev) == nil && prev.Dev == current.Dev && prev.Ino == current.Ino {
			return false, nil
		}
		_ = unix.Close(w.file)
		w.file = -1
	} else if missing {
		return false, nil
	}
	if missing {
		return true, nil
	}
	w.file, err = w.watch(name, unix.NOTE_WRITE|unix.NOTE_ATTRIB|unix.NOTE_RENAME|unix.NOTE_DELETE|unix.NOTE_EXTEND|unix.NOTE_REVOKE)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return true, err
}

func (w *FileWatcher) run(name string) {
	defer close(w.done)
	defer close(w.Events)
	defer close(w.Errors)
	var events [3]unix.Kevent_t
	for {
		n, err := unix.Kevent(w.queue, nil, events[:], nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			select {
			case w.Errors <- err:
			default:
			}
			return
		}
		changed := false
		for _, e := range events[:n] {
			if e.Filter == unix.EVFILT_USER {
				return
			}
			changed = changed || int(e.Ident) == w.file
		}
		replaced, err := w.rebind(name)
		if err != nil {
			select {
			case w.Errors <- err:
			default:
			}
		}
		if changed || replaced || err != nil {
			select {
			case w.Events <- fsnotify.Event{Name: name, Op: fsnotify.Write}:
			default:
			}
		}
	}
}

func (w *FileWatcher) release() {
	if w.file >= 0 {
		_ = unix.Close(w.file)
	}
	if w.dir >= 0 {
		_ = unix.Close(w.dir)
	}
	_ = unix.Close(w.queue)
}

func (w *FileWatcher) Close() error {
	w.closeOnce.Do(func() {
		_ = w.change(unix.Kevent_t{Filter: unix.EVFILT_USER, Fflags: unix.NOTE_TRIGGER})
		<-w.done
		w.release()
	})
	return nil
}
