// Package releaseinfo exposes immutable build identity without starting a host.
package releaseinfo

import (
	"encoding/json"
	"fmt"
	"io"
)

// The packager sets these values from release/products.toml using -ldflags.
// Only release packagers opt into the production profile namespace.
// A version stamp alone must never grant access to released user data.
var BuildMode = "development"

var Version = "dev"
var BuildNumber = "0"
var Source = "unknown"

// Print handles version requests before configuration, telemetry or GUI startup.
func Print(out io.Writer, program, product string, args []string, syncCompatibilityVersion uint32) bool {
	if len(args) == 0 || (args[0] != "version" && args[0] != "--version") {
		return false
	}
	if len(args) == 2 && args[1] == "--json" {
		identity := map[string]any{"program": program, "product": product, "version": Version, "build_number": BuildNumber, "source_sha": Source}
		if syncCompatibilityVersion != 0 {
			identity["sync_compat_version"] = syncCompatibilityVersion
		}
		_ = json.NewEncoder(out).Encode(identity)
	} else {
		_, _ = fmt.Fprintf(out, "%s %s (%s)\n", program, Version, BuildNumber)
	}
	return true
}
