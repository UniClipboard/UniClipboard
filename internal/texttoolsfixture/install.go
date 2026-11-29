// Package texttoolsfixture assembles an offline installation of the sample Go plugin.
package texttoolsfixture

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
)

// Install stages the example with the same digest and platform checks as an
// installed Go plugin. The caller controls enablement through the service config.
func Install(ctx context.Context, root, home string) (string, error) {
	exampleDir := filepath.Join(root, "plugins", "examples", "texttools")
	manifest, err := os.ReadFile(filepath.Join(exampleDir, "spec.toml"))
	if err != nil {
		return "", err
	}
	var spec struct {
		ID, Version, Package string
		APIVersion           int `toml:"api_version"`
	}
	if err := toml.Unmarshal(manifest, &spec); err != nil {
		return "", err
	}
	commit := strings.Repeat("0", 40)
	installed := filepath.Join(home, "plugins", "installed")
	versionDir := filepath.Join(installed, spec.ID, commit)
	bin := filepath.Join(versionDir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		return "", err
	}
	executable := filepath.Join(bin, "plugin")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", executable, spec.Package)
	cmd.Dir = exampleDir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build text tools example: %w\n%s", err, out)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		return "", err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(binary))
	if err := os.WriteFile(filepath.Join(versionDir, "spec.toml"), manifest, 0600); err != nil {
		return "", err
	}
	lock, err := json.Marshal(map[string]any{spec.ID: map[string]any{
		"commit": commit, "version": spec.Version, "api_version": spec.APIVersion,
		"manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(manifest)),
		"sha256":          digest, "goos": runtime.GOOS, "goarch": runtime.GOARCH, "source": "fixture",
	}})
	if err != nil {
		return "", err
	}
	return digest, os.WriteFile(filepath.Join(installed, "installed.lock"), lock, 0600)
}
