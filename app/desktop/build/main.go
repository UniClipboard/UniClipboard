// Command build produces the Desktop launcher, resident Helper and their signed
// pairing receipt. Run from the repository root on the build host.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopimage"
)

//go:embed macos-min.txt
var macOSMinimum string

type build struct {
	out, target, arch, linker, tags string
	race                            bool
}

func main() {
	var b build
	flag.StringVar(&b.out, "out", "dist", "installation binary directory")
	flag.StringVar(&b.target, "os", runtime.GOOS, "target GOOS")
	flag.StringVar(&b.arch, "arch", runtime.GOARCH, "target GOARCH")
	flag.StringVar(&b.linker, "ldflags", "-s -w", "linker flags for both images")
	flag.StringVar(&b.tags, "tags", "", "additional shared build tags")
	flag.BoolVar(&b.race, "race", false, "build both images with the race detector")
	flag.Parse()
	if flag.NArg() != 0 || b.out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := b.run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (b build) run() error {
	switch b.target {
	case "linux", "windows":
	case "darwin":
		if runtime.GOOS != "darwin" {
			return errors.New("macOS builds require codesign on macOS")
		}
	default:
		return errors.New("unsupported Desktop target")
	}
	if err := os.MkdirAll(b.out, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(b.out, ".desktop-build-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	overlays, err := desktopAssets(tmp, b.target)
	if err != nil {
		return err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	b.linker += " -X github.com/uniclipboard/unic/app/desktop/internal/desktopprocess.pairPublicKey=" + hex.EncodeToString(public)
	names := desktopimage.Names(b.target)
	var digests []byte
	for index, name := range names {
		path := filepath.Join(tmp, name)
		overlay := overlays.desktop
		if index == 1 {
			overlay = overlays.helper
		}
		if err := b.compile(path, overlay, index == 1); err != nil {
			return err
		}
		sum, err := buildHash(path, b.target)
		if err != nil {
			return fmt.Errorf("seal %s: %w", name, err)
		}
		digests = append(digests, sum...)
	}
	receipt := desktopimage.ReceiptPath(b.out, b.target)
	if err := os.MkdirAll(filepath.Dir(receipt), 0o755); err != nil {
		return err
	}
	signed := filepath.Join(tmp, desktopimage.Receipt)
	if err := os.WriteFile(signed, ed25519.Sign(private, digests), 0o644); err != nil {
		return err
	}
	for _, name := range names {
		if err := os.Rename(filepath.Join(tmp, name), filepath.Join(b.out, name)); err != nil {
			return err
		}
	}
	return os.Rename(signed, receipt)
}

func buildHash(path, target string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	_, code, err := desktopimage.Digests(file, target)
	return code, err
}

func (b build) compile(path, overlay string, helper bool) error {
	entry := "./app/desktop/cmd/unic-desktop"
	tags := "unic_split"
	if b.tags != "" {
		tags += "," + b.tags
	}
	args := []string{"build", "-buildvcs=false", "-trimpath", "-overlay", overlay, "-ldflags", strings.TrimSpace(b.linker)}
	if b.race {
		args = append(args, "-race")
	}
	if helper {
		entry = "./app/desktop/cmd/unic-helper"
		tags += ",unic_client,mygo_nowebview,mygo_noinspector"
	}
	args = append(args, "-tags", tags, "-o", path, entry)
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS="+b.target, "GOARCH="+b.arch)
	if b.target == "darwin" || b.race {
		cmd.Env = append(cmd.Env, "CGO_ENABLED=1")
	} else {
		cmd.Env = append(cmd.Env, "CGO_ENABLED=0")
	}
	if b.target == "darwin" {
		// Explicit flags key the Go cache. The environment variable alone
		// can reuse native objects built for a newer deployment target.
		minimum := strings.TrimSpace(macOSMinimum)
		cmd.Env = append(cmd.Env, "MACOSX_DEPLOYMENT_TARGET="+minimum)
		for _, key := range []string{"CGO_CFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS"} {
			flags := os.Getenv(key)
			if flags == "" {
				flags = "-O2 -g"
			}
			flags += " -mmacosx-version-min=" + minimum
			if key != "CGO_LDFLAGS" {
				flags += " -Werror=unguarded-availability-new"
			}
			cmd.Env = append(cmd.Env, key+"="+flags)
		}
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	if b.target == "darwin" {
		// Establish a signature slot on both Intel and Apple Silicon before
		// sealing. The release stage signs nested code before the bundle.
		sign := exec.Command("/usr/bin/codesign", "--sign", "-", "--force", "--timestamp=none", path)
		sign.Stderr = os.Stderr
		return sign.Run()
	}
	return nil
}
