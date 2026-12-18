package desktophost

import (
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

const StartupEnv = "UNIC_DESKTOP_STARTUP_TOKEN"

type StartupRequest struct {
	Elapsed time.Duration `json:"elapsed_ns"`
}

type StartupActivation struct {
	Action string `json:"action"`
	Token  string `json:"token"`
}

type StartupActivationReply struct {
	Claimed bool `json:"claimed"`
	Ready   bool `json:"ready"`
}

type StartMode string

const (
	StartNormally StartMode = ""
	FinishSetup   StartMode = "finish-setup"
	SkipMigration StartMode = "skip-migration"
)

type RuntimeStartup struct {
	Mode  StartMode `json:"mode"`
	Token string    `json:"token"`
	Kind  string    `json:"kind"`
}

type StartupUpdate struct {
	Token  string `json:"token"`
	Stage  string `json:"stage,omitempty"`
	Result string `json:"result,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

func StartupEnabled(settings *config.Manager) bool {
	if settings == nil {
		return false
	}
	current := settings.Current()
	return current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
}

func StartupKind(flow *setupflow.Flow) string {
	if flow.MigrationPending() || flow.Required() && flow.State().Source != "" {
		return "migration"
	}
	if flow.Required() {
		return "setup"
	}
	return "normal"
}

func StartupPermission(dir string) func() bool {
	path := filepath.Join(dir, "config.toml")
	return func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		current, err := config.Parse(data)
		return err == nil && current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
	}
}
