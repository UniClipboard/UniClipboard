// Package observability owns bounded, configurable client diagnostics. Business
// callers only enqueue fixed data; workers own all file and network I/O.
package observability

import (
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/diagnostics"
)

type Logging = diagnostics.Logging
type Logs = diagnostics.Logs
type Metrics = diagnostics.Metrics
type Traces = diagnostics.Traces
type Analytics = diagnostics.Analytics
type Telemetry = diagnostics.Telemetry

type Config struct {
	Logging   Logging
	Telemetry Telemetry
}

func Default() Config {
	return Config{Logging: Logging{Level: "info"}, Telemetry: Telemetry{Enabled: true, Endpoint: releaseEndpoint(), Logs: Logs{Enabled: true, Level: "warn"}, Metrics: Metrics{Enabled: true}, Analytics: Analytics{Enabled: true}, Traces: Traces{Enabled: true}}}
}
func Level(s string) (slog.Level, bool) {
	switch s {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	}
	return 0, false
}
func (c Config) Validate() error {
	if _, ok := Level(c.Logging.Level); !ok {
		return errors.New("logging.level: expected debug, info, warn or error")
	}
	if _, ok := Level(c.Telemetry.Logs.Level); !ok {
		return errors.New("telemetry.logs.level: expected debug, info, warn or error")
	}
	if c.Telemetry.Endpoint == "" {
		return nil
	}
	u, err := url.Parse(c.Telemetry.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/" && u.Path != "/i" && u.Path != "/i/") || u.RawPath != "" || strings.ContainsAny(c.Telemetry.Endpoint, "\r\n#?") {
		return errors.New("telemetry.endpoint: expected an HTTPS base URL with optional /i base path and without credentials, query or fragment")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("telemetry.endpoint: invalid port")
		}
	}
	return nil
}

type LevelState = diagnostics.LevelState
type LogLevelState = diagnostics.LogLevelState
type SignalState = diagnostics.SignalState
type AnalyticsState = diagnostics.AnalyticsState
type TelemetryState = diagnostics.TelemetryState

type override struct {
	level    string
	deadline time.Time
	timer    *time.Timer
}

var releaseVersionPattern = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

func safeVersion(v string) string {
	if len(v) > 64 || !releaseVersionPattern.MatchString(v) {
		return "dev"
	}
	return v
}

func normalizeProduct(product string) string {
	switch product {
	case "cli", "desktop", "mobile":
		return product
	default:
		return "cli"
	}
}
