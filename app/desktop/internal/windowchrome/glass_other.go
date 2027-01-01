//go:build !darwin

package windowchrome

import "github.com/egoist/mygo"

func hasLiquidGlass() bool                    { return false }
func enableDropGlassInteraction(*mygo.Window) {}
