package mobile

import (
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/observability"
)

// Startup is the main application's initial launch. Native extensions do not create one.
type Startup struct {
	attempt *observability.StartupAttempt
}

// BeginStartup carries the time already spent in the native launcher into the
// startup recorder. The recorder checks the same preference as the Engine exporter.
func BeginStartup(dataDir string, elapsedMS int64) *Startup {
	cfg := observability.Default()
	if dataDir == "" || elapsedMS < 0 || elapsedMS > int64((24*time.Hour)/time.Millisecond) {
		return nil
	}
	pref := filepath.Join(dataDir, "mobile-telemetry.json")
	attempt := observability.BeginStartup(dataDir, "mobile", observability.ProductVersion,
		time.Duration(elapsedMS)*time.Millisecond, func() bool {
			return cfg.Telemetry.Metrics.Enabled && mobileTelemetryEnabled(pref)
		})
	return &Startup{attempt: attempt}
}

// SetPhase advances the measured launch phase.
func (s *Startup) SetPhase(phase string) {
	s.attempt.Phase(phase)
}

// SetKind classifies the launch independently of its phase.
func (s *Startup) SetKind(kind string) {
	s.attempt.Kind(kind)
}

// Finish records Home readiness or an observed startup failure once.
func (s *Startup) Finish(code string) {
	if code == "" {
		s.attempt.Finish(nil)
		return
	}
	s.attempt.Finish(&engine.Error{Code: engineapi.Code(code)})
}
