//go:build darwin && !ios

package macagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// Session observes the lifetime of one process. The service closes the
// writer on exit, even after a crash. Never signal a launchd PID by number.
type Session struct {
	PID  int
	Exit *os.File
}

var loadServiceManagement = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	return err
})

func (i installation) register() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := loadServiceManagement(); err != nil {
		return err
	}
	pool := send(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer send(pool, "drain")
	job := send(objc.ID(objc.GetClass("SMAppService")), "agentServiceWithPlistName:", ns(i.label+".plist"))
	if job == 0 {
		return errors.New("desktop launch agent unavailable")
	}
	const (
		enabled  = 1
		approval = 2
	)
	status := send(job, "status")
	if status != enabled && status != approval {
		var cause objc.ID
		send(job, "registerAndReturnError:", &cause)
		status = send(job, "status")
	}
	switch status {
	case enabled:
		return nil
	case approval:
		return servicelaunch.ErrBackgroundApproval
	default:
		return errors.New("could not register the UniClipboard background service")
	}
}

// Start returns nil only when this installation/profile has no bundled job.
// An approval or activation failure must not fall back to a child process.
func Start(ctx context.Context, executable, dir, socket string, owner *os.File, trace bool) (*Session, error) {
	i, err := locate(executable)
	if err != nil || i.label == "" || dir != i.directory || socket != filepath.Join(dir, "unic.sock") {
		return nil, err
	}
	req, err := i.requirement("unicd")
	if err != nil {
		return nil, err
	}
	x, err := loadXPC()
	if err != nil {
		return nil, err
	}
	if err := i.register(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn := x.create(i.label, 0, 0)
	if conn == 0 {
		return nil, errors.New("cannot connect to Desktop launch agent")
	}
	defer x.release(conn)
	defer x.cancel(conn)
	if x.require(conn, req) != 0 {
		return nil, errors.New("invalid service signing requirement")
	}
	x.handle(conn, func(uintptr) {})
	msg := x.message()
	defer x.release(msg)
	x.setString(msg, "profile", i.profileKey())
	x.setString(msg, "version", releaseinfo.Version)
	x.setBool(msg, "trace", trace)
	x.setBool(msg, "owned", owner != nil)
	if owner != nil {
		x.setFD(msg, "owner", int32(owner.Fd()))
	}
	result := make(chan *Session)
	finished := make(chan struct{})
	defer close(finished)
	handler := objc.NewBlock(func(_ objc.Block, reply uintptr) {
		var session *Session
		if x.kind(reply) == x.dictionary && x.uid(conn) == uint32(os.Geteuid()) {
			if pid := int(x.pid(conn)); pid > 0 {
				if exit, err := x.file(reply, "exit"); err == nil {
					session = &Session{PID: pid, Exit: exit}
				}
			}
		}
		select {
		case result <- session:
		case <-finished:
			if session != nil {
				_ = session.Exit.Close()
			}
		}
	})
	defer handler.Release()
	x.request(conn, msg, 0, handler)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case session := <-result:
		if session == nil {
			return nil, errors.New("desktop launch agent did not accept activation")
		}
		return session, nil
	}
}
