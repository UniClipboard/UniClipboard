package downloadproxy

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Linux keeps GIO in the Desktop launcher so the standalone service and
// CLI need no ELF interpreter. Registration happens only at process init.
func RegisterUpdateResolver(resolve func(context.Context, *url.URL) ([]string, error)) {
	updateResolver = resolve
}

// LookupCommand is a private, non-UI launcher entry for service-owned checks.
const LookupCommand = "--resolve-update-proxy"

// LookupViaDesktop uses the same verified sibling as the background updater.
// Keep origins and proxy replies off the command line and out of diagnostics.
func LookupViaDesktop(ctx context.Context, program string, origin *url.URL) ([]string, error) {
	cmd := exec.CommandContext(ctx, program, LookupCommand)
	cmd.Stdin = strings.NewReader(origin.String())
	data, err := cmd.Output()
	var routes []string
	if err != nil || json.Unmarshal(data, &routes) != nil {
		return nil, ErrLookup
	}
	return routes, nil
}

// ServeLookup runs before profile setup or GUI startup.
func ServeLookup() error {
	// Never print proxy settings to a terminal or redirected log file.
	for _, stream := range []*os.File{os.Stdin, os.Stdout} {
		info, err := stream.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return ErrLookup
		}
	}
	return serveLookup(os.Stdin, os.Stdout)
}

func serveLookup(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil || len(data) > 4096 || updateResolver == nil {
		return ErrLookup
	}
	origin, err := url.Parse(string(data))
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil || string(data) != "https://"+origin.Host+"/" {
		return ErrLookup
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	routes, err := updateResolver(ctx, origin)
	if err != nil || ctx.Err() != nil || json.NewEncoder(out).Encode(routes) != nil {
		return ErrLookup
	}
	return nil
}
