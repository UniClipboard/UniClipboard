package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"

	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

const (
	daemonLogName     = "desktop-daemon.log"
	daemonLogBackup   = daemonLogName + ".1"
	maxDaemonLogBytes = 2 << 20
)

// Keep the output pipe in unicd so a detached generation can keep rotating logs.
// The runtime's original stderr stays independent of the Go pipe reader on a crash.
func startDesktopDaemonLog(mode servicelifecycle.Mode) (func(), error) {
	dir, err := paths.Dir()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	output := daemonLog{root: root, lock: lockedfile.MutexAt(filepath.Join(dir, daemonLogName+".lock"))}
	if err := output.start(mode); err != nil {
		_ = root.Close()
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = root.Close() }()
		defer func() { _ = reader.Close() }()
		buf := make([]byte, 32<<10)
		for {
			n, err := reader.Read(buf)
			if n > 0 {
				// Keep draining if the log becomes unwritable during this generation.
				_ = output.append(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	os.Stdout, os.Stderr = writer, writer
	log.SetOutput(writer)
	return func() {
		_ = writer.Close()
		<-done
	}, nil
}

type daemonLog struct {
	root *os.Root
	lock *lockedfile.Mutex
}

func (l daemonLog) start(mode servicelifecycle.Mode) error {
	unlock, err := l.lock.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	for _, name := range []string{daemonLogName, daemonLogBackup} {
		size, err := l.size(name)
		if err != nil {
			return err
		}
		if size > maxDaemonLogBytes {
			f, err := l.root.OpenFile(name, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			if err := errors.Join(f.Truncate(maxDaemonLogBytes), f.Close()); err != nil {
				return err
			}
		}
	}
	line := fmt.Appendf(nil, "%s [desktop] starting unicd mode=%s v=%s\n", time.Now().UTC().Format(time.RFC3339), mode, releaseinfo.Version)
	return l.write(line)
}

func (l daemonLog) append(p []byte) error {
	unlock, err := l.lock.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	return l.write(p)
}

func (l daemonLog) write(p []byte) error {
	size, err := l.size(daemonLogName)
	if err != nil {
		return err
	}
	if size+int64(len(p)) > maxDaemonLogBytes {
		if err := l.root.Rename(daemonLogName, daemonLogBackup); err != nil {
			return err
		}
	}
	f, err := l.root.OpenFile(daemonLogName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(p)
	return errors.Join(err, f.Close())
}

func (l daemonLog) size(name string) (int64, error) {
	info, err := l.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("expected a regular daemon log file")
	}
	return info.Size(), nil
}
