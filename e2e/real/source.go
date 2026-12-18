package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/e2e/sourcecapture"
)

type sourceIdentity = sourcecapture.Identity

func command(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	b, err := cmd.CombinedOutput()
	if err != nil {
		return b, fmt.Errorf("%s command failed", filepath.Base(name))
	}
	return b, nil
}

func freezeSource(ctx context.Context, root, dest string, extraPaths ...string) (sourceIdentity, error) {
	inputs := []string{"engine", "internal", "plugin", "plugins", "app/service", "e2e/real", "e2e/realconfig", "e2e/sourcecapture", "e2e/testderp"}
	return sourcecapture.Capture(ctx, root, dest, nil, append(inputs, extraPaths...))
}

func checkSnapshot(root string, s sourceIdentity) error {
	return sourcecapture.Check(root, s)
}

func buildTarget(ctx context.Context, source, dir, osName, arch string, products bool) (map[string]string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	env := []string{}
	for _, s := range os.Environ() {
		if !strings.HasPrefix(s, "GOOS=") && !strings.HasPrefix(s, "GOARCH=") && !strings.HasPrefix(s, "CGO_ENABLED=") && !strings.HasPrefix(s, "GOFLAGS=") && !strings.HasPrefix(s, "GOWORK=") {
			env = append(env, s)
		}
	}
	env = append(env, "GOOS="+osName, "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	suffix := ""
	if osName == "windows" {
		suffix = ".exe"
	}
	targets := map[string]string{"unic-e2e-worker": "./e2e/real"}
	if products {
		targets["unic"] = "./app/service/cmd/unic"
		targets["unicd"] = "./app/service/cmd/unicd"
	}
	hashes := map[string]string{}
	for _, name := range []string{"unic-e2e-worker", "unic", "unicd"} {
		pkg, ok := targets[name]
		if !ok {
			continue
		}
		path := filepath.Join(dir, name+suffix)
		if b, err := command(ctx, source, env, "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", path, pkg); err != nil {
			_ = os.WriteFile(filepath.Join(dir, "build-"+name+".log"), b, 0600)
			return nil, fmt.Errorf("build_failed_%s_%s_%s", osName, arch, name)
		}
		sha, _, err := fileSHA(path)
		if err != nil {
			return nil, err
		}
		hashes[name+suffix] = sha
	}
	return hashes, nil
}
