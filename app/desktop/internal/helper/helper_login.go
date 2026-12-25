//go:build linux || windows

package helper

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"sync"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// The public launcher owns login registration on these platforms. Private
// profiles never change the login item of a default installation.
func loginApply(ctx context.Context, dir string) func(bool, bool) (bool, error) {
	if os.Getenv("UNIC_DESKTOP_PROFILE_KIND") != "default" {
		return host.LoginRegistration(dir, nil, nil).Apply
	}

	var mu sync.Mutex
	return func(_ bool, retry bool) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		path, err := desktopprocess.Executable(desktopprocess.GUI)
		if err != nil {
			return false, err
		}
		action := "sync"
		if retry {
			action = "retry"
		}
		run, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(run, path, host.LoginCommand, action)
		servicelaunch.ConfigureProcess(cmd)
		data, err := cmd.Output()
		var enabled bool
		if decodeErr := json.Unmarshal(data, &enabled); err == nil {
			err = decodeErr
		}
		return enabled, err
	}
}
