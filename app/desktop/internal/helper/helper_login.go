//go:build unic_split && (linux || windows)

package helper

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

func init() {
	launcherLogin = func(ctx context.Context) func(bool, bool) (bool, error) {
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
}
