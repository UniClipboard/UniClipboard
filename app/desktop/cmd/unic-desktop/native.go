package main

import (
	"runtime"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/board"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

func newWindowBoard() clipboardintegration.Board {
	if host.FixtureBoard != nil {
		return host.FixtureBoard()
	}
	return board.MyGo{}
}

func configureNativeRole(dir, colorMode string) {
	mygo.App.SetName(host.AppName)
	mygo.App.SetVersion(releaseinfo.Version + "-build." + releaseinfo.BuildNumber)
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.Theme.SetSource(mygo.ThemeSource(colorMode))
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
}
