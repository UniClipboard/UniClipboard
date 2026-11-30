package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/internal/climigration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/serviceautostart"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

const autostartUsage = `Manage login startup for unicd in the active profile.

Usage:
  unic daemon autostart enable [--json]
  unic daemon autostart status [--json]
  unic daemon autostart disable [--json]

Enable registers the current unicd for future logins. Run it again after moving
the installation. Disable removes the login entry and keeps your profile data.
`

func runAutostart(ctx context.Context, args []string, asJSONDefault bool) error {
	if len(args) == 0 {
		return usageError(autostartUsage)
	}
	action := args[0]
	if action != "enable" && action != "status" && action != "disable" {
		return usageError(autostartUsage)
	}
	fs := flag.NewFlagSet("daemon autostart "+action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", asJSONDefault, "output JSON")
	if pos, err := parse(fs, args[1:]); err != nil || len(pos) != 0 {
		return usageError(autostartUsage)
	}
	dir, err := paths.CanonicalDir()
	if err != nil {
		return err
	}
	socket, err := paths.ResolveSocket()
	if err != nil {
		return err
	}
	if action == "enable" && socket != filepath.Join(dir, "unic.sock") {
		return errors.New("login startup uses the default socket for the profile; unset UNIC_SOCK and try again")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var reg serviceautostart.Registration
	switch action {
	case "enable":
		if err := climigration.Required(dir); err != nil {
			return err
		}
		unlock, err := servicelaunch.LockContext(ctx, dir)
		if err != nil {
			return err
		}
		defer unlock()
		if err := climigration.Required(dir); err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(dir, "config.toml"))
		if err == nil {
			if _, err := config.Parse(raw); err != nil {
				return errors.New("invalid config.toml; fix the profile configuration before enabling login startup")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot read the profile configuration; check config.toml permissions")
		}
		target, err := servicelaunch.Sibling()
		if err != nil {
			return err
		}
		if err := servicelaunch.CheckExecutable(target); err != nil {
			return err
		}
		reg, err = serviceautostart.Install(ctx, dir, target)
		if err != nil {
			return err
		}
	case "disable":
		stat, err := os.Stat(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if stat != nil && stat.IsDir() {
			unlock, err := servicelaunch.LockContext(ctx, dir)
			if err != nil {
				return err
			}
			defer unlock()
		}
		if err := serviceautostart.Uninstall(ctx, dir); err != nil {
			return err
		}
	case "status":
		reg, err = serviceautostart.Inspect(ctx, dir)
		if err != nil {
			return err
		}
	}
	running, runtimeError := autostartRunning(ctx, dir, socket)
	profile, _ := paths.ActiveProfile()
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(struct {
			serviceautostart.Registration
			Profile      string `json:"profile"`
			Directory    string `json:"directory"`
			Running      *bool  `json:"running"`
			RuntimeError string `json:"runtime_error,omitempty"`
		}{reg, profile, dir, running, runtimeError})
	}
	fmt.Printf("profile      %s\nregistered   %t\nenabled      %t\n", profile, reg.Registered, reg.Enabled)
	if running != nil {
		fmt.Printf("running      %t\n", *running)
	} else {
		fmt.Printf("running      unknown (%s)\n", runtimeError)
	}
	if reg.Target != "" {
		fmt.Printf("target       %s\n", reg.Target)
	}
	return nil
}

func autostartRunning(ctx context.Context, dir, socket string) (*bool, string) {
	probe, done := context.WithTimeout(ctx, probeTimeout)
	defer done()
	instance, err := api.NewClient(socket).Service(probe)
	if errors.Is(err, api.ErrNoDaemon) {
		return new(bool), ""
	}
	if err != nil {
		return nil, "cannot inspect the local service"
	}
	if instance.Directory != dir {
		return nil, "local service belongs to a different profile"
	}
	running := !instance.Retiring
	return &running, ""
}
