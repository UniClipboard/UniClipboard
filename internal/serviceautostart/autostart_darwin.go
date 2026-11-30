package serviceautostart

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func agentPath(dir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", label(dir)+".plist"), nil
}

func launchDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func agentDefinition(dir, target string) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString(xml.Header + "<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	out.WriteString("<plist version=\"1.0\"><dict><key>Label</key><string>" + label(dir) + "</string>")
	out.WriteString("<key>ProgramArguments</key><array>")
	for _, arg := range []string{target, "--login", dir} {
		out.WriteString("<string>")
		if err := xml.EscapeText(&out, []byte(arg)); err != nil {
			return nil, err
		}
		out.WriteString("</string>")
	}
	out.WriteString("</array><key>RunAtLoad</key><true/></dict></plist>\n")
	return out.Bytes(), nil
}

func readAgent(path, dir string) ([]byte, string, error) {
	raw, err := readEntry(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	var plist struct {
		Arguments []string `xml:"dict>array>string"`
	}
	if xml.Unmarshal(raw, &plist) == nil && len(plist.Arguments) == 3 {
		target := plist.Arguments[0]
		expected, err := agentDefinition(dir, target)
		if err == nil && filepath.IsAbs(target) && bytes.Equal(raw, expected) {
			return raw, target, nil
		}
	}
	return nil, "", errors.New("refusing to manage a LaunchAgent not created for this profile")
}

func launchDisabled(ctx context.Context, dir string) (bool, error) {
	output, err := command(ctx, "/bin/launchctl", "print-disabled", launchDomain())
	if err != nil {
		return false, fmt.Errorf("macOS user launchd domain is unavailable; run this command in a logged-in macOS session: %w", err)
	}
	key := "\"" + label(dir) + "\""
	for _, line := range strings.Split(string(output), "\n") {
		name, value, ok := strings.Cut(line, "=>")
		if ok && strings.TrimSpace(name) == key {
			switch strings.TrimSpace(value) {
			case "disabled", "true":
				return true, nil
			case "enabled", "false":
				return false, nil
			default:
				return false, errors.New("unrecognized launchd enable state")
			}
		}
	}
	return false, nil
}

func inspect(ctx context.Context, dir string) (Registration, error) {
	path, err := agentPath(dir)
	if err != nil {
		return Registration{}, err
	}
	_, target, err := readAgent(path, dir)
	if err != nil || target == "" {
		return Registration{}, err
	}
	disabled, err := launchDisabled(ctx, dir)
	return Registration{Registered: true, Enabled: err == nil && !disabled, Target: target}, err
}

func install(ctx context.Context, dir, target string) error {
	path, err := agentPath(dir)
	if err != nil {
		return err
	}
	previous, _, err := readAgent(path, dir)
	if err != nil {
		return err
	}
	if _, err = launchDisabled(ctx, dir); err != nil {
		return err
	}
	raw, err := agentDefinition(dir, target)
	if err != nil {
		return err
	}
	if err = writeEntry(path, raw); err != nil {
		return err
	}
	// launchd reads this LaunchAgent on the next login. Do not restart an
	// already-running service when installing or updating the registration.
	_, err = command(ctx, "/bin/launchctl", "enable", launchDomain()+"/"+label(dir))
	if err == nil {
		return nil
	}
	if previous == nil {
		return errors.Join(err, os.Remove(path))
	}
	return errors.Join(err, writeEntry(path, previous))
}

func uninstall(ctx context.Context, dir string) error {
	path, err := agentPath(dir)
	if err != nil {
		return err
	}
	raw, _, err := readAgent(path, dir)
	if err != nil || raw == nil {
		return err
	}
	// Removing the file disables future login launches. Leave the current
	// instance alone, including a launchd job already running this session.
	return os.Remove(path)
}

func disable(ctx context.Context, dir string) error {
	_, err := command(ctx, "/bin/launchctl", "disable", launchDomain()+"/"+label(dir))
	return err
}
