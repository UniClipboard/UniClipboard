//go:build windows

package pluginproc

import (
	"os/exec"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/winjob"
)

// Each plugin runs inside its own job object with KILL_ON_JOB_CLOSE, so
// ending the job reclaims the whole process tree, and so does the host dying.
var jobs sync.Map // *exec.Cmd -> windows.Handle

func setProcAttrs(cmd *exec.Cmd) {}

// afterStart puts the started process in a new job. Best effort: without a job
// killTree falls back to ending the process alone.
func afterStart(cmd *exec.Cmd) {
	job, err := winjob.Attach(cmd.Process.Pid)
	if err != nil {
		return
	}
	jobs.Store(cmd, job)
}

// afterExit releases the job once the process has been reaped.
func afterExit(cmd *exec.Cmd) {
	if v, ok := jobs.LoadAndDelete(cmd); ok {
		_ = windows.CloseHandle(v.(windows.Handle)) // closing kills any survivors
	}
}

// killTree ends the plugin and everything in its job.
func killTree(cmd *exec.Cmd) {
	if v, ok := jobs.Load(cmd); ok {
		_ = windows.TerminateJobObject(v.(windows.Handle), 1)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
