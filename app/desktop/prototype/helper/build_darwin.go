// Command helper builds an isolated macOS development bundle from the repository
// root. Signing uses no developer identity and does not touch the user keychain.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const info = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>unic-desktop</string>
<key>CFBundleIdentifier</key><string>org.uniclipboard.prototype.helper</string>
<key>CFBundleIconFile</key><string>icon.icns</string>
<key>CFBundleDevelopmentRegion</key><string>en</string>
<key>CFBundleDisplayName</key><string>Unic Helper Study</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleName</key><string>Unic Helper Study</string>
<key>CFBundleVersion</key><string>1</string>
<key>CFBundleShortVersionString</key><string>1.0</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>LSUIElement</key><true/>
<key>NSHighResolutionCapable</key><true/>
<key>NSBonjourServices</key><array><string>_uniclip._tcp</string></array>
<key>NSLocalNetworkUsageDescription</key><string>Discover your devices and sync clipboard content over your local network.</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
</dict></plist>
`

func main() {
	out := flag.String("out", os.Getenv("DEVLOOP_RESOURCE_OUT"), "output directory")
	fixture := flag.Bool("fixture", false, "enable the named pasteboard in unicd for private E2E profiles")
	reference := flag.Bool("reference", false, "build the ordinary single-image desktop for comparison")
	regular := flag.Bool("also-regular", false, "also sign a regular bundle with the same Helper in the regular subdirectory")
	flag.Parse()
	if *out == "" || flag.NArg() != 0 || (*reference && !*fixture) || (*regular && (!*fixture || *reference)) {
		flag.Usage()
		os.Exit(2)
	}
	if err := build(*out, *fixture, *reference, *regular); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(command string, args ...string) error {
	cmd := exec.Command(command, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func build(out string, fixture, reference, regular bool) error {
	if err := assemble(out, fixture, reference, ""); err != nil || !regular {
		return err
	}
	return assemble(filepath.Join(out, "regular"), false, false, filepath.Join(out, "Unic Helper Study.app", "Contents"))
}

// Keep the resources and the original updater entry point in sync with
// tools/package/desktop.py. A development build has no release identity.
func bundleResources(contents string) error {
	resources := filepath.Join(contents, "Resources")
	licenses := filepath.Join(resources, "licenses")
	if err := os.MkdirAll(licenses, 0o755); err != nil {
		return err
	}
	if err := run("/bin/cp", "LICENSE", "app/desktop/internal/appicons/icon.icns", resources); err != nil {
		return err
	}
	const assets = "app/desktop/boardui/assets/"
	if err := run("/bin/cp", assets+"BOARDUI-MIT.txt", assets+"Inter-OFL.txt", assets+"REMIX-LICENSE.txt", licenses); err != nil {
		return err
	}
	return os.Symlink("unic-desktop", filepath.Join(contents, "MacOS", "gui-go"))
}

func assemble(out string, fixture, reference bool, existing string) error {
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	bundle := filepath.Join(out, "Unic Helper Study.app")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		return err
	}
	bin := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(info), 0o644); err != nil {
		return err
	}
	for _, name := range []string{"unic", "unicd"} {
		args := []string{"build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", filepath.Join(bin, name)}
		if name == "unicd" && fixture {
			args = append(args, "-tags", "unic_e2e")
		}
		if err := run("go", append(args, "./app/service/cmd/"+name)...); err != nil {
			return err
		}
		if err := run("/usr/bin/codesign", "--sign", "-", "--force", "--timestamp=none", filepath.Join(bin, name)); err != nil {
			return err
		}
	}
	const linker = "-s -w -X 'github.com/uniclipboard/unic/app/desktop/internal/desktophost.AppName=Unic Helper Study'"
	switch {
	case reference:
		if err := run("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", linker, "-o", filepath.Join(bin, "unic-desktop"), "./app/desktop/cmd/unic-desktop"); err != nil {
			return err
		}
	case existing != "":
		if err := run("/bin/cp", filepath.Join(existing, "MacOS", "unic-desktop"), filepath.Join(existing, "MacOS", "unic-helper"), bin); err != nil {
			return err
		}
		resources := filepath.Join(bundle, "Contents", "Resources")
		if err := os.MkdirAll(resources, 0o755); err != nil {
			return err
		}
		if err := run("/bin/cp", filepath.Join(existing, "Resources", "unic-desktop.roles"), resources); err != nil {
			return err
		}
	default:
		if err := run("go", "run", "./app/desktop/build", "-out", bin, "-ldflags", linker); err != nil {
			return err
		}
	}
	if err := bundleResources(filepath.Join(bundle, "Contents")); err != nil {
		return err
	}
	if err := run("/usr/bin/codesign", "--sign", "-", "--force", "--timestamp=none", bundle); err != nil {
		return err
	}
	if err := run("/usr/bin/codesign", "--verify", "--strict", "--deep", bundle); err != nil {
		return err
	}
	return nil
}
