// Package texttoolsfixture assembles an offline installation of the sample Go plugin.
package texttoolsfixture

import (
	"bytes"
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

	"github.com/uniclipboard/unic/plugins/examples/texttools"
)

// Install stages the example with the same digest and platform checks as an
// installed Go plugin. The caller controls enablement through the service config.
func Install(ctx context.Context, root, home string) (string, error) {
	spec := texttools.New().Spec()
	const module = "github.com/uniclipboard/unic"
	const pkg = "./plugins/examples/texttools/cmd/texttools"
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
	cmd := exec.CommandContext(ctx, "go", "build", "-o", executable, pkg)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build text tools example: %w\n%s", err, out)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		return "", err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(binary))
	var manifest bytes.Buffer
	err = toml.NewEncoder(&manifest).Encode(map[string]any{
		"manifest_version": 1, "kind": "go", "name": "Text Tools",
		"id": spec.ID, "version": spec.Version, "api_version": spec.APIVersion,
		"capabilities": spec.Capabilities, "actions": spec.Actions,
		"module": module, "package": pkg,
	})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(versionDir, "spec.toml"), manifest.Bytes(), 0600); err != nil {
		return "", err
	}
	lock, err := json.Marshal(map[string]any{spec.ID: map[string]any{
		"commit": commit, "version": spec.Version, "api_version": spec.APIVersion,
		"manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(manifest.Bytes())),
		"sha256":          digest, "goos": runtime.GOOS, "goarch": runtime.GOARCH, "source": "fixture",
	}})
	if err != nil {
		return "", err
	}
	return digest, os.WriteFile(filepath.Join(installed, "installed.lock"), lock, 0600)
}
