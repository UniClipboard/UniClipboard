//go:build darwin && !ios

package macagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// Activation contains only the already authenticated launcher's lifetime
// handles. Neither a path nor an environment map is accepted over XPC.
type Activation struct {
	Owner *os.File
	exit  *os.File
}

func (a *Activation) Close() {
	if a.Owner != nil {
		_ = a.Owner.Close()
	}
	_ = a.exit.Close()
}

// Accept consumes one initial activation. Existing generations are borrowed
// exclusively over the local service socket under the profile transition lock.
func Accept(ctx context.Context) (*Activation, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	i, err := locate(executable)
	if err != nil {
		return nil, err
	}
	if i.label == "" || os.Getppid() != 1 {
		return nil, errors.New("launch agent requires a registered application")
	}
	req, err := i.requirement("unic-helper", "unic-desktop")
	if err != nil {
		return nil, err
	}
	x, err := loadXPC()
	if err != nil {
		return nil, err
	}
	const listener = 1
	conn := x.create(i.label, 0, listener)
	if conn == 0 {
		return nil, errors.New("cannot check in with launchd")
	}
	defer x.release(conn)
	defer x.cancel(conn)
	var once sync.Once
	started := make(chan *Activation)
	x.handle(conn, func(peer uintptr) {
		if x.kind(peer) != x.connection {
			return
		}
		if x.require(peer, req) != 0 {
			x.cancel(peer)
			return
		}
		x.handle(peer, func(msg uintptr) {
			if x.kind(msg) != x.dictionary || x.uid(peer) != uint32(os.Geteuid()) || x.stringFor(msg, "profile") != i.profileKey() {
				return
			}
			once.Do(func() {
				a, err := x.accept(peer, msg, i)
				if err != nil {
					return
				}
				select {
				case started <- a:
				case <-ctx.Done():
					a.Close()
				}
			})
		})
	})
	select {
	case a := <-started:
		return a, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (x *xpcAPI) accept(peer, msg uintptr, i installation) (*Activation, error) {
	reply := x.reply(msg)
	if reply == 0 {
		return nil, errors.New("invalid activation request")
	}
	defer x.release(reply)
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = read.Close() }()
	a := &Activation{exit: write}
	if x.boolFor(msg, "owned") {
		a.Owner, err = x.file(msg, "owner")
		if err != nil {
			a.Close()
			return nil, err
		}
	}
	env := map[string]string{
		"UNIC_HOME": i.directory, "UNIC_SOCK": filepath.Join(i.directory, "unic.sock"),
		"UNIC_DESKTOP_VERSION": x.stringFor(msg, "version"), servicelaunch.DesktopDaemonLogEnv: "1",
		"UNIC_DESKTOP_STARTUP_LOG": "0",
	}
	if x.boolFor(msg, "trace") {
		env["UNIC_DESKTOP_STARTUP_LOG"] = "1"
	}
	for key, value := range env {
		if err := os.Setenv(key, value); err != nil {
			a.Close()
			return nil, err
		}
	}
	x.setFD(reply, "exit", int32(read.Fd()))
	x.send(peer, reply)
	return a, nil
}
