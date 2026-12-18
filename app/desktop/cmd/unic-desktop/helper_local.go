//go:build !unic_split

package main

import "github.com/uniclipboard/unic/app/desktop/internal/helper"

// A direct development build runs the resident role in the launcher.
func enterHelper(background bool, mode string) error { return helper.Run(background, mode) }
