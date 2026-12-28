// Command updateprobe exercises the production adapter and native mygo updater without a GUI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates/installer"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

func main() {
	base := flag.String("base", "", "Fixture server")
	key := flag.String("key", "", "Public key")
	channel := flag.String("channel", "stable", "Channel")
	language := flag.String("language", "en", "Desktop interface language")
	notes := flag.Bool("notes", false, "Report release notes from the actual mygo update check")
	owner := flag.Bool("owner", false, "Report production installation update ownership")
	delta := flag.Bool("delta", false, "Fetch the signed delta for this installation")
	cancelInstall := flag.Bool("cancel-install", false, "Decline installation after verification")
	install := flag.Bool("install", false, "Use the actual mygo installation path")
	timeout := flag.Duration("timeout", 30*time.Second, "Fixture command deadline")
	startup := flag.String("startup", "", "Isolated restart receipt directory")
	versionFile := flag.String("version-file", "", "Installed fixture build")
	failStart := flag.Bool("fail-start", false, "Exit before confirming build 2")
	flag.Parse()
	if *startup != "" {
		build, err := os.ReadFile(*versionFile)
		if err != nil {
			panic(err)
		}
		mygo.App.SetVersion("2.0.0-build." + string(build))
		mygo.App.SetPath(mygo.PathUserData, *startup)
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyProhibited)
		mygo.App.OnReady(func() {
			if *failStart && string(build) == "2" {
				os.Exit(73)
			}
			mygo.Updater.ConfirmStart()
			if e := os.WriteFile(filepath.Join(*startup, "started"), build, 0o600); e != nil {
				panic(e)
			}
			mygo.App.Quit()
		})
		if err := mygo.App.Run(); err != nil {
			panic(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if *owner {
		executable, err := os.Executable()
		if err != nil {
			panic(err)
		}
		owner := appupdates.Owner(ctx, executable)
		result := struct {
			Owner       string `json:"owner"`
			SelfManaged bool   `json:"self_managed"`
			ProfileDir  string `json:"profile_dir,omitempty"`
		}{Owner: owner, SelfManaged: appupdates.SelfManaged(owner)}
		if owner == appupdates.PortableOwner && runtime.GOOS == "windows" {
			result.ProfileDir, err = paths.ResolveDir()
			if err != nil {
				panic(err)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			panic(err)
		}
		return
	}
	mygo.App.SetVersion("2.0.0-build.1")
	source := &appupdates.Source{
		Base: *base, Target: runtime.GOOS + "-" + runtime.GOARCH, Key: *key,
		CurrentVersion: mygo.App.Version(),
		Channel:        func() string { return *channel },
		Language:       func() string { return *language },
	}
	err := func() error {
		if *install || *notes {
			candidate, err := installer.Check(ctx, source)
			if err != nil {
				return err
			}
			if candidate == nil {
				return fmt.Errorf("expected a newer numbered build")
			}
			if *notes {
				return json.NewEncoder(os.Stdout).Encode(candidate.Notes)
			}
			return candidate.Install(ctx, func(context.Context) error {
				fmt.Println("prepare-install")
				if *cancelInstall {
					return context.Canceled
				}
				return nil
			})
		}
		body, err := source.Manifest(ctx, false)
		if err != nil {
			return err
		}
		defer func() { _ = body.Close() }()
		var manifest struct {
			URL string `json:"url"`
		}
		if err = json.NewDecoder(body).Decode(&manifest); err != nil {
			return err
		}
		var archive io.ReadCloser
		if *delta {
			archive, err = source.OpenDelta(ctx)
		} else {
			archive, err = source.Open(ctx, manifest.URL)
		}
		if err != nil {
			return err
		}
		defer func() { _ = archive.Close() }()
		_, err = io.Copy(io.Discard, archive)
		return err
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !*notes {
		fmt.Println(`{"status":"passed"}`)
	}
}
